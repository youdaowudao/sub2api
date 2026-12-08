//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestManualWhitelistUntouchedFrontendPayloadSurvivesRealAdminUpdate(t *testing.T) {
	var fixture struct {
		Credentials map[string]any `json:"credentials"`
		Payload     struct {
			Credentials map[string]any `json:"credentials"`
			Preserve    bool           `json:"preserve_model_mapping"`
		} `json:"payload"`
	}
	raw, err := os.ReadFile("testdata/whitelist_edit_untouched.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &fixture))
	a, accounts := scheduledWhitelistFixture(t)
	a, err = accounts.GetByID(context.Background(), a.ID)
	require.NoError(t, err)
	a.Credentials = fixture.Credentials
	a.Credentials["api_key"] = "synthetic-private-key"
	require.NoError(t, accounts.Update(context.Background(), a))
	plans := &scheduledTestPlanRepository{db: integrationDB}
	p, acquired, err := plans.CreateAndClaimManualWhitelistRun(context.Background(), scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, acquired)
	before := p.BatchState.ScopeRevision
	admin := service.NewAdminService(&config.Config{}, nil, nil, accounts.(service.AdminAccountRepository), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	updated, err := admin.UpdateAccount(context.Background(), a.ID, &service.UpdateAccountInput{Credentials: fixture.Payload.Credentials, GeminiPreserveMapping: fixture.Payload.Preserve, Name: "renamed fixture"})
	require.NoError(t, err)
	require.Equal(t, before, updated.ScheduledWhitelistState().ScopeRevision)
	require.Equal(t, p.BatchState.ConnectionProof, service.WhitelistConnectionProof(updated))
	// The source JSON is also asserted against the real Vue form output. Here
	// the actual admin merge + repository transaction must keep that evidence.
	closed, _, err := plans.FinishManualWhitelistProbe(context.Background(), p, 0, manualFixtureSuccess(p, 0), true)
	require.NoError(t, err)
	require.False(t, closed.CompletedResult.BatchDetails.Cancelled)
}

func TestWhitelistSharedFrontendPayloadMatrixUsesRealUpdateAndClaim(t *testing.T) {
	var cases []struct {
		Name, Platform, Type string
		Credentials          map[string]any
		Extra                map[string]any
		ServerCredentials    map[string]any `json:"server_credentials"`
		Changed, Strict      bool
		Payload              struct {
			Credentials, Extra map[string]any
			Preserve           bool `json:"preserve_model_mapping"`
		}
	}
	raw, err := os.ReadFile("testdata/whitelist_edit_cases.json")
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &cases))
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			ctx := context.Background()
			a, accounts := scheduledWhitelistFixture(t)
			a.Platform, a.Type, a.Credentials, a.Extra = tc.Platform, tc.Type, tc.Credentials, tc.Extra
			for key, value := range tc.ServerCredentials {
				a.Credentials[key] = value
			}
			require.NoError(t, accounts.Update(ctx, a))
			if !tc.Strict {
				_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(COALESCE(extra,'{}'::jsonb),'{scheduled_whitelist_test}','{"scope_revision":"fixture-sigv4-scope"}'::jsonb,true) WHERE id=$1`, a.ID)
				require.NoError(t, err)
			}
			a, err = accounts.GetByID(ctx, a.ID)
			require.NoError(t, err)
			beforeScope, beforeProof := a.ScheduledWhitelistState().ScopeRevision, service.WhitelistConnectionProof(a)
			if !tc.Strict {
				require.NotEmpty(t, beforeScope)
			}
			plans := &scheduledTestPlanRepository{db: integrationDB}
			var p *service.ScheduledTestPlan
			finished := time.Now()
			if tc.Strict {
				var acquired bool
				p, acquired, err = plans.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, finished), service.ManualWhitelistStartOptions{Concurrency: 1}, finished.Add(5*time.Minute))
				require.NoError(t, err)
				require.True(t, acquired)
				beforeScope = p.BatchState.ScopeRevision
				require.NotEmpty(t, beforeScope)
				finished = time.Now()
				p, _, err = plans.FinishManualWhitelistProbe(ctx, p, 0, service.WhitelistAttempt{Status: "failure", Model: p.BatchState.Models[0].Model, WireProof: "fixture-wire", FinishedAt: finished}, false)
				require.NoError(t, err)
			}
			admin := service.NewAdminService(&config.Config{}, nil, nil, accounts.(service.AdminAccountRepository), nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			updated, err := admin.UpdateAccount(ctx, a.ID, &service.UpdateAccountInput{Credentials: tc.Payload.Credentials, Extra: tc.Payload.Extra, GeminiPreserveMapping: tc.Payload.Preserve})
			require.NoError(t, err)
			if !tc.Changed {
				require.Equal(t, beforeScope, updated.ScheduledWhitelistState().ScopeRevision)
				require.Equal(t, beforeProof, service.WhitelistConnectionProof(updated))
			} else {
				require.NotEqual(t, beforeProof, service.WhitelistConnectionProof(updated))
			}
			if tc.Strict {
				due := finished.Add(2*time.Minute + time.Second)
				next, err := plans.ClaimManualWhitelistWork(ctx, p, due, due.Add(5*time.Minute))
				require.NoError(t, err)
				require.NotNil(t, next)
				if tc.Changed {
					require.True(t, next.CompletedResult.BatchDetails.Cancelled)
				} else {
					require.False(t, next.BatchState.Cancelled)
					require.True(t, service.HasWhitelistInFlight(next.BatchState))
				}
			} else {
				require.Empty(t, service.WhitelistTextTestModels(updated), "SigV4 is intentionally excluded from strict direct-credential testing")
			}
		})
	}
}

func TestManualWhitelistBoundSavePreservesUnknownAndRejectsDeletingIt(t *testing.T) {
	ctx := context.Background()
	a, accountRepo := scheduledWhitelistFixture(t)
	repo := accountRepo.(*accountRepository)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-bad": "gemini-bad", "gemini-good": "gemini-good", "gemini-unknown": "gemini-unknown"}}
	require.NoError(t, repo.Update(ctx, a))
	plans := &scheduledTestPlanRepository{db: integrationDB}
	p, err := plans.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()))
	require.NoError(t, err)
	b := p.BatchState
	first := time.Now().Add(-3 * time.Minute)
	for i, row := range b.Models {
		attempt := service.WhitelistAttempt{Model: row.Model, Status: "success", WireProof: "fixture-wire", FinishedAt: first}
		switch row.Model {
		case "gemini-bad":
			attempt.Status = "failure"
			b.Record(i, attempt)
			attempt.FinishedAt = first.Add(2 * time.Minute)
		case "gemini-unknown":
			attempt.Status, attempt.WireProof = "unknown", ""
		}
		b.Record(i, attempt)
	}
	raw, err := json.Marshal(b)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO scheduled_test_results(plan_id,status,batch_details) VALUES($1,'failed',$2::jsonb)`, p.ID, string(raw))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=false,batch_state=NULL,last_run_at=NOW() WHERE id=$1`, p.ID)
	require.NoError(t, err)
	current, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	current.Credentials["model_mapping"] = map[string]any{"gemini-good": "gemini-good"}
	settings := service.AccountBillingSettingsUpdate{WhitelistRunID: b.RunID, WhitelistScopeRevision: b.ScopeRevision, GeminiMappingProvided: true}
	require.ErrorIs(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings), service.ErrWhitelistTestStale)
	current.Credentials["model_mapping"].(map[string]any)["gemini-unknown"] = "gemini-unknown"
	require.NoError(t, repo.UpdateWithAccountBillingSettings(ctx, current, settings))
	saved, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Contains(t, saved.Credentials["model_mapping"], "gemini-unknown")
	require.NotContains(t, saved.Credentials["model_mapping"], "gemini-bad")
}
