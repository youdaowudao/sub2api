package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var autoConnectSettingKeys = []string{
	SettingKeyAutoConnectCodexGroupID,
	SettingKeyAutoConnectClaudeGroupID,
	SettingKeyAutoConnectAntigravityGroupID,
	SettingKeyQuickImportImageGroupID,
}

// Keep application choices scoped to the selling site. Available contains
// only groups the signed-in customer may bind, at this site's retail rates.
var connectApps = map[string]string{
	"codex": SettingKeyAutoConnectCodexGroupID, "image": SettingKeyQuickImportImageGroupID,
	"claude": SettingKeyAutoConnectClaudeGroupID, "antigravity": SettingKeyAutoConnectAntigravityGroupID,
}

func canConnectApp(app string, g *Group) bool {
	switch app {
	case "codex":
		return g.Platform == PlatformOpenAI
	case "image":
		return (g.Platform == PlatformOpenAI || g.Platform == PlatformComposite) && GroupAllowsImageGeneration(g)
	case "claude":
		return g.Platform == PlatformAnthropic
	case "antigravity":
		return g.Platform == PlatformGemini
	}
	return false
}

func connectRate(g *Group, app string, at time.Time) float64 {
	text, image := computePeakAwareMultipliers(&APIKey{Group: g}, g.RateMultiplier, at)
	if app == "image" {
		return image
	}
	return text
}

func pickConnectGroup(available []Group, app string, selected int64, at time.Time) *Group {
	if selected < 0 {
		return nil
	}
	var best *Group
	var bestRate float64
	for i := range available {
		g := &available[i]
		if !g.IsActive() || !canConnectApp(app, g) {
			continue
		}
		if selected > 0 && selected == g.ID {
			return g
		}
		rate := connectRate(g, app, at)
		if best == nil || rate > bestRate ||
			(rate == bestRate && (g.SortOrder < best.SortOrder || (g.SortOrder == best.SortOrder && g.ID < best.ID))) {
			best, bestRate = g, rate
		}
	}
	return best
}

func (s *SettingService) SelectAutoConnectGroups(ctx context.Context, available []Group) (map[string]*Group, error) {
	at := time.Now()
	if site := PartnerFromContext(ctx); site != nil {
		result := make(map[string]*Group, len(connectApps))
		for app := range connectApps {
			result[app] = pickConnectGroup(available, app, site.AssistantGroups[app], at)
		}
		return result, nil
	}
	values, err := s.settingRepo.GetMultiple(ctx, autoConnectSettingKeys)
	if err != nil {
		return nil, fmt.Errorf("read auto-connect group settings: %w", err)
	}
	ids := map[string]int64{}
	for _, key := range autoConnectSettingKeys {
		value := strings.TrimSpace(values[key])
		if value == "" {
			continue
		}
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id > maxQuickImportGroupID || (id < 0 && (id != -1 || key != SettingKeyQuickImportImageGroupID)) {
			return nil, fmt.Errorf("invalid auto-connect group setting %s", key)
		}
		ids[key] = id
	}
	out := make(map[string]*Group, len(connectApps))
	for app, key := range connectApps {
		out[app] = pickConnectGroup(available, app, ids[key], at)
	}
	return out, nil
}

type autoConnectGroupReader interface {
	ListAutoConnectGroupPlatforms(ctx context.Context, ids []int64) (map[int64]string, error)
}

func (s *SettingService) validateAutoConnectGroups(ctx context.Context, settings *SystemSettings, omitted OmittedSettingKeys) error {
	choices := []struct {
		key      string
		id       int64
		platform string
	}{
		{SettingKeyAutoConnectCodexGroupID, settings.AutoConnectCodexGroupID, PlatformOpenAI},
		{SettingKeyAutoConnectClaudeGroupID, settings.AutoConnectClaudeGroupID, PlatformAnthropic},
		{SettingKeyAutoConnectAntigravityGroupID, settings.AutoConnectAntigravityGroupID, PlatformGemini},
	}
	var ids []int64
	for _, choice := range choices {
		if _, skip := omitted[choice.key]; skip || choice.id == 0 {
			continue
		}
		if choice.id < 0 || choice.id > maxQuickImportGroupID {
			return infraerrors.BadRequest("AUTO_CONNECT_GROUP_INVALID", "Choose a valid auto-connect group")
		}
		ids = append(ids, choice.id)
	}
	if len(ids) == 0 {
		return nil
	}
	reader, ok := s.defaultSubGroupReader.(autoConnectGroupReader)
	if !ok {
		return errors.New("auto-connect group validation unavailable")
	}
	platforms, err := reader.ListAutoConnectGroupPlatforms(ctx, ids)
	if err != nil {
		return fmt.Errorf("validate auto-connect groups: %w", err)
	}
	for _, choice := range choices {
		if _, skip := omitted[choice.key]; !skip && choice.id > 0 && platforms[choice.id] != choice.platform {
			return infraerrors.BadRequest("AUTO_CONNECT_GROUP_INVALID", "Choose an enabled auto-connect group for the selected platform")
		}
	}
	return nil
}

// These settings are read from storage for each assistant batch. Omitting them
// does not affect any of the in-process caches refreshed by an admin save.
func cachedSettingOmissions(omitted OmittedSettingKeys) int {
	count := len(omitted)
	for _, key := range autoConnectSettingKeys[:3] {
		if _, skip := omitted[key]; skip {
			count--
		}
	}
	return count
}
