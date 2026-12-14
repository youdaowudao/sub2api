//go:build integration && !red_old

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountEffortRoundTrip(t *testing.T) {
	tx := testEntTx(t)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	ctx := context.Background()
	a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "effort-test", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Extra: map[string]any{"other": true}})
	load := func() *service.Account { v, err := repo.GetByID(ctx, a.ID); require.NoError(t, err); return v }
	stale := load()
	current := load()
	update := service.AccountBillingSettingsUpdate{SetReasoningEffort: true}
	current.Extra[service.OpenAIEffortKey] = []service.ReasoningEffortMapping{{From: "disabled", To: "high"}}
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, update))
	require.NoError(t, repo.Update(ctx, stale))
	old := load()
	require.Contains(t, old.Extra, service.OpenAIEffortKey)
	current = load()
	delete(current.Extra, service.OpenAIEffortKey)
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, update))
	require.NoError(t, repo.Update(ctx, old))
	fresh := load()
	require.NotContains(t, fresh.Extra, service.OpenAIEffortKey)
	require.Equal(t, true, fresh.Extra["other"])
}
