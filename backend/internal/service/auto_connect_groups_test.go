package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type autoConnectSettingsStub struct {
	SettingRepository
	values map[string]string
	err    error
	reads  int
}

func (r *autoConnectSettingsStub) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	r.reads++
	return r.values, r.err
}

func TestAutoConnectGroupsRespectExplicitChoiceAndAvailableOrder(t *testing.T) {
	groups := []Group{
		{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true},
		{ID: 2, Platform: PlatformOpenAI, Status: StatusActive},
		{ID: 3, Platform: PlatformAnthropic, Status: StatusActive},
		{ID: 4, Platform: PlatformGemini, Status: StatusActive},
		{ID: 5, Platform: PlatformComposite, Status: StatusActive, AllowImageGeneration: true},
		{ID: 6, Platform: PlatformGemini, Status: StatusDisabled},
	}
	repo := &autoConnectSettingsStub{values: map[string]string{
		SettingKeyAutoConnectCodexGroupID:       "2",
		SettingKeyQuickImportImageGroupID:       "5",
		SettingKeyAutoConnectClaudeGroupID:      "99",
		SettingKeyAutoConnectAntigravityGroupID: "6",
	}}
	s := &SettingService{settingRepo: repo}
	got, err := s.SelectAutoConnectGroups(context.Background(), groups)
	require.NoError(t, err)
	require.EqualValues(t, 2, got["codex"].ID)
	require.EqualValues(t, 5, got["image"].ID)
	require.Nil(t, got["claude"])
	require.Nil(t, got["antigravity"])
	require.Equal(t, 1, repo.reads)

	repo.values = nil
	got, err = s.SelectAutoConnectGroups(context.Background(), groups)
	require.NoError(t, err)
	require.Same(t, &groups[0], got["codex"])
	require.Same(t, got["codex"], got["image"])
	require.EqualValues(t, 3, got["claude"].ID)
	require.EqualValues(t, 4, got["antigravity"].ID)

	repo.values = map[string]string{SettingKeyQuickImportImageGroupID: "1"}
	got, err = s.SelectAutoConnectGroups(context.Background(), groups)
	require.NoError(t, err)
	require.EqualValues(t, 2, got["codex"].ID)
	require.EqualValues(t, 1, got["image"].ID)

	repo.values[SettingKeyQuickImportImageGroupID] = "-1"
	got, err = s.SelectAutoConnectGroups(context.Background(), groups)
	require.NoError(t, err)
	require.Nil(t, got["image"])
	require.EqualValues(t, 1, got["codex"].ID)

	repo.err = errors.New("settings unavailable")
	got, err = s.SelectAutoConnectGroups(context.Background(), groups)
	require.ErrorIs(t, err, repo.err)
	require.Nil(t, got)
}

type autoConnectValidationReader struct {
	DefaultSubscriptionGroupReader
	ids []int64
}

func (r *autoConnectValidationReader) ListAutoConnectGroupPlatforms(_ context.Context, ids []int64) (map[int64]string, error) {
	r.ids = ids
	return map[int64]string{1: PlatformOpenAI, 2: PlatformAnthropic, 3: PlatformGemini}, nil
}

func TestValidateAutoConnectGroupsBatchesChangedPositiveChoices(t *testing.T) {
	reader := &autoConnectValidationReader{}
	s := &SettingService{defaultSubGroupReader: reader}
	settings := &SystemSettings{AutoConnectCodexGroupID: 1, AutoConnectClaudeGroupID: 2, AutoConnectAntigravityGroupID: 3}
	require.NoError(t, s.validateAutoConnectGroups(context.Background(), settings, nil))
	require.Equal(t, []int64{1, 2, 3}, reader.ids)

	reader.ids = nil
	omitted := OmittedSettingKeys{SettingKeyAutoConnectCodexGroupID: {}, SettingKeyAutoConnectClaudeGroupID: {}}
	settings.AutoConnectAntigravityGroupID = 0
	require.NoError(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
	require.Empty(t, reader.ids)
	require.Zero(t, cachedSettingOmissions(omitted))

	settings.QuickImportImageGroupID = 1
	require.Error(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
	settings.QuickImportImageGroupID = 0
	settings.AutoConnectAntigravityGroupID = 2
	require.Error(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
}
