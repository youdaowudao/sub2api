//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/stretchr/testify/require"
)

func TestGlobalAccessIPBlacklistParse(t *testing.T) {
	got, err := ParseGlobalAccessIPBlacklist(`[" 192.0.2.1 ","::ffff:192.0.2.1","2001:0db8::1","198.51.100.99/24","198.51.100.0/24","2001:db8:2::abcd/64",""]`)
	require.NoError(t, err)
	require.Equal(t, []string{"192.0.2.1", "2001:db8::1", "198.51.100.0/24", "2001:db8:2::/64"}, got)
	got, err = ParseGlobalAccessIPBlacklist(`[]`)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Empty(t, got)
	for _, raw := range []string{"", "null", "{}", `[null]`, `[1]`, `["192.0.2.1","invalid"]`, `["2001:db8::/129"]`} {
		_, err := ParseGlobalAccessIPBlacklist(raw)
		require.Equal(t, "GLOBAL_ACCESS_IP_BLACKLIST_INVALID", infraerrors.Reason(err), raw)
	}
}

func requireGlobalIPBlocked(t *testing.T, ops *OpsService, address string, blocked bool) {
	t.Helper()
	allowed, _ := ip.CheckIPRestrictionWithCompiledRules(address, nil, ops.GlobalAccessIPBlacklistRules())
	require.Equal(t, blocked, !allowed, address)
}

func TestGlobalAccessIPBlacklistPersistenceAndRefresh(t *testing.T) {
	ctx := context.Background()
	repo := newRuntimeSettingRepoStub()
	repo.values[SettingKeyRegistrationIPBlacklist] = `["203.0.113.2"]`
	ops := &OpsService{settingRepo: repo, cfg: &config.Config{}}
	ops.initRuntimeSettings(ctx)
	require.Equal(t, 1, repo.getMultipleCalls)
	require.Zero(t, ops.GlobalAccessIPBlacklistRules().PatternCount)
	other := &OpsService{settingRepo: repo}
	other.initRuntimeSettings(ctx)
	entries, err := ops.GetGlobalAccessIPBlacklist(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{}, entries)
	saved, err := ops.SetGlobalAccessIPBlacklist(ctx, `[" 192.0.2.1 ","2001:db8:2::1/64","192.0.2.1"]`, "203.0.113.1")
	require.NoError(t, err)
	require.Equal(t, []string{"192.0.2.1", "2001:db8:2::/64"}, saved)
	require.Equal(t, `["192.0.2.1","2001:db8:2::/64"]`, repo.values[SettingKeyGlobalAccessIPBlacklist])
	require.Equal(t, `["203.0.113.2"]`, repo.values[SettingKeyRegistrationIPBlacklist])
	require.Equal(t, 1, repo.setCalls)
	require.Equal(t, 1, repo.getValueCalls)
	require.Equal(t, 2, repo.getMultipleCalls)
	for range 100 {
		requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
		requireGlobalIPBlocked(t, ops, "2001:db8:2::9", true)
		requireGlobalIPBlocked(t, ops, "203.0.113.2", false)
	}
	require.Equal(t, 1, repo.getValueCalls)
	require.Equal(t, 2, repo.getMultipleCalls)

	requireGlobalIPBlocked(t, other, "192.0.2.1", false)
	require.NoError(t, other.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, other, "192.0.2.1", true)
	restarted := &OpsService{settingRepo: repo}
	restarted.initRuntimeSettings(ctx)
	requireGlobalIPBlocked(t, restarted, "192.0.2.1", true)
	ops.SetMonitoringEnabled(false)
	ops.storeAdvancedSettingsSnapshot(defaultOpsAdvancedSettings())
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)

	// An unsuccessful database write cannot change the live snapshot.
	repo.setFn = func(string, string) error { return errors.New("write unavailable") }
	_, err = ops.SetGlobalAccessIPBlacklist(ctx, `[]`, "")
	require.Error(t, err)
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
	repo.setFn = nil
	repo.values[SettingKeyGlobalAccessIPBlacklist] = `["192.0.2.1",null]`
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
	entries, err = ops.GetGlobalAccessIPBlacklist(ctx)
	require.NoError(t, err)
	require.Nil(t, entries)
	repo.getValueFn = func(string) (string, error) { return "", errors.New("read unavailable") }
	_, err = ops.GetGlobalAccessIPBlacklist(ctx)
	require.Error(t, err)
	repo.getValueFn = nil
	entries, err = ops.SetGlobalAccessIPBlacklist(ctx, `[]`, "")
	require.NoError(t, err)
	require.Equal(t, []string{}, entries)
	require.Equal(t, "[]", repo.values[SettingKeyGlobalAccessIPBlacklist])
	requireGlobalIPBlocked(t, ops, "192.0.2.1", false)
	require.NoError(t, other.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, other, "192.0.2.1", false)
	// Removing the setting externally is equivalent to clearing the list.
	repo.values[SettingKeyGlobalAccessIPBlacklist] = `["192.0.2.1"]`
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	delete(repo.values, SettingKeyGlobalAccessIPBlacklist)
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, ops, "192.0.2.1", false)
}

func TestGlobalAccessIPBlacklistRejectUnsafeSaves(t *testing.T) {
	repo := newRuntimeSettingRepoStub()
	ops := &OpsService{settingRepo: repo}
	for _, tc := range []struct{ raw, client, code string }{
		{`[null]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_INVALID"},
		{`["203.0.113.0/24"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_SELF_LOCK"},
		{`["2001:db8::/64"]`, "2001:db8::1", "GLOBAL_ACCESS_IP_BLACKLIST_SELF_LOCK"},
		{`["192.0.2.1"]`, "", "GLOBAL_ACCESS_IP_BLACKLIST_IP_UNKNOWN"},
		{`["127.0.0.1"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["127.0.0.0/8"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["::ffff:127.0.0.1"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["0.0.0.0/1"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["::1/128"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["::/0"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
		{`["::/1"]`, "203.0.113.1", "GLOBAL_ACCESS_IP_BLACKLIST_HEALTHCHECK"},
	} {
		_, err := ops.SetGlobalAccessIPBlacklist(context.Background(), tc.raw, tc.client)
		require.Equal(t, tc.code, infraerrors.Reason(err), tc.raw)
		require.Zero(t, repo.setCalls)
		require.Nil(t, ops.GlobalAccessIPBlacklistRules())
	}
}

func TestGlobalAccessIPBlacklistRefreshFailureIsolation(t *testing.T) {
	ctx := context.Background()
	cfg := testWSIngressCfg()
	gateway := &OpenAIGatewayService{cfg: cfg}
	repo := &wsIngressBlockingRepo{runtimeSettingRepoStub: newRuntimeSettingRepoStub(), fail: true}
	ops := &OpsService{settingRepo: repo, cfg: cfg, openAIGatewayService: gateway}
	ops.initRuntimeSettings(ctx)
	require.Nil(t, ops.GlobalAccessIPBlacklistRules())
	repo.fail = false
	repo.values[SettingKeyGlobalAccessIPBlacklist] = `["192.0.2.1"]`
	repo.values[SettingKeyWSIngressSettings] = `{invalid}`
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
	repo.values[SettingKeyGlobalAccessIPBlacklist] = `null`
	delete(repo.values, SettingKeyWSIngressSettings)
	require.NoError(t, ops.RefreshRuntimeSettings(ctx))
	require.True(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
	repo.fail = true
	require.Error(t, ops.RefreshRuntimeSettings(ctx))
	requireGlobalIPBlocked(t, ops, "192.0.2.1", true)
}

func TestGlobalAccessIPBlacklistSerializesSaveAndRefresh(t *testing.T) {
	ctx := context.Background()
	repo := &wsIngressBlockingRepo{runtimeSettingRepoStub: newRuntimeSettingRepoStub()}
	repo.values[SettingKeyGlobalAccessIPBlacklist] = `["192.0.2.1"]`
	ops := &OpsService{settingRepo: repo}
	ops.initRuntimeSettings(ctx)
	repo.entered, repo.release = make(chan struct{}), make(chan struct{})
	refreshed := make(chan error, 1)
	go func() { refreshed <- ops.RefreshRuntimeSettings(ctx) }()
	<-repo.entered
	saved := make(chan error, 1)
	go func() {
		_, err := ops.SetGlobalAccessIPBlacklist(ctx, `["192.0.2.2"]`, "203.0.113.1")
		saved <- err
	}()
	select {
	case err := <-saved:
		close(repo.release)
		t.Fatalf("save escaped refresh lock: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(repo.release)
	require.NoError(t, <-refreshed)
	require.NoError(t, <-saved)
	requireGlobalIPBlocked(t, ops, "192.0.2.1", false)
	requireGlobalIPBlocked(t, ops, "192.0.2.2", true)

	// Parallel writes must serialize both commit and publication.
	started, release := make(chan struct{}), make(chan struct{})
	repo.setFn = func(_ string, value string) error {
		if value == `["192.0.2.3"]` {
			close(started)
			<-release
		}
		return nil
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := ops.SetGlobalAccessIPBlacklist(ctx, `["192.0.2.3"]`, "203.0.113.1")
		first <- err
	}()
	<-started
	go func() {
		_, err := ops.SetGlobalAccessIPBlacklist(ctx, `["192.0.2.4"]`, "203.0.113.1")
		second <- err
	}()
	select {
	case err := <-second:
		close(release)
		t.Fatalf("second write escaped save lock: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-first)
	require.NoError(t, <-second)
	require.Equal(t, `["192.0.2.4"]`, repo.values[SettingKeyGlobalAccessIPBlacklist])
	requireGlobalIPBlocked(t, ops, "192.0.2.3", false)
	requireGlobalIPBlocked(t, ops, "192.0.2.4", true)
}

func TestGlobalAccessIPBlacklistNotInPublicSettings(t *testing.T) {
	const blockedAddress = "192.0.2.10"
	repo := &settingPublicRepoStub{values: map[string]string{SettingKeyGlobalAccessIPBlacklist: `["192.0.2.10"]`}}
	settings := NewSettingService(repo, &config.Config{})
	ctx := context.Background()
	public, err := settings.GetPublicSettings(ctx)
	require.NoError(t, err)
	injected, err := settings.GetPublicSettingsForInjection(ctx)
	require.NoError(t, err)
	for _, payload := range []any{public, injected} {
		data, err := json.Marshal(payload)
		require.NoError(t, err)
		require.NotContains(t, string(data), SettingKeyGlobalAccessIPBlacklist)
		require.NotContains(t, string(data), blockedAddress)
	}
}
