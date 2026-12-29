//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSiteBrandPublicAndInjectionReadSameExplicitValue(t *testing.T) {
	repo := &settingPublicRepoStub{values: map[string]string{
		SettingKeyContactInfo:   "Existing support note",
		SettingKeyPartnerPolicy: `{"enabled":true,"min_days":6}`,
	}}
	s := NewSettingService(repo, &config.Config{})
	ctx := context.Background()
	for _, value := range []string{"", `{"kind":"qq_group","account":"001","signup":"Demo"}`, "null"} {
		repo.values[SettingKeySiteBrand] = value
		settings, err := s.GetPublicSettings(ctx)
		require.NoError(t, err)
		require.True(t, settings.PartnerEnabled)
		require.Equal(t, "Existing support note", settings.ContactInfo)
		if value == "null" || value == "" {
			require.Nil(t, settings.SiteBrand)
		} else {
			require.Equal(t, &SiteBrand{Kind: "qq_group", Account: "001", Signup: "Demo"}, settings.SiteBrand)
		}
		injected, err := s.GetPublicSettingsForInjection(ctx)
		require.NoError(t, err)
		payload := injected.(*PublicSettingsInjectionPayload)
		require.Equal(t, settings.SiteBrand, payload.SiteBrand)
		require.True(t, payload.PartnerEnabled)
	}
}
