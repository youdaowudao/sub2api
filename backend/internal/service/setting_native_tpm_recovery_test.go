//go:build !red_old

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestNativeTPMRecoverySettingCache(t *testing.T) {
	const key = SettingKeyOpenAINativeTPMStreamRecoveryEnabled
	for _, tc := range []struct {
		name   string
		values map[string]string
		want   bool
	}{
		{name: "missing", values: map[string]string{}, want: true},
		{name: "true", values: map[string]string{key: "true"}, want: true},
		{name: "false", values: map[string]string{key: "false"}},
		{name: "invalid", values: map[string]string{key: "yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			ctx := context.Background()
			repo := &upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: tc.values}}
			svc := NewSettingService(repo, &config.Config{})
			settings, err := svc.GetAllSettings(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.want, settings.OpenAINativeTPMStreamRecoveryEnabled)
			_, enabled := svc.GetOpenAINativeHTTPStreamSettings(ctx)
			require.Equal(t, tc.want, enabled)
			require.Contains(t, repo.selectedKeys, key)
			require.Equal(t, 1, repo.getMultipleCalls)
			settings.OpenAINativeTPMStreamRecoveryEnabled = !tc.want
			require.NoError(t, svc.UpdateSettings(ctx, settings))
			_, enabled = svc.GetOpenAINativeHTTPStreamSettings(ctx)
			require.Equal(t, !tc.want, enabled)
			require.Equal(t, 1, repo.getMultipleCalls)
			settings.OpenAINativeTPMStreamRecoveryEnabled = tc.want
			require.NoError(t, svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{key: {}}))
			_, enabled = svc.GetOpenAINativeHTTPStreamSettings(ctx)
			require.Equal(t, !tc.want, enabled)
			require.Equal(t, 1, repo.getMultipleCalls)
		})
	}
}

func TestNativeTPMRecoverySettingReadFailure(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	repo := &upstreamBalanceSettingTestRepo{readErr: errors.New("storage failure")}
	svc := NewSettingService(repo, &config.Config{})
	mode, enabled := svc.GetOpenAINativeHTTPStreamSettings(context.Background())
	require.Equal(t, OpenAITTFTModeSemantic, mode)
	require.False(t, enabled)
	require.Equal(t, 1, repo.getMultipleCalls)
	cached, ok := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	require.True(t, ok)
	require.NotNil(t, cached)
	expired := *cached
	expired.expiresAt = time.Now().Add(-time.Second).UnixNano()
	gatewayForwardingCache.Store(&expired)
	repo.readErr = nil
	_, enabled = svc.GetOpenAINativeHTTPStreamSettings(context.Background())
	require.True(t, enabled)
	require.Equal(t, 2, repo.getMultipleCalls)
}

type nativeTPMStaleSettingRepo struct {
	gatewayTTLSettingRepo
	started, release chan struct{}
}

func (r *nativeTPMStaleSettingRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	values, err := r.gatewayTTLSettingRepo.GetMultiple(ctx, keys)
	close(r.started)
	<-r.release
	return values, err
}

func TestNativeTPMRecoverySettingStaleReadCannotUndoSave(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: "true"}},
		started:               make(chan struct{}), release: make(chan struct{}),
	}
	svc := NewSettingService(repo, &config.Config{})
	finished := make(chan bool, 1)
	go func() {
		_, enabled := svc.GetOpenAINativeHTTPStreamSettings(ctx)
		finished <- enabled
	}()
	<-repo.started
	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	require.True(t, settings.OpenAINativeTPMStreamRecoveryEnabled)
	settings.OpenAINativeTPMStreamRecoveryEnabled = false
	// Release only after the successful write has published the new value.
	err = svc.UpdateSettings(ctx, settings)
	close(repo.release)
	require.NoError(t, err)
	require.False(t, <-finished)
	_, enabled := svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.False(t, enabled)
}

type nativeTPMRefreshRepo struct {
	upstreamBalanceSettingTestRepo
	getAllErr        error
	writeErr         error
	started, release chan struct{}
}

func (r *nativeTPMRefreshRepo) GetAll(ctx context.Context) (map[string]string, error) {
	if r.getAllErr != nil {
		return nil, r.getAllErr
	}
	data, err := r.gatewayTTLSettingRepo.GetAll(ctx)
	if r.started != nil {
		close(r.started)
		<-r.release
	}
	return data, err
}

func (r *nativeTPMRefreshRepo) SetMultiple(ctx context.Context, values map[string]string) error {
	if r.writeErr != nil {
		return r.writeErr
	}
	return r.gatewayTTLSettingRepo.SetMultiple(ctx, values)
}

func TestNativeTPMRecoverySettingSaveAndRefreshFailures(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &nativeTPMRefreshRepo{upstreamBalanceSettingTestRepo: upstreamBalanceSettingTestRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: "true"}},
	}}
	svc := NewSettingService(repo, &config.Config{})
	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	_, enabled := svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.True(t, enabled)
	settings.OpenAINativeTPMStreamRecoveryEnabled = false
	repo.writeErr = errors.New("write failed")
	require.Error(t, svc.UpdateSettings(ctx, settings))
	_, enabled = svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.True(t, enabled)
	require.Equal(t, "true", repo.data[SettingKeyOpenAINativeTPMStreamRecoveryEnabled])
	repo.writeErr = nil
	repo.getAllErr = errors.New("partial refresh failed")
	require.NoError(t, svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{SettingKeySiteName: {}}))
	_, enabled = svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.False(t, enabled)
	require.Equal(t, "false", repo.data[SettingKeyOpenAINativeTPMStreamRecoveryEnabled])
	require.Equal(t, 1, repo.getMultipleCalls)
}

func TestNativeTPMRecoverySettingStalePartialRefreshCannotUndoSave(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &nativeTPMRefreshRepo{upstreamBalanceSettingTestRepo: upstreamBalanceSettingTestRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: "true"}},
	}}
	cfg := &config.Config{}
	cfg.SetForwardedClientIPSettings(false, []string{"X-Old-IP"})
	svc := NewSettingService(repo, cfg)
	old, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	_, enabled := svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.True(t, enabled)
	next := *old
	next.OpenAINativeTPMStreamRecoveryEnabled = false
	next.GeminiImageResponseReadMaxMiB = 314
	next.APIKeyACLTrustForwardedIP = true
	next.ForwardedClientIPHeaders = []string{"X-New-IP"}
	repo.started, repo.release = make(chan struct{}), make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		finished <- svc.UpdateSettingsOmitting(ctx, old, OmittedSettingKeys{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: {}})
	}()
	<-repo.started
	err = svc.UpdateSettings(ctx, &next)
	close(repo.release)
	require.NoError(t, err)
	require.NoError(t, <-finished)
	require.Equal(t, 314, svc.GetGeminiImageResponseReadMaxMiB(ctx))
	_, enabled = svc.GetOpenAINativeHTTPStreamSettings(ctx)
	require.False(t, enabled)
	require.Equal(t, "false", repo.data[SettingKeyOpenAINativeTPMStreamRecoveryEnabled])
	require.True(t, cfg.ForwardedClientIPSettings().TrustForwardedIP)
	require.Equal(t, []string{"X-New-Ip"}, cfg.ForwardedClientIPSettings().Headers)
	require.Equal(t, 1, repo.getMultipleCalls)
}
