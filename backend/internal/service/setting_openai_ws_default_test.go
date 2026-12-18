//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestOpenAIWSNewAccountDefaultModeSetting(t *testing.T) {
	const key = SettingKeyOpenAIWSNewAccountDefaultMode
	for _, tc := range []struct {
		name   string
		values map[string]string
		want   string
	}{
		{name: "missing", want: "off"},
		{name: "empty", values: map[string]string{key: " \t"}, want: "off"},
		{name: "invalid", values: map[string]string{key: "shared"}, want: "off"},
		{name: "valid", values: map[string]string{key: " HTTP_Bridge "}, want: "http_bridge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			ctx := t.Context()
			repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: tc.values}}
			svc := NewSettingService(repo, &config.Config{})
			settings, err := svc.GetAllSettings(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.want, settings.OpenAIWSNewAccountDefaultMode)
			mode, err := svc.GetOpenAIWSNewAccountDefaultMode(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.want, mode)

			settings.OpenAIWSNewAccountDefaultMode = " PaSSthrough "
			require.NoError(t, svc.UpdateSettings(ctx, settings))
			require.Equal(t, "passthrough", repo.data[key])
			settings.OpenAIWSNewAccountDefaultMode = " \t"
			require.NoError(t, svc.UpdateSettings(ctx, settings))
			require.Equal(t, "off", repo.data[key])
		})
	}
}
