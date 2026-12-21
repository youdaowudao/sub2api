//go:build integration && !red_old

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUpstreamRequestIDDetectionPersistsAndFencesEdits(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	cache := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, cache)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name: "upstream-id-once", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://relay.example/v1"},
	})
	before, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	first := map[string]any{"checked": true, "header": "X-Client-Request-ID"}
	saved, err := repo.SaveUpstreamRequestIDDetection(ctx, before, first)
	require.NoError(t, err)
	require.Equal(t, first, saved)
	require.Len(t, cache.setAccounts, 1)
	require.Equal(t, first, cache.setAccounts[0].Extra[service.AccountExtraUpstreamRequestIDDetection])
	loser, err := repo.SaveUpstreamRequestIDDetection(ctx, before, map[string]any{"checked": true, "header": "X-Oneapi-Request-Id"})
	require.NoError(t, err)
	require.Equal(t, first, loser)
	require.Len(t, cache.setAccounts, 1, "stale snapshots reuse the committed observation without a new cache refresh")

	// A first bill on another process consumes the winner's durable same-generation result.
	peer := newAccountRepositoryWithSQL(tx.Client(), tx, cache)
	saved, err = peer.SaveUpstreamRequestIDDetection(ctx, before, map[string]any{"checked": true, "header": "X-Oneapi-Request-Id"})
	require.NoError(t, err)
	require.Equal(t, first, saved)
	require.Len(t, cache.setAccounts, 1)
	checked, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	warning := map[string]any{"checked": true, "header": "X-Client-Request-ID", "warning": "missing_header"}
	saved, err = repo.SaveUpstreamRequestIDDetection(ctx, checked, warning)
	require.NoError(t, err)
	require.Equal(t, warning, saved)
	saved, err = repo.SaveUpstreamRequestIDDetection(ctx, before, first)
	require.NoError(t, err)
	require.Equal(t, first, saved)
	require.Len(t, cache.setAccounts, 2, "the late first response cannot overwrite the warning or issue another refresh")

	// An unrelated edit submitted from a stale form must retain the observation.
	before.Name = "ordinary edit"
	require.NoError(t, repo.Update(ctx, before))
	loaded, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, warning, loaded.Extra[service.AccountExtraUpstreamRequestIDDetection])

	// Editing the explicit header resets the generation, including when a
	// previous request returns after the edit.
	stale := loaded
	editable, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	editable.Extra[service.AccountExtraUpstreamRequestIDHeader] = "X-Oneapi-Request-Id"
	require.NoError(t, repo.Update(ctx, editable))
	pending, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	state, ok := pending.Extra[service.AccountExtraUpstreamRequestIDDetection].(map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, state["generation"])
	require.NotContains(t, state, "checked")
	saved, err = repo.SaveUpstreamRequestIDDetection(ctx, stale, map[string]any{"checked": true, "header": "X-Client-Request-ID", "warning": "missing_header"})
	require.NoError(t, err)
	require.Nil(t, saved)

	caseEdit, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	caseEdit.Extra[service.AccountExtraUpstreamRequestIDHeader] = "x-oneapi-request-id"
	require.NoError(t, repo.Update(ctx, caseEdit))
	manual := map[string]any{"generation": state["generation"], "checked": true, "header": "X-Oneapi-Request-Id", "warning": "manual_mismatch"}
	saved, err = repo.SaveUpstreamRequestIDDetection(ctx, pending, manual)
	require.NoError(t, err)
	require.Equal(t, manual, saved)
	loaded, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	require.Equal(t, manual, loaded.Extra[service.AccountExtraUpstreamRequestIDDetection])
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, loaded, service.AccountBillingSettingsUpdate{RecheckUpstreamRequestID: true}))
	after, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	newState, ok := after.Extra[service.AccountExtraUpstreamRequestIDDetection].(map[string]any)
	require.True(t, ok)
	require.NotEqual(t, state["generation"], newState["generation"])
	require.NotContains(t, newState, "checked")
	require.Equal(t, "x-oneapi-request-id", service.UpstreamRequestIDHeaderName(after))
}

func TestUpstreamRequestIDDetectionResetsForCustomRelayEdit(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	account := mustCreateAccount(t, tx.Client(), &service.Account{
		Name: "upstream-id-custom-relay", Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth,
		Extra: map[string]any{"custom_base_url_enabled": true, "custom_base_url": "https://first.example"},
	})
	loaded, err := repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	first := map[string]any{"checked": true, "header": "X-Client-Request-ID"}
	_, err = repo.SaveUpstreamRequestIDDetection(ctx, loaded, first)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateExtra(ctx, account.ID, map[string]any{"custom_base_url": "https://second.example"}))
	loaded, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	pending, ok := loaded.Extra[service.AccountExtraUpstreamRequestIDDetection].(map[string]any)
	require.True(t, ok)
	require.NotEmpty(t, pending["generation"])
	require.NotContains(t, pending, "checked")
	count, err := repo.BulkUpdate(ctx, []int64{account.ID}, service.AccountBulkUpdate{
		Extra: map[string]any{service.AccountExtraUpstreamRequestIDHeader: "X-Oneapi-Request-Id"},
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
	loaded, err = repo.GetByID(ctx, account.ID)
	require.NoError(t, err)
	next, ok := loaded.Extra[service.AccountExtraUpstreamRequestIDDetection].(map[string]any)
	require.True(t, ok)
	require.NotEqual(t, pending["generation"], next["generation"])
	require.NotContains(t, next, "checked")
	require.Equal(t, "X-Oneapi-Request-Id", service.UpstreamRequestIDHeaderName(loaded))
}
