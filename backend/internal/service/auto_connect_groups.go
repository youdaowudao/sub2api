package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/domain"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var assistantGroupKeys = []string{
	SettingKeyAutoConnectCodexGroupID,
	SettingKeyAutoConnectClaudeGroupID,
	SettingKeyAutoConnectAntigravityGroupID,
	SettingKeyAutoConnectDSHGroupID,
}

var autoConnectSettingKeys = append([]string{SettingKeyQuickImportImageGroupID}, assistantGroupKeys...)

func supportsDSH(platform, displayCategory string) bool {
	return displayCategory == "domestic" && domain.UsesOpenAIGateway(platform)
}

// SelectAutoConnectGroups only sees enabled, bindable groups, in the order
// returned by GetAvailableGroups. An unavailable explicit choice never falls back.
func (s *SettingService) SelectAutoConnectGroups(ctx context.Context, available []Group) (map[string]*Group, error) {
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
			if key == SettingKeyAutoConnectDSHGroupID {
				continue // An invalid binding disables only DSH.
			}
			return nil, fmt.Errorf("invalid auto-connect group setting %s", key)
		}
		ids[key] = id
	}
	image := ids[SettingKeyQuickImportImageGroupID]
	choose := func(id int64, matches func(*Group) bool) *Group {
		for i := range available {
			group := &available[i]
			if group.IsActive() && (id == 0 || group.ID == id) && matches(group) {
				return group
			}
		}
		return nil
	}
	// Only the administrator can bind DSH. Zero means unconfigured.
	var dsh *Group
	if id := ids[SettingKeyAutoConnectDSHGroupID]; id > 0 {
		dsh = choose(id, func(group *Group) bool {
			return supportsDSH(group.Platform, group.DisplayCategory)
		})
	}
	return map[string]*Group{
		"dsh": dsh,
		"codex": choose(ids[SettingKeyAutoConnectCodexGroupID], func(group *Group) bool {
			return group.Platform == PlatformOpenAI && group.ID != image
		}),
		"image": choose(image, func(group *Group) bool {
			return (group.Platform == PlatformOpenAI || group.Platform == PlatformComposite) && GroupAllowsImageGeneration(group)
		}),
		"claude": choose(ids[SettingKeyAutoConnectClaudeGroupID], func(group *Group) bool {
			return group.Platform == PlatformAnthropic
		}),
		"antigravity": choose(ids[SettingKeyAutoConnectAntigravityGroupID], func(group *Group) bool {
			return group.Platform == PlatformGemini
		}),
	}, nil
}

type autoConnectGroupReader interface {
	ListAutoConnectGroups(ctx context.Context, ids []int64) (map[int64]GroupOption, error)
}

func (s *SettingService) validateAutoConnectGroups(ctx context.Context, settings *SystemSettings, omitted OmittedSettingKeys) error {
	_, imageOmitted := omitted[SettingKeyQuickImportImageGroupID]
	_, codexOmitted := omitted[SettingKeyAutoConnectCodexGroupID]
	if (!imageOmitted || !codexOmitted) && settings.AutoConnectCodexGroupID > 0 && settings.AutoConnectCodexGroupID == settings.QuickImportImageGroupID {
		return infraerrors.BadRequest("AUTO_CONNECT_GROUP_OVERLAP", "The dedicated image group cannot also be the Codex group")
	}

	choices := []struct {
		key      string
		id       int64
		platform string
	}{
		{SettingKeyAutoConnectCodexGroupID, settings.AutoConnectCodexGroupID, PlatformOpenAI},
		{SettingKeyAutoConnectClaudeGroupID, settings.AutoConnectClaudeGroupID, PlatformAnthropic},
		{SettingKeyAutoConnectAntigravityGroupID, settings.AutoConnectAntigravityGroupID, PlatformGemini},
		{SettingKeyAutoConnectDSHGroupID, settings.AutoConnectDSHGroupID, ""},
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
	groups, err := reader.ListAutoConnectGroups(ctx, ids)
	if err != nil {
		return fmt.Errorf("validate auto-connect groups: %w", err)
	}
	for _, choice := range choices {
		if _, skip := omitted[choice.key]; skip || choice.id == 0 {
			continue
		}
		group := groups[choice.id]
		matches := group.Platform == choice.platform
		if choice.key == SettingKeyAutoConnectDSHGroupID {
			matches = supportsDSH(group.Platform, group.DisplayCategory)
		}
		if !matches {
			return infraerrors.BadRequest("AUTO_CONNECT_GROUP_INVALID", "Choose an enabled auto-connect group for the selected platform")
		}
	}
	return nil
}

// Count only omissions that affect in-process caches refreshed by an admin save.
func cachedSettingOmissions(omitted OmittedSettingKeys) int {
	count := len(omitted)
	// Only the committed value and the runtime batch publish this switch.
	if _, skip := omitted[SettingKeyOpenAIResponsesHistoryFailoverEnabled]; skip {
		count--
	}
	// Shop selection is read through public settings, including on CSP refresh.
	if _, skip := omitted[SettingKeyRedeemShops]; skip {
		count--
	}
	for _, key := range assistantGroupKeys {
		if _, skip := omitted[key]; skip {
			count--
		}
	}
	return count
}
