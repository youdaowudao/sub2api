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
