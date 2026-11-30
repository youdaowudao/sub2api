//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type upstreamBalanceSettingTestRepo struct {
	gatewayTTLSettingRepo
	getMultipleCalls int
	selectedKeys     []string
	readErr          error
}

func (r *upstreamBalanceSettingTestRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	r.getMultipleCalls++
	r.selectedKeys = keys
	if r.readErr != nil {
		return nil, r.readErr
	}
	return r.gatewayTTLSettingRepo.GetMultiple(ctx, keys)
}

func TestUpstreamBalanceAutoPauseSettingDefaultsToEnabledAndRejectsInvalid(t *testing.T) {
	for _, tc := range []struct {
		name    string
		stored  string
		missing bool
		want    bool
	}{
		{name: "missing", missing: true, want: true},
		{name: "enabled", stored: "true", want: true},
		{name: "disabled", stored: "false"},
		{name: "empty", stored: ""},
		{name: "invalid", stored: "yes"},
		{name: "wrong_case", stored: "TRUE"},
		{name: "extra_space", stored: " true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			ctx := context.Background()
			repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}}
			if !tc.missing {
				repo.data[SettingKeyUpstreamBalanceAutoPauseEnabled] = tc.stored
			}
			svc := NewSettingService(repo, &config.Config{})
			settings, err := svc.GetAllSettings(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.want, settings.UpstreamBalanceAutoPauseEnabled)

			// Reuse an already-loaded gateway forwarding cache, including this key.
			fp, _, _ := svc.GetGatewayForwardingSettings(ctx)
			require.True(t, fp)
			require.Equal(t, tc.want, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
			require.Contains(t, repo.selectedKeys, SettingKeyUpstreamBalanceAutoPauseEnabled)
			require.Equal(t, 1, repo.getMultipleCalls)
		})
	}
}

func TestUpstreamBalanceAutoPauseSettingNewInstallAndSaveRefreshCache(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}}
	svc := NewSettingService(repo, &config.Config{})
	require.NoError(t, svc.InitializeDefaultSettings(ctx))
	require.Equal(t, "true", repo.data[SettingKeyUpstreamBalanceAutoPauseEnabled])
	require.True(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	initialReads := repo.getMultipleCalls

	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	settings.UpstreamBalanceAutoPauseEnabled = false
	require.NoError(t, svc.UpdateSettings(ctx, settings))
	require.Equal(t, "false", repo.data[SettingKeyUpstreamBalanceAutoPauseEnabled])
	require.False(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.Equal(t, initialReads, repo.getMultipleCalls)

	settings.UpstreamBalanceAutoPauseEnabled = true
	require.NoError(t, svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{
		SettingKeyUpstreamBalanceAutoPauseEnabled: {},
	}))
	require.Equal(t, "false", repo.data[SettingKeyUpstreamBalanceAutoPauseEnabled])
	require.False(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.Equal(t, initialReads, repo.getMultipleCalls)

	require.NoError(t, svc.UpdateSettings(ctx, settings))
	require.Equal(t, "true", repo.data[SettingKeyUpstreamBalanceAutoPauseEnabled])
	require.True(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.Equal(t, initialReads, repo.getMultipleCalls)
}

func TestUpstreamBalanceAutoPauseSettingReadFailureIsCachedAsDisabled(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &upstreamBalanceSettingTestRepo{readErr: errors.New("test settings unavailable")}
	svc := NewSettingService(repo, &config.Config{})
	var missingService *SettingService
	require.False(t, missingService.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.False(t, NewSettingService(nil, &config.Config{}).IsUpstreamBalanceAutoPauseEnabled(ctx))

	require.False(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	// Other settings retain their old error defaults, and no extra DB calls are made.
	fp, _, _ := svc.GetGatewayForwardingSettings(ctx)
	require.True(t, fp)
	require.False(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.Equal(t, 1, repo.getMultipleCalls)
	cachedPtr, ok := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	require.True(t, ok)
	require.NotNil(t, cachedPtr)
	cached := *cachedPtr
	require.Positive(t, time.Until(time.Unix(0, cached.expiresAt)))
	require.LessOrEqual(t, time.Until(time.Unix(0, cached.expiresAt)), gatewayForwardingErrorTTL)
	cached.expiresAt = time.Now().Add(-time.Second).UnixNano()
	gatewayForwardingCache.Store(&cached)

	repo.readErr = nil
	require.True(t, svc.IsUpstreamBalanceAutoPauseEnabled(ctx))
	require.Equal(t, 2, repo.getMultipleCalls)
}

func TestUpstreamBalanceAutoPauseSettingNotExposedInPublicSettings(t *testing.T) {
	ctx := context.Background()
	repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{
		data: map[string]string{SettingKeyUpstreamBalanceAutoPauseEnabled: "false"},
	}}
	svc := NewSettingService(repo, &config.Config{})
	publicSettings, err := svc.GetPublicSettings(ctx)
	require.NoError(t, err)
	require.NotContains(t, repo.selectedKeys, SettingKeyUpstreamBalanceAutoPauseEnabled)
	require.NotContains(t, repo.selectedKeys, "UpstreamBalanceAutoPauseEnabled")
	payload, err := svc.GetPublicSettingsForInjection(ctx)
	require.NoError(t, err)
	for _, value := range []any{publicSettings, payload} {
		raw, err := json.Marshal(value)
		require.NoError(t, err)
		require.NotContains(t, string(raw), SettingKeyUpstreamBalanceAutoPauseEnabled)
		require.NotContains(t, string(raw), "UpstreamBalanceAutoPauseEnabled")
	}
}
