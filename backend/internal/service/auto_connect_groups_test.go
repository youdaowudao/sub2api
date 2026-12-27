//go:build !red_old

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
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

func TestAutoConnectGroupsPreferExplicitThenHighestEligibleRate(t *testing.T) {
	groups := []Group{
		{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true},
		{ID: 2, Platform: PlatformOpenAI, Status: StatusActive},
		{ID: 3, Platform: PlatformAnthropic, Status: StatusActive, RateMultiplier: 1},
		{ID: 4, Platform: PlatformGemini, Status: StatusActive, RateMultiplier: 1},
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
	require.EqualValues(t, 3, got["claude"].ID)
	require.EqualValues(t, 4, got["antigravity"].ID)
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
	require.EqualValues(t, 1, got["codex"].ID)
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

func TestDSHOnlyUsesBoundEligibleGroup(t *testing.T) {
	available := []Group{
		{ID: 1, Platform: PlatformOpenAI, Status: StatusActive},
		{ID: 2, Platform: PlatformOpenAI, DisplayCategory: "domestic", Status: StatusActive},
		{ID: 3, Platform: PlatformDeepseek, DisplayCategory: "domestic", Status: StatusActive},
		{ID: 4, Platform: PlatformGemini, DisplayCategory: "domestic", Status: StatusActive},
		{ID: 5, Platform: PlatformOpenAI, DisplayCategory: "domestic", Status: StatusDisabled},
	}
	repo := &autoConnectSettingsStub{}
	s := &SettingService{settingRepo: repo}
	for _, id := range []string{"", "0", "1", "4", "5", "99"} {
		repo.values = map[string]string{SettingKeyAutoConnectDSHGroupID: id}
		got, err := s.SelectAutoConnectGroups(context.Background(), available)
		require.NoError(t, err)
		require.Contains(t, got, "dsh")
		require.Nil(t, got["dsh"], "ineligible binding %q must not pick another group", id)
		require.Same(t, &available[0], got["codex"])
	}
	repo.values[SettingKeyAutoConnectDSHGroupID] = "3"
	got, err := s.SelectAutoConnectGroups(context.Background(), available)
	require.NoError(t, err)
	require.Same(t, &available[2], got["dsh"])
	got, err = s.SelectAutoConnectGroups(context.Background(), available[:2])
	require.NoError(t, err)
	require.Nil(t, got["dsh"])
	available[2].DisplayCategory = "openai"
	got, err = s.SelectAutoConnectGroups(context.Background(), available)
	require.NoError(t, err)
	require.Nil(t, got["dsh"])

	// An invalid DSH setting must not prevent the original apps from connecting.
	repo.values[SettingKeyAutoConnectDSHGroupID] = "invalid"
	got, err = s.SelectAutoConnectGroups(context.Background(), available)
	require.NoError(t, err)
	require.Nil(t, got["dsh"])
	require.Same(t, &available[0], got["codex"])
}

type autoConnectValidationReader struct {
	DefaultSubscriptionGroupReader
	ids []int64
}

func (r *autoConnectValidationReader) ListAutoConnectGroups(_ context.Context, ids []int64) (map[int64]GroupOption, error) {
	r.ids = ids
	return map[int64]GroupOption{
		1: {Platform: PlatformOpenAI},
		2: {Platform: PlatformAnthropic},
		3: {Platform: PlatformGemini},
		4: {Platform: PlatformOpenAI, DisplayCategory: "domestic"},
		5: {Platform: PlatformAnthropic, DisplayCategory: "domestic"},
	}, nil
}

func TestValidateAutoConnectGroupsBatchesChangedPositiveChoices(t *testing.T) {
	reader := &autoConnectValidationReader{}
	s := &SettingService{defaultSubGroupReader: reader}
	settings := &SystemSettings{
		AutoConnectCodexGroupID: 1, AutoConnectClaudeGroupID: 2,
		AutoConnectAntigravityGroupID: 3, AutoConnectDSHGroupID: 4,
	}
	require.NoError(t, s.validateAutoConnectGroups(context.Background(), settings, nil))
	require.Equal(t, []int64{1, 2, 3, 4}, reader.ids)
	for _, id := range []int64{-1, 1, 5, 999} {
		settings.AutoConnectDSHGroupID = id
		require.Error(t, s.validateAutoConnectGroups(context.Background(), settings, nil))
	}

	reader.ids = nil
	omitted := OmittedSettingKeys{
		SettingKeyAutoConnectCodexGroupID: {}, SettingKeyAutoConnectClaudeGroupID: {},
		SettingKeyAutoConnectDSHGroupID: {},
	}
	settings.AutoConnectAntigravityGroupID = 0
	require.NoError(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
	require.Empty(t, reader.ids)
	require.Zero(t, cachedSettingOmissions(omitted))

	settings.QuickImportImageGroupID = 1
	require.NoError(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
	settings.QuickImportImageGroupID = 0
	settings.AutoConnectAntigravityGroupID = 2
	require.Error(t, s.validateAutoConnectGroups(context.Background(), settings, omitted))
}

func TestAutoConnectOneSiteOneRule(t *testing.T) {
	ctx := context.Background()
	groups := []Group{
		{ID: 3, Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 3, ImageRateIndependent: true, ImageRateMultiplier: 0.5, AllowImageGeneration: true},
		{ID: 4, Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 4, ImageRateIndependent: true, ImageRateMultiplier: 0.3, AllowImageGeneration: true},
		{ID: 5, Platform: PlatformOpenAI, Status: StatusDisabled, RateMultiplier: 7, AllowImageGeneration: true},
	}
	s := &SettingService{settingRepo: &autoConnectSettingsStub{values: map[string]string{SettingKeyAutoConnectCodexGroupID: "5"}}}
	for _, scope := range []context.Context{ctx, WithPartnerHost(ctx, &PartnerHost{ID: 7, AssistantGroups: map[string]int64{"codex": 5}})} {
		got, err := s.SelectAutoConnectGroups(scope, groups)
		require.NoError(t, err)
		require.EqualValues(t, 4, got["codex"].ID)
		require.EqualValues(t, 3, got["image"].ID)
		got, err = s.SelectAutoConnectGroups(scope, groups[:1])
		require.NoError(t, err)
		require.Same(t, got["image"], got["codex"])
		require.NotNil(t, got["image"])
	}
	got, err := s.SelectAutoConnectGroups(WithPartnerHost(ctx, &PartnerHost{ID: 7, AssistantGroups: map[string]int64{"codex": 3, "image": -1}}), groups)
	require.NoError(t, err)
	require.Nil(t, got["image"])
	require.EqualValues(t, 3, got["codex"].ID)
}

func TestAssistantTieBreakMatchesOwnerDisplayOrderThenID(t *testing.T) {
	choices := []Group{
		{ID: 8, Platform: PlatformOpenAI, Status: StatusActive, SortOrder: 9, RateMultiplier: 3},
		{ID: 5, Platform: PlatformOpenAI, Status: StatusActive, SortOrder: 2, RateMultiplier: 3},
		{ID: 4, Platform: PlatformOpenAI, Status: StatusActive, SortOrder: 2, RateMultiplier: 3},
	}
	require.EqualValues(t, 4, pickConnectGroup(choices, "codex", 0, time.Time{}).ID)
	require.EqualValues(t, 8, pickConnectGroup(choices, "codex", 8, time.Time{}).ID)
	choices[0].SortOrder = 1
	require.EqualValues(t, 8, pickConnectGroup(choices, "codex", 0, time.Time{}).ID)
}

func TestAssistantFallbackUsesOneInstantAndCorrectMediaRate(t *testing.T) {
	groups := []Group{
		{ID: 1, Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 1, AllowImageGeneration: true,
			SubscriptionType: SubscriptionTypeSubscription, PeakRateEnabled: true, PeakStart: "10:00", PeakEnd: "11:00", PeakRateMultiplier: 3},
		{ID: 2, Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 2, AllowImageGeneration: true},
	}
	before := time.Date(2026, 12, 27, 9, 59, 0, 0, timezone.Location())
	during := before.Add(time.Minute)
	require.EqualValues(t, 2, pickConnectGroup(groups, "codex", 0, before).ID)
	require.EqualValues(t, 1, pickConnectGroup(groups, "codex", 0, during).ID)
	require.EqualValues(t, 2, pickConnectGroup(groups, "image", 0, during).ID)
	require.EqualValues(t, 2, pickConnectGroup(groups, "codex", 0, during.Add(time.Hour)).ID)
}
