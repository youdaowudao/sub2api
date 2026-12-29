//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOmittedEnterpriseOpeningPreservesValueWithoutSettingsReload(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &geminiImageLimitRaceRepo{nativeTPMStaleSettingRepo: nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyEnterpriseOpeningEnabled: "true"}},
	}}
	svc := NewSettingService(repo, &config.Config{})
	previous, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	require.True(t, previous.EnterpriseOpeningEnabled)
	for _, omitted := range []OmittedSettingKeys{
		{SettingKeyEnterpriseOpeningEnabled: {}},
		{SettingKeyEnterpriseOpeningEnabled: {}, SettingKeyGeminiImageResponseReadMaxMiB: {}},
	} {
		form := *previous
		form.EnterpriseOpeningEnabled = false
		require.NoError(t, svc.UpdateSettingsWithAuthSourceDefaultsOmitting(ctx, &form, nil, omitted, previous))
		require.Equal(t, "true", repo.data[SettingKeyEnterpriseOpeningEnabled])
		require.Equal(t, 1, repo.getAllCalls)
	}
}
