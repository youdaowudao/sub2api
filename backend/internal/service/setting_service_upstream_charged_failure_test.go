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

func TestChargedFailureSettingsOnlyReadExistingCache(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}}
	svc := NewSettingService(repo, &config.Config{})
	require.False(t, svc.cachedUpstreamChargedFailureSettings().Enabled)
	require.Zero(t, repo.getMultipleCalls)

	svc.GetGatewayForwardingSettings(ctx)
	require.Equal(t, DefaultUpstreamChargedFailureSettings(), svc.cachedUpstreamChargedFailureSettings())
	require.Contains(t, repo.selectedKeys, SettingKeyUpstreamChargedFailure)
	require.Equal(t, 1, repo.getMultipleCalls)

	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	settings.UpstreamChargedFailure.RateLimitFirstWaitSeconds = 7
	settings.UpstreamChargedFailure.Enabled = false
	require.NoError(t, svc.UpdateSettings(ctx, settings))
	require.Equal(t, settings.UpstreamChargedFailure, svc.cachedUpstreamChargedFailureSettings())
	require.Equal(t, 1, repo.getMultipleCalls)

	expire := func() {
		cachedPtr, ok := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
		require.True(t, ok)
		require.NotNil(t, cachedPtr)
		cached := *cachedPtr
		cached.expiresAt = time.Now().Add(-time.Second).UnixNano()
		gatewayForwardingCache.Store(&cached)
	}
	expire()
	require.False(t, svc.cachedUpstreamChargedFailureSettings().Enabled)
	require.Equal(t, 1, repo.getMultipleCalls)
	repo.readErr = errors.New("settings unavailable")
	svc.GetGatewayForwardingSettings(ctx)
	require.False(t, svc.cachedUpstreamChargedFailureSettings().Enabled)
	require.Equal(t, 2, repo.getMultipleCalls)
	repo.readErr = nil
	repo.data[SettingKeyUpstreamChargedFailure] = "invalid"
	expire()
	svc.GetGatewayForwardingSettings(ctx)
	require.False(t, svc.cachedUpstreamChargedFailureSettings().Enabled)
	require.Equal(t, 3, repo.getMultipleCalls)
}

func TestChargedFailureSettingsValidation(t *testing.T) {
	defaults := DefaultUpstreamChargedFailureSettings()
	raw, err := json.Marshal(defaults)
	require.NoError(t, err)
	got, err := ParseUpstreamChargedFailureSettings(raw)
	require.NoError(t, err)
	require.Equal(t, defaults, got)
	for _, value := range []any{-1, 121, 1.5, nil, "15"} {
		var fields map[string]any
		require.NoError(t, json.Unmarshal(raw, &fields))
		fields["rate_limit_first_wait_seconds"] = value
		body, err := json.Marshal(fields)
		require.NoError(t, err)
		_, err = ParseUpstreamChargedFailureSettings(body)
		require.ErrorContains(t, err, "rate_limit_first_wait_seconds")
	}
}
