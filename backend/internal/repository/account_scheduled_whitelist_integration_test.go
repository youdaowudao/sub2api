//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestScheduledWhitelistManagedStateAcrossAccountWrites(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, accounts := scheduledWhitelistFixture(t)
	repo := accounts.(*accountRepository)
	a, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	staleForm := *a
	state := service.ScheduledWhitelistState{ScopeRevision: "saved", Paused: map[string]service.WhitelistTestPause{
		"gemini-bad": {PlanID: 1}, "gemini-good": {PlanID: 1},
	}}
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}',$2::jsonb,true) WHERE id=$1`, a.ID, string(raw))
	require.NoError(t, err)
	// A form opened before the server state was written must not overwrite it.
	staleForm.Notes = nil
	staleForm.Extra = map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "forged"}}
	require.NoError(t, repo.Update(ctx, &staleForm))
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "saved", current.ScheduledWhitelistState().ScopeRevision)
	require.Len(t, current.ScheduledWhitelistState().Paused, 2)

	// Generic Extra mutation cannot inject managed state.
	require.NoError(t, repo.UpdateExtra(ctx, a.ID, map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "forged"}}))
	current, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "saved", current.ScheduledWhitelistState().ScopeRevision)

	// Existing credential persistence and bulk paths advance the scope in the
	// original statements, so a removed and subsequently re-added row does
	// not inherit an old pause.
	oldMapping := current.Credentials["model_mapping"]
	current.Credentials["model_mapping"] = map[string]any{"gemini-good": "gemini-good"}
	require.NoError(t, repo.UpdateCredentials(ctx, a.ID, current.Credentials))
	current, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	removed := current.ScheduledWhitelistState()
	require.NotEqual(t, "saved", removed.ScopeRevision)
	require.NotContains(t, removed.Paused, "gemini-bad")
	require.Contains(t, removed.Paused, "gemini-good")
	_, err = repo.BulkUpdate(ctx, []int64{a.ID}, service.AccountBulkUpdate{Credentials: map[string]any{"model_mapping": oldMapping}})
	require.NoError(t, err)
	current, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	readded := current.ScheduledWhitelistState()
	require.NotEqual(t, removed.ScopeRevision, readded.ScopeRevision)
	require.NotContains(t, readded.Paused, "gemini-bad")
	require.Contains(t, readded.Paused, "gemini-good")

	// A real connection change must release old pauses. Raw customer mapping
	// remains untouched and the managed state cannot be copied to new rows.
	current.Credentials["base_url"] = "https://example.invalid"
	require.NoError(t, repo.Update(ctx, current))
	current, err = repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Empty(t, current.ScheduledWhitelistState().Paused)
	require.NotEqual(t, readded.ScopeRevision, current.ScheduledWhitelistState().ScopeRevision)
}

func TestScheduledWhitelistManualSaveRejectsStaleRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, accounts := scheduledWhitelistFixture(t)
	repo := accounts.(*accountRepository)
	saved, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	saved.Credentials["model_mapping"].(map[string]any)["gemini-new"] = "gemini-new"
	saved.Credentials["model_mapping_order"] = []any{"gemini-bad", "gemini-good", "gemini-image", "alias", "gemini-new"}
	require.NoError(t, repo.Update(ctx, saved))
	plans := &scheduledTestPlanRepository{db: integrationDB}
	p, err := plans.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()))
	require.NoError(t, err)
	b := p.BatchState
	first := time.Now().Add(-3 * time.Minute)
	for i, row := range b.Models {
		switch row.Model {
		case "gemini-bad":
			b.Record(i, service.WhitelistAttempt{Status: "failure", WireProof: "fixture-wire-proof", Model: row.Model, FinishedAt: first})
			b.Record(i, service.WhitelistAttempt{Status: "failure", WireProof: "fixture-wire-proof", Model: row.Model, FinishedAt: first.Add(2 * time.Minute)})
		case "gemini-good", "gemini-new":
			b.Record(i, service.WhitelistAttempt{Status: "success", WireProof: "fixture-wire-proof", Model: row.Model, FinishedAt: first})
		default:
			require.Equal(t, "skipped", row.Status)
		}
	}
	// Persist the completed round using the existing history contract. The
	// result does not mutate the whitelist before an explicit saved edit.
	details, err := json.Marshal(b)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO scheduled_test_results(plan_id,status,batch_details) VALUES($1,'failed',$2::jsonb)`, p.ID, string(details))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=false,batch_state=NULL,last_run_at=NOW() WHERE id=$1`, p.ID)
	require.NoError(t, err)
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Contains(t, current.Credentials["model_mapping"], "gemini-bad")
	remove, reason := service.ManualWhitelistRemovalModels(current, b)
	require.Empty(t, reason)
	require.Equal(t, []string{"gemini-bad"}, remove)
	current.Credentials["model_mapping"] = map[string]any{"gemini-good": "gemini-good", "gemini-image": "gemini-image", "alias": "gemini-bad"}
	current.Credentials["model_mapping_order"] = []any{"gemini-good", "gemini-image", "alias"}
	settings := service.AccountBillingSettingsUpdate{WhitelistRunID: "not-this-run", WhitelistScopeRevision: b.ScopeRevision, GeminiMappingProvided: true, GeminiOrderProvided: true}
	require.ErrorIs(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings), service.ErrWhitelistTestStale)
	settings.WhitelistRunID = b.RunID
	// A newer result cannot authorize an editor opened before gemini-new
	// was added to omit that successfully tested model on Save.
	require.ErrorIs(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings), service.ErrWhitelistTestStale)
	current.Credentials["model_mapping"].(map[string]any)["gemini-new"] = "gemini-new"
	current.Credentials["model_mapping_order"] = []any{"gemini-good", "gemini-image", "gemini-new", "alias"}
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings))
	latest, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.NotContains(t, latest.Credentials["model_mapping"], "gemini-bad")
	require.Contains(t, latest.Credentials["model_mapping"], "gemini-good")
	require.Contains(t, latest.Credentials["model_mapping"], "gemini-image")
	require.Contains(t, latest.Credentials["model_mapping"], "gemini-new")
	require.ErrorIs(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings), service.ErrWhitelistTestStale)
}

func TestScheduledWhitelistOAuthRefreshDoesNotUnpause(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := testEntClient(t)
	a := mustCreateAccount(t, client, &service.Account{Name: "whitelist-oauth-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "synthetic-old-token", "refresh_token": "synthetic-old-refresh", "model_mapping": map[string]any{"gpt-test": "gpt-test"}}})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
		require.NoError(t, err)
	})
	repo := NewAccountRepository(client, integrationDB, nil).(*accountRepository)
	old, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	raw, err := json.Marshal(service.ScheduledWhitelistState{ScopeRevision: "keep", Paused: map[string]service.WhitelistTestPause{"gpt-test": {PlanID: 2}}})
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}',$2::jsonb,true) WHERE id=$1`, a.ID, string(raw))
	require.NoError(t, err)
	next := copyJSONMap(old.Credentials)
	next["access_token"] = "synthetic-new-token"
	next["refresh_token"] = "synthetic-new-refresh"
	next["_token_version"] = float64(42)
	ok, err := repo.UpdateOpenAIOAuthCredentialsIfUnchanged(ctx, a.ID, old.Credentials, old.ProxyID, next)
	require.NoError(t, err)
	require.True(t, ok)
	got, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "keep", got.ScheduledWhitelistState().ScopeRevision)
	require.Contains(t, got.ScheduledWhitelistState().Paused, "gpt-test")
}

func TestScheduledWhitelistOpenAIEditorEmptyCompactDefaultsAllowBoundSave(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client := testEntClient(t)
	a := mustCreateAccount(t, client, &service.Account{Name: "whitelist-openai-editor", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "synthetic-key", "model_mapping": map[string]any{"good": "good", "bad": "bad"}}})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
		require.NoError(t, err)
	})
	repo := NewAccountRepository(client, integrationDB, nil).(*accountRepository)
	plans := &scheduledTestPlanRepository{db: integrationDB}
	p, err := plans.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()))
	require.NoError(t, err)
	b := p.BatchState
	first := time.Now().Add(-3 * time.Minute)
	for i, row := range b.Models {
		if row.Model == "bad" {
			b.Record(i, service.WhitelistAttempt{Status: "failure", Model: row.Model, WireProof: "fixture-endpoint", FinishedAt: first})
			b.Record(i, service.WhitelistAttempt{Status: "failure", Model: row.Model, WireProof: "fixture-endpoint", FinishedAt: first.Add(2 * time.Minute)})
		} else {
			b.Record(i, service.WhitelistAttempt{Status: "success", Model: row.Model, WireProof: "fixture-endpoint", FinishedAt: first})
		}
	}
	details, err := json.Marshal(b)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO scheduled_test_results(plan_id,status,batch_details) VALUES($1,'failed',$2::jsonb)`, p.ID, string(details))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=false,batch_state=NULL,last_run_at=NOW() WHERE id=$1`, p.ID)
	require.NoError(t, err)
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	// This is the original editor's ordinary submit shape for an account
	// created without any Compact model mappings.
	current.Credentials["compact_model_mapping"] = map[string]any{}
	current.Credentials["compact_model_mapping_order"] = []any{}
	current.Credentials["model_mapping"] = map[string]any{"good": "good"}
	current.Credentials["model_mapping_order"] = []any{"good"}
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, service.AccountBillingSettingsUpdate{WhitelistRunID: b.RunID, WhitelistScopeRevision: b.ScopeRevision}))
	loaded, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"good": "good"}, loaded.Credentials["model_mapping"])
}
