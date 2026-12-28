//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// The redeemed-page setting is a new feature in this dev batch, not the RED target.
func TestSettingService_GetPublicSettings_RedeemPageEnabled(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values map[string]string
		want   bool
	}{
		{name: "missing key", values: map[string]string{}, want: true},
		{name: "empty value", values: map[string]string{SettingKeyRedeemPageEnabled: ""}, want: true},
		{name: "enabled", values: map[string]string{SettingKeyRedeemPageEnabled: "true"}, want: true},
		{name: "disabled", values: map[string]string{SettingKeyRedeemPageEnabled: "false"}, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewSettingService(&settingPublicRepoStub{values: tc.values}, &config.Config{})
			settings, err := svc.GetPublicSettings(context.Background())
			require.NoError(t, err)
			require.Equal(t, tc.want, settings.RedeemPageEnabled)
			payload, err := svc.GetPublicSettingsForInjection(context.Background())
			require.NoError(t, err)
			require.Equal(t, tc.want, payload.(*PublicSettingsInjectionPayload).RedeemPageEnabled)
		})
	}
}

func TestRedeemShopsPublicSelection(t *testing.T) {
	const shop = "https://shop.example.org/shop/test?product=1"
	svc := NewSettingService(&settingPublicRepoStub{values: map[string]string{
		SettingKeyRedeemPageEnabled: "false",
		SettingKeyRedeemShops:       `{"active":2,"first":{"url":"https://other.example.org","fee_rate":1.8},"second":{"url":"` + shop + `","fee_rate":3}}`,
	}}, &config.Config{})
	ctx := context.Background()
	settings, err := svc.GetPublicSettings(ctx)
	require.NoError(t, err)
	require.False(t, settings.RedeemPageEnabled)
	require.Equal(t, shop, settings.RedeemShopURL)
	payload, err := svc.GetPublicSettingsForInjection(ctx)
	require.NoError(t, err)
	require.Equal(t, shop, payload.(*PublicSettingsInjectionPayload).RedeemShopURL)
	origins, err := svc.GetFrameSrcOrigins(ctx, nil)
	require.NoError(t, err)
	require.Contains(t, origins, "https://shop.example.org")
	require.NotContains(t, origins, "https://other.example.org")
}

func TestOmittedRedeemShopsPreserveSelectionWithoutSettingsReload(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	const configured = `{"active":1,"first":{"url":"https://shop.example.org","fee_rate":1.8}}`
	repo := &geminiImageLimitRaceRepo{nativeTPMStaleSettingRepo: nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyRedeemShops: configured}},
	}}
	svc := NewSettingService(repo, &config.Config{})
	previous, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	for _, omitted := range []OmittedSettingKeys{
		{SettingKeyRedeemShops: {}},
		{SettingKeyRedeemShops: {}, SettingKeyGeminiImageResponseReadMaxMiB: {}},
	} {
		form := *previous
		form.RedeemShops = RedeemShops{}
		require.NoError(t, svc.UpdateSettingsWithAuthSourceDefaultsOmitting(ctx, &form, nil, omitted, previous))
		require.Equal(t, configured, repo.data[SettingKeyRedeemShops])
		require.Equal(t, 1, repo.getAllCalls)
	}
	require.Equal(t, 1, cachedSettingOmissions(OmittedSettingKeys{SettingKeyRedeemShops: {}, SettingKeySiteName: {}}))
}
