package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var autoConnectSettingKeys = []string{
	SettingKeyAutoConnectCodexGroupID,
	SettingKeyAutoConnectClaudeGroupID,
	SettingKeyAutoConnectAntigravityGroupID,
	SettingKeyQuickImportImageGroupID,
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
	return map[string]*Group{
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
	ListAutoConnectGroupPlatforms(ctx context.Context, ids []int64) (map[int64]string, error)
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
	// Only the committed value and the runtime batch publish this switch.
	if _, skip := omitted[SettingKeyOpenAIResponsesHistoryFailoverEnabled]; skip {
		count--
	}
	for _, key := range autoConnectSettingKeys[:3] {
		if _, skip := omitted[key]; skip {
			count--
		}
	}
	return count
}
