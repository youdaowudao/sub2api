//go:build integration && !red_old

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func (s *AccountRepoSuite) TestGeminiFallbackEditPreservesLatestCooldownAndRevision() {
	account := &service.Account{
		Name: "gemini-fallback-fixture", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1,
		Credentials: map[string]any{"model_mapping": map[string]any{"flash": "A"}, service.GeminiModelFallbacksKey: map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"B"}}}},
		Extra:       map[string]any{},
	}
	s.Require().NoError(s.repo.Create(s.ctx, account))
	stale, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	getRevision := func(a *service.Account) any {
		rows, ok := a.Credentials[service.GeminiModelFallbacksKey].(map[string]any)
		s.Require().True(ok)
		row, ok := rows["flash"].(map[string]any)
		s.Require().True(ok)
		return row["revision"]
	}
	originalRevision := getRevision(stale)
	s.Require().NotEmpty(originalRevision)
	until := time.Now().Add(time.Hour)
	s.Require().NoError(s.repo.SetModelRateLimit(s.ctx, account.ID, "A", until, "fixture"))
	stale.Name = "updated"
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, stale, service.AccountBillingSettingsUpdate{SetName: true}))
	got, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Greater(got.GetModelRateLimitRemainingTime("flash"), time.Minute)
	s.Require().Equal(originalRevision, getRevision(got))
	got.Credentials["model_mapping"] = map[string]any{"flash": "B"}
	got.Credentials[service.GeminiModelFallbacksKey] = map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"A"}}}
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, got, service.AccountBillingSettingsUpdate{GeminiMappingProvided: true, GeminiFallbacksProvided: true}))
	s.Require().Equal("B", got.GetMappedModel("flash"))
	s.Require().NotEqual(originalRevision, getRevision(got))
}

func TestGeminiFallbackBulkConflictRollsBackWholeBatch(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo, ok := NewAccountRepository(client, integrationDB, nil).(*accountRepository)
	require.True(t, ok)
	create := func(name string, withFallback bool) *service.Account {
		a := &service.Account{Name: name, Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, Credentials: map[string]any{"model_mapping": map[string]any{"flash": "A"}}, Extra: map[string]any{}}
		if withFallback {
			a.Credentials[service.GeminiModelFallbacksKey] = map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"B"}}}
		}
		require.NoError(t, repo.Create(ctx, a))
		t.Cleanup(func() {
			// Create uses the committed fixture client and emits an outbox row.
			// Clean only this fixture's account/outbox records, including a bulk event if present.
			cleanupCtx := context.Background()
			_, err := integrationDB.ExecContext(cleanupCtx, "DELETE FROM scheduler_outbox WHERE account_id=$1 OR payload->'account_ids' @> jsonb_build_array($1::bigint)", a.ID)
			require.NoError(t, err)
			require.NoError(t, client.Account.DeleteOneID(a.ID).Exec(cleanupCtx))
		})
		return a
	}
	normal := create("gemini-bulk-normal", false)
	protected := create("gemini-bulk-protected", true)
	_, err := repo.BulkUpdate(ctx, []int64{normal.ID, protected.ID}, service.AccountBulkUpdate{ProtectGeminiFallbackMappings: true, Credentials: map[string]any{"model_mapping": map[string]any{"flash": "changed"}}})
	require.ErrorIs(t, err, service.ErrGeminiFallbackBulkConflict)
	for _, id := range []int64{normal.ID, protected.ID} {
		got, getErr := repo.GetByID(ctx, id)
		require.NoError(t, getErr)
		require.Equal(t, "A", got.GetMappedModel("flash"))
	}
}

func (s *AccountRepoSuite) TestGeminiPreserveUnchangedMappingKeepsOrdinaryAndConcurrentConfig() {
	account := &service.Account{Name: "gemini-preserve-fixture", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, Credentials: map[string]any{"model_mapping": map[string]any{"flash": "A"}, "model_mapping_order": []any{"flash"}}, Extra: map[string]any{}}
	s.Require().NoError(s.repo.Create(s.ctx, account))
	stale, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	delete(stale.Credentials, "model_mapping")
	delete(stale.Credentials, "model_mapping_order")
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, stale, service.AccountBillingSettingsUpdate{GeminiPreserveMapping: true}))
	normal, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Equal("A", normal.GetMappedModel("flash"))
	s.Require().NotEmpty(normal.Credentials["model_mapping_order"])
	// Another administrator enables backup and changes the primary while this old form is open.
	normal.Credentials["model_mapping"] = map[string]any{"flash": "B"}
	normal.Credentials[service.GeminiModelFallbacksKey] = map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"A"}}}
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, normal, service.AccountBillingSettingsUpdate{GeminiMappingProvided: true, GeminiFallbacksProvided: true}))
	delete(stale.Credentials, "model_mapping")
	delete(stale.Credentials, "model_mapping_order")
	s.Require().NoError(s.repo.UpdateWithAccountBillingSettings(s.ctx, stale, service.AccountBillingSettingsUpdate{GeminiPreserveMapping: true}))
	got, err := s.repo.GetByID(s.ctx, account.ID)
	s.Require().NoError(err)
	s.Require().Equal("B", got.GetMappedModel("flash"))
	s.Require().True(service.HasGeminiModelFallbacks(got.Credentials))
}

func (s *AccountRepoSuite) TestRejectExplicitGeminiFallbackOnOtherPlatform() {
	a := &service.Account{Name: "non-gemini-fallback-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Priority: 1, Credentials: map[string]any{"model_mapping": map[string]any{"flash": "A"}}, Extra: map[string]any{}}
	s.Require().NoError(s.repo.Create(s.ctx, a))
	a.Credentials[service.GeminiModelFallbacksKey] = map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"B"}}}
	s.Require().Error(s.repo.UpdateWithAccountBillingSettings(s.ctx, a, service.AccountBillingSettingsUpdate{GeminiFallbacksProvided: true}))
}
