//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAutoCooldownWritesOnlyWithCurrentPolicyAndAvailableBackup(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	group := mustCreateGroup(t, client, &service.Group{Name: "auto-http-cooldown-regression", Platform: service.PlatformGemini})
	first := mustCreateAccount(t, client, &service.Account{Name: "auto-http-failed", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey})
	second := mustCreateAccount(t, client, &service.Account{Name: "auto-http-backup", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey})
	repo := NewAccountRepository(client, integrationDB, nil).(*accountRepository)
	settings := NewSettingRepository(client).(*settingRepository)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM settings WHERE key=$1", service.SettingKeyAutoUpstreamCooldown)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id IN ($1,$2)", first.ID, second.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", group.ID)
	})
	require.NoError(t, repo.BindGroups(ctx, first.ID, []int64{group.ID}))
	require.NoError(t, repo.BindGroups(ctx, second.ID, []int64{group.ID}))
	params := service.AutoCooldownParams{Enabled: true, FailureThreshold: 5, WindowSeconds: 120, CooldownSeconds: 60}
	raw, err := settings.CompareAndSetAutoCooldown(ctx, 0, params)
	require.NoError(t, err)
	var policy service.AutoCooldownPolicy
	require.NoError(t, json.Unmarshal([]byte(raw), &policy))
	require.EqualValues(t, 1, policy.Revision)
	require.False(t, policy.EffectiveAt.IsZero())
	_, err = settings.CompareAndSetAutoCooldown(ctx, 0, params)
	require.ErrorIs(t, err, service.ErrAutoCooldownConflict)

	digest := sha256.Sum256(nil)
	evidence := func(id int64) service.AutoCooldownAccount {
		return service.AutoCooldownAccount{
			ID: id, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Model: "gemini-example", Scope: "scope",
			BaseFingerprint: hex.EncodeToString(digest[:]),
			RoutingFields: json.RawMessage(`{"model_mapping":null,"openai_capabilities":null,"api_protocol":null,"openai_responses_mode":null,
				"openai_responses_supported":null,"openai_passthrough":null,"openai_oauth_passthrough":null,"openai_passthrough_model_filter":null}`),
		}
	}
	change := service.AutoCooldownWrite{
		Failure: service.AutoCooldownFailure{Account: evidence(first.ID), Policy: policy},
		Backup:  evidence(second.ID), Oldest: time.Now().Add(-time.Second), GroupID: group.ID, Route: "gemini:generateContent",
	}
	require.NoError(t, repo.SetRateLimited(ctx, second.ID, time.Now().Add(time.Minute)))
	applied, err := repo.ApplyAutoCooldown(ctx, change)
	require.NoError(t, err)
	require.False(t, applied)
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET rate_limit_reset_at=NULL WHERE id=$1", second.ID)
	require.NoError(t, err)
	applied, err = repo.ApplyAutoCooldown(ctx, change)
	require.NoError(t, err)
	require.True(t, applied)
	first.Extra = map[string]any{service.AutoHTTPCooldownsExtraKey: map[string]any{"forged": true}}
	require.NoError(t, repo.Update(ctx, first))
	require.NoError(t, repo.ClearModelRateLimits(ctx, first.ID))
	stored, err := repo.GetByID(ctx, first.ID)
	require.NoError(t, err)
	require.Contains(t, stored.Extra, service.AutoHTTPCooldownsExtraKey)
	cooldowns, ok := stored.Extra[service.AutoHTTPCooldownsExtraKey].(map[string]any)
	require.True(t, ok)
	require.Contains(t, cooldowns, "scope")
	require.NotContains(t, cooldowns, "forged")
	params.Enabled = false
	_, err = settings.CompareAndSetAutoCooldown(ctx, 1, params)
	require.NoError(t, err)
	change.Failure.Account.Scope = "other"
	applied, err = repo.ApplyAutoCooldown(ctx, change)
	require.NoError(t, err)
	require.False(t, applied)
}

func TestAutoCooldownRedisWindowDeduplicatesAndIgnoresLateEvents(t *testing.T) {
	ctx := context.Background()
	cache := NewTempUnschedCache(testRedis(t)).(*tempUnschedCache)
	now := time.Now()
	failure := service.AutoCooldownFailure{
		Account: service.AutoCooldownAccount{ID: 10, Scope: "model"},
		Policy: service.AutoCooldownPolicy{
			AutoCooldownParams: service.AutoCooldownParams{FailureThreshold: 5, WindowSeconds: 120},
			Revision:           1, EffectiveAt: now.Add(-10 * time.Minute),
		},
		EventID: "late", At: now.Add(-121 * time.Second),
	}
	oldest, err := cache.RecordAutoCooldownFailure(ctx, failure, true)
	require.NoError(t, err)
	require.True(t, oldest.IsZero())
	failure.At = now.Add(-time.Second)
	for i := 0; i < 5; i++ {
		failure.EventID = strconv.Itoa(i)
		oldest, err = cache.RecordAutoCooldownFailure(ctx, failure, true)
		require.NoError(t, err)
		require.Equal(t, i < 4, oldest.IsZero())
		oldest, err = cache.RecordAutoCooldownFailure(ctx, failure, true)
		require.NoError(t, err)
		require.True(t, oldest.IsZero(), "duplicate during the window must not claim again")
	}
}
