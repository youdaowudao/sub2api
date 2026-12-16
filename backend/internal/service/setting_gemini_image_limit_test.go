//go:build !red_old

package service

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestGeminiImageLimitPartialSave(t *testing.T) {
	ctx := context.Background()
	for _, state := range []string{"warm", "cold", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			repo := &nativeTPMRefreshRepo{upstreamBalanceSettingTestRepo: upstreamBalanceSettingTestRepo{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}}}
			svc := NewSettingService(repo, &config.Config{})
			settings, err := svc.GetAllSettings(ctx)
			require.NoError(t, err)
			require.Equal(t, 200, settings.GeminiImageResponseReadMaxMiB)
			if state == "warm" {
				require.Equal(t, 200, svc.GetGeminiImageResponseReadMaxMiB(ctx))
			}
			settings.GeminiImageResponseReadMaxMiB = 312
			repo.getAllErr = errors.New("partial refresh failed")
			err = svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: {}})
			require.NoError(t, err)
			require.Equal(t, "312", repo.data[SettingKeyGeminiImageResponseReadMaxMiB])
			want := 312
			if state == "unavailable" {
				repo.readErr = errors.New("cache read failed")
				want = 200
			}
			require.Equal(t, want, svc.GetGeminiImageResponseReadMaxMiB(ctx))
			require.Contains(t, repo.selectedKeys, SettingKeyGeminiImageResponseReadMaxMiB)
			require.Equal(t, 1, repo.getMultipleCalls)
		})
	}
}

func TestGeminiImageLimitStaleRead(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{SettingKeyGeminiImageResponseReadMaxMiB: "250"}},
		started:               make(chan struct{}), release: make(chan struct{}),
	}
	svc := NewSettingService(repo, &config.Config{})
	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	finished := make(chan int, 1)
	go func() { finished <- svc.GetGeminiImageResponseReadMaxMiB(ctx) }()
	<-repo.started
	settings.GeminiImageResponseReadMaxMiB = 0
	err = svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{SettingKeyOpenAINativeTPMStreamRecoveryEnabled: {}})
	close(repo.release)
	require.NoError(t, err)
	require.Zero(t, <-finished)
	require.Zero(t, svc.GetGeminiImageResponseReadMaxMiB(ctx))
}

type geminiImageLimitRaceRepo struct {
	nativeTPMStaleSettingRepo
	getAllCalls int
	failRefresh bool
}

func (r *geminiImageLimitRaceRepo) GetAll(ctx context.Context) (map[string]string, error) {
	r.getAllCalls++
	if r.failRefresh {
		return nil, errors.New("partial refresh failed")
	}
	return r.gatewayTTLSettingRepo.GetAll(ctx)
}

// A read of both fields started before an isolated save must return the saved
// field and the successful database value for the field that was not saved.
func TestGeminiImageLimitColdReadDuringSingleFieldSave(t *testing.T) {
	for _, omit := range []string{SettingKeyGeminiImageResponseReadMaxMiB, SettingKeyOpenAINativeTPMStreamRecoveryEnabled} {
		t.Run(omit, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			ctx := context.Background()
			repo := &geminiImageLimitRaceRepo{nativeTPMStaleSettingRepo: nativeTPMStaleSettingRepo{
				gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}},
				started:               make(chan struct{}), release: make(chan struct{}),
			}}
			svc := NewSettingService(repo, &config.Config{})
			settings, err := svc.GetAllSettings(ctx)
			require.NoError(t, err)
			finished := make(chan gatewayForwardingSettingsResult, 1)
			go func() { finished <- svc.getGatewayForwardingSettingsCached(ctx) }()
			<-repo.started
			repo.failRefresh = true
			settings.OpenAINativeTPMStreamRecoveryEnabled = false
			settings.GeminiImageResponseReadMaxMiB = 312
			err = svc.UpdateSettingsOmitting(ctx, settings, OmittedSettingKeys{omit: {}, SettingKeySiteName: {}})
			close(repo.release)
			require.NoError(t, err)
			got := <-finished
			if omit == SettingKeyGeminiImageResponseReadMaxMiB {
				require.Equal(t, 200, got.geminiImageResponseReadMaxMiB)
				require.False(t, got.openAINativeTPMStreamRecoveryEnabled)
			} else {
				require.Equal(t, 312, got.geminiImageResponseReadMaxMiB)
				require.True(t, got.openAINativeTPMStreamRecoveryEnabled)
			}
		})
	}
}

func TestLegacyFullSettingsFormReusesImageLimitSnapshot(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	const key = SettingKeyGeminiImageResponseReadMaxMiB
	repo := &geminiImageLimitRaceRepo{nativeTPMStaleSettingRepo: nativeTPMStaleSettingRepo{
		gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{key: "312"}},
	}}
	svc := NewSettingService(repo, &config.Config{})
	previous, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	for _, want := range []int{312, 0} {
		if want == 0 {
			// Concurrent explicit save after the old form's snapshot.
			next := *previous
			next.GeminiImageResponseReadMaxMiB = 0
			require.NoError(t, svc.UpdateSettings(ctx, &next))
		}
		form := *previous
		form.GeminiImageResponseReadMaxMiB = 99
		require.NoError(t, svc.UpdateSettingsWithAuthSourceDefaultsOmitting(ctx, &form, nil, OmittedSettingKeys{key: {}}, previous))
		require.Equal(t, 1, repo.getAllCalls)
		require.Equal(t, strconv.Itoa(want), repo.data[key])
		cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
		require.NotNil(t, cached)
		require.Equal(t, want, cached.geminiImageResponseReadMaxMiB)
	}
}
