//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func TestWhitelistBatchRetriesOnlyFirstFailuresAfterTwoMinutes(t *testing.T) {
	now := time.Now()
	b := &WhitelistBatchState{Models: []WhitelistModelResult{{Model: "a", Status: "pending"}, {Model: "b", Status: "pending"}, {Model: "c", Status: "pending"}}}
	index, _ := b.Next(now)
	require.Equal(t, 0, index)
	b.Record(index, WhitelistAttempt{Status: "failure", WireProof: "fixture-wire-proof", Model: "a", FinishedAt: now})
	index, _ = b.Next(now.Add(3 * time.Minute))
	require.Equal(t, 1, index, "finish the first pass before retrying")
	b.Record(index, WhitelistAttempt{Status: "success", WireProof: "fixture-wire-proof", Model: "b", FinishedAt: now.Add(time.Second)})
	index, _ = b.Next(now)
	require.Equal(t, 2, index)
	b.Record(index, WhitelistAttempt{Status: "unknown", Model: "c", FinishedAt: now.Add(2 * time.Second)})
	index, retry := b.Next(now.Add(119 * time.Second))
	require.Equal(t, -1, index)
	require.NotNil(t, retry)
	require.Equal(t, now.Add(2*time.Minute), *retry)
	index, _ = b.Next(now.Add(2 * time.Minute))
	require.Equal(t, 0, index)
	b.Record(index, WhitelistAttempt{Status: "failure", WireProof: "fixture-wire-proof", Model: "a", FinishedAt: now.Add(2 * time.Minute)})
	index, retry = b.Next(now.Add(4 * time.Minute))
	require.Equal(t, -1, index)
	require.Nil(t, retry)
	require.Equal(t, "failure", b.Models[0].Status)
	require.Equal(t, "success", b.Models[1].Status)
	require.Equal(t, "unknown", b.Models[2].Status)
	require.Len(t, b.Models[1].Attempts, 1)
	require.Len(t, b.Models[2].Attempts, 1)
}

func validManualWhitelistFixture() (*Account, *WhitelistBatchState) {
	a := &Account{ID: 9, Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"gemini-a": "gemini-a", "gemini-b": "gemini-b", "gemini-c": "gemini-c", "gemini-image": "gemini-image"}, "model_mapping_order": []any{"gemini-c", "gemini-b", "gemini-a", "gemini-image"}}, Extra: map[string]any{ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "saved-r1"}}}
	now := time.Now().Add(-3 * time.Minute)
	b := &WhitelistBatchState{RunID: "run-1", ScopeRevision: "saved-r1", ConnectionProof: WhitelistConnectionProof(a), StartedAt: now.Add(-time.Second), Models: []WhitelistModelResult{
		{Model: "gemini-c", Status: "success", Attempts: []WhitelistAttempt{{Model: "gemini-c", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: now}}},
		{Model: "gemini-b", Status: "success", Attempts: []WhitelistAttempt{{Model: "gemini-b", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: now}, {Model: "gemini-b", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: now.Add(2 * time.Minute)}}},
		{Model: "gemini-a", Status: "failure", Attempts: []WhitelistAttempt{{Model: "gemini-a", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: now}, {Model: "gemini-a", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: now.Add(2 * time.Minute)}}},
		{Model: "gemini-image", Status: "skipped"},
	}}
	return a, b
}

func TestManualWhitelistRemovalModelsRejectsIncompleteOrStaleRuns(t *testing.T) {
	a, b := validManualWhitelistFixture()
	remove, reason := ManualWhitelistRemovalModels(a, b)
	require.Empty(t, reason)
	require.Equal(t, []string{"gemini-a"}, remove, "retain initial and retried successes, and untested media")

	for _, tc := range []struct {
		name, reason string
		mutate       func(*Account, *WhitelistBatchState)
	}{
		{"unknown is retained", "", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Status = "unknown" }},
		{"wrong actual model", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Attempts[0].Model = "different" }},
		{"missing wire proof on initial success", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[0].Attempts[0].WireProof = "" }},
		{"missing initial failure wire proof", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Attempts[0].WireProof = "" }},
		{"missing retry wire proof", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Attempts[1].WireProof = "" }},
		{"different retry protocol on failure", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Attempts[1].WireProof = "other-wire-proof" }},
		{"different retry protocol on success", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[1].Attempts[1].WireProof = "other-wire-proof" }},
		{"premature retry", "incomplete", func(_ *Account, b *WhitelistBatchState) {
			b.Models[2].Attempts[1].FinishedAt = b.Models[2].Attempts[0].FinishedAt.Add(time.Minute)
		}},
		{"no confirmed retry", "incomplete", func(_ *Account, b *WhitelistBatchState) { b.Models[2].Attempts = b.Models[2].Attempts[:1] }},
		{"cancelled", "cancelled", func(_ *Account, b *WhitelistBatchState) { b.Cancelled = true }},
		{"in flight", "cancelled", func(_ *Account, b *WhitelistBatchState) { b.InFlight = "gemini-a" }},
		{"no success", "no_success", func(_ *Account, b *WhitelistBatchState) {
			for i := range b.Models[:3] {
				row := &b.Models[i]
				row.Status = "failure"
				row.Attempts = []WhitelistAttempt{{Model: row.Model, Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: time.Now().Add(-3 * time.Minute)}, {Model: row.Model, Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}}
			}
		}},
		{"deleted and re-added", "stale", func(a *Account, _ *WhitelistBatchState) {
			a.Extra[ScheduledWhitelistExtraKey] = map[string]any{"scope_revision": "saved-r2"}
		}},
		{"changed connection", "stale", func(a *Account, _ *WhitelistBatchState) { a.Credentials["base_url"] = "https://fixture.invalid" }},
		{"missing eligible model", "stale", func(_ *Account, b *WhitelistBatchState) { b.Models = b.Models[1:] }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := validManualWhitelistFixture()
			tc.mutate(a, b)
			remove, reason := ManualWhitelistRemovalModels(a, b)
			require.Equal(t, tc.reason, reason)
			require.Empty(t, remove)
		})
	}
}

func TestWhitelistRunPublicViewOmitsConnectionLeaseAndWireProof(t *testing.T) {
	_, b := validManualWhitelistFixture()
	b.LeaseToken = "secret-lease-fixture"
	body, err := json.Marshal(ManualWhitelistRunView{Plan: &ScheduledTestPlan{BatchState: b, Batch: b.View()}, Result: &ScheduledTestResult{BatchDetails: b, Batch: b.View()}})
	require.NoError(t, err)
	require.Contains(t, string(body), b.RunID)
	require.NotContains(t, string(body), b.LeaseToken)
	require.NotContains(t, string(body), b.ConnectionProof)
	require.NotContains(t, string(body), "connection_proof")
	require.NotContains(t, string(body), "lease_token")
	require.NotContains(t, string(body), "wire_proof")
	require.NotContains(t, string(body), "fixture-wire-proof")
	require.Equal(t, "fixture-wire-proof", b.Models[2].Attempts[1].WireProof, "projecting the view must not erase the persisted proof")
	stored, err := json.Marshal(b)
	require.NoError(t, err)
	require.Contains(t, string(stored), "fixture-wire-proof", "proof must survive a worker restart")
}

func TestWhitelistManagementKeysCannotCreateOrStartNewBatch(t *testing.T) {
	svc := NewScheduledTestService(nil, nil, nil)
	for _, ctx := range []context.Context{
		WithSingleScheduledPlans(context.Background()),
		adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}),
		adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{}),
	} {
		_, err := svc.CreatePlan(ctx, &ScheduledTestPlan{Kind: ScheduledTestWhitelistPeriodic, CronExpression: "*/30 * * * *"})
		require.Error(t, err)
		_, err = svc.StartManualWhitelistRun(ctx, 2)
		require.Error(t, err)
		_, err = svc.GetManualWhitelistRun(ctx, 2)
		require.Error(t, err)
		_, err = svc.CancelManualWhitelistRun(ctx, 2, "run-1")
		require.Error(t, err)
		_, err = svc.UpdatePlan(ctx, &ScheduledTestPlan{Kind: ScheduledTestWhitelistPeriodic, CronExpression: "*/30 * * * *"})
		require.Error(t, err)
	}
	_, err := svc.CreatePlan(context.Background(), &ScheduledTestPlan{Kind: ScheduledTestWhitelistManual, CronExpression: "*/30 * * * *"})
	require.Error(t, err, "manual runs are not accepted on the periodic plan CRUD")
}

type whitelistRunnerStore struct {
	ScheduledWhitelistRepo
	claim          *ScheduledTestPlan
	index          int
	finish         func(*ScheduledTestPlan, int, WhitelistAttempt, bool) (*ScheduledTestPlan, int, bool, error)
	claims, rounds int
	roundNext      time.Time
}

func (r *whitelistRunnerStore) ClaimWhitelistStep(_ context.Context, _ *ScheduledTestPlan, _, _ time.Time) (*ScheduledTestPlan, int, error) {
	r.claims++
	return r.claim, r.index, nil
}
func (r *whitelistRunnerStore) FinishWhitelistStep(ctx context.Context, p *ScheduledTestPlan, index int, attempt WhitelistAttempt, allowNext bool) (*ScheduledTestPlan, int, bool, error) {
	if ctx.Err() != nil {
		return nil, -1, false, ctx.Err()
	}
	return r.finish(p, index, attempt, allowNext)
}
func (r *whitelistRunnerStore) FinishWhitelistRound(_ context.Context, _ *ScheduledTestPlan, next time.Time) error {
	r.rounds++
	r.roundNext = next
	return nil
}

func testRunnerClaim(kind string) *ScheduledTestPlan {
	return &ScheduledTestPlan{ID: 13, AccountID: 7, Enabled: true, Kind: kind, CronExpression: "*/30 * * * *", BatchState: &WhitelistBatchState{RunID: "run-id", ScopeRevision: "r1", ConnectionProof: "proof", InFlight: "m1", Models: []WhitelistModelResult{{Model: "m1", Status: "pending"}, {Model: "m2", Status: "pending"}}}}
}

func TestWhitelistRunnerSerialFirstPassAndNoSleepForRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	p := testRunnerClaim(ScheduledTestWhitelistManual)
	store := &whitelistRunnerStore{claim: p, index: 0}
	var calls []string
	store.finish = func(p *ScheduledTestPlan, index int, attempt WhitelistAttempt, allowNext bool) (*ScheduledTestPlan, int, bool, error) {
		require.True(t, allowNext)
		p.BatchState.Record(index, attempt)
		next, retry := p.BatchState.Next(time.Now())
		p.BatchState.InFlight = ""
		if next >= 0 {
			p.BatchState.InFlight = p.BatchState.Models[next].Model
		} else {
			require.NotNil(t, retry)
			require.True(t, retry.After(time.Now()))
		}
		return p, next, false, nil
	}
	probe := func(got context.Context, id int64, model, revision, proof string) WhitelistAttempt {
		require.Equal(t, ctx, got)
		require.Equal(t, int64(7), id)
		require.Equal(t, "r1", revision)
		require.Equal(t, "proof", proof)
		calls = append(calls, model)
		status := "success"
		if model == "m1" {
			status = "failure"
		}
		return WhitelistAttempt{Status: status, WireProof: "fixture-wire-proof", Model: model, FinishedAt: time.Now()}
	}
	require.NoError(t, advanceWhitelistRound(ctx, p, store, probe, nil))
	require.Equal(t, []string{"m1", "m2"}, calls)
	require.Equal(t, 0, store.rounds)
	require.Equal(t, "waiting_retry", p.BatchState.Models[0].Status)
}

func TestWhitelistRunnerStopsWhenClaimLostOrFailed(t *testing.T) {
	for _, finishErr := range []error{nil, errors.New("write failed")} {
		t.Run("lost_or_failed", func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			p := testRunnerClaim(ScheduledTestWhitelistPeriodic)
			store := &whitelistRunnerStore{claim: p, index: 0, finish: func(_ *ScheduledTestPlan, _ int, _ WhitelistAttempt, _ bool) (*ScheduledTestPlan, int, bool, error) {
				return nil, -1, false, finishErr
			}}
			calls, syncs := 0, 0
			err := advanceWhitelistRound(ctx, p, store, func(_ context.Context, _ int64, model, _, _ string) WhitelistAttempt {
				calls++
				return WhitelistAttempt{Model: model, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
			}, func(context.Context, int64) { syncs++ })
			require.ErrorIs(t, err, finishErr)
			require.Equal(t, 1, calls)
			require.Zero(t, syncs)
			require.Zero(t, store.rounds)
		})
	}
}

func TestWhitelistRunnerCancelledRequestOnlyPersistsUnknownAndFinalizes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	p := testRunnerClaim(ScheduledTestWhitelistManual)
	store := &whitelistRunnerStore{claim: p, index: 0}
	store.finish = func(p *ScheduledTestPlan, _ int, a WhitelistAttempt, allowNext bool) (*ScheduledTestPlan, int, bool, error) {
		require.False(t, allowNext)
		require.Equal(t, "unknown", a.Status)
		p.BatchState.Cancelled = true
		p.BatchState.InFlight = ""
		p.Enabled = false
		return p, -1, false, nil
	}
	calls := 0
	err := advanceWhitelistRound(ctx, p, store, func(_ context.Context, _ int64, model, _, _ string) WhitelistAttempt {
		calls++
		cancel() // simulate tick/request cancellation after the request began
		return WhitelistAttempt{Model: model, Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
	}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Equal(t, 1, store.rounds)
	require.WithinDuration(t, time.Now(), store.roundNext, time.Second)
}

func TestWhitelistRunnerDoesNotClaimBelowTickBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p := testRunnerClaim(ScheduledTestWhitelistPeriodic)
	store := &whitelistRunnerStore{claim: p}
	require.NoError(t, advanceWhitelistRound(ctx, p, store, nil, nil))
	require.Zero(t, store.claims)
}

func TestWhitelistFrozenPauseIntentOnlyRequestsActualChanges(t *testing.T) {
	a := &Account{Platform: PlatformGemini, Type: AccountTypeAPIKey, Credentials: map[string]any{
		"model_mapping":         map[string]any{"good": "good", "owned": "owned", "others": "others", "backup-model": "backup-model", "image-model": "image-model"},
		GeminiModelFallbacksKey: map[string]any{"backup-model": map[string]any{"enabled": true, "targets": []any{"backup-target"}, "revision": "backup-r1"}},
	}, Extra: map[string]any{ScheduledWhitelistExtraKey: map[string]any{
		"scope_revision": "scope-r1", "paused": map[string]any{"owned": map[string]any{"plan_id": 5}, "others": map[string]any{"plan_id": 8}},
	}}}
	b := &WhitelistBatchState{Models: []WhitelistModelResult{{Model: "good", Status: "pending"}, {Model: "owned", Status: "pending"}, {Model: "others", Status: "pending"}, {Model: "backup-model", Status: "pending"}, {Model: "image-model", Status: "skipped"}}}
	b.FreezePausePolicy(a, 5)
	for _, tc := range []struct {
		index        int
		status, want string
	}{
		{0, "success", ""}, {0, "waiting_retry", ""}, {0, "failure", "paused"}, {0, "unknown", ""},
		{1, "success", "restored"}, {1, "failure", ""},
		{2, "success", ""}, {2, "failure", ""},
		{3, "success", ""}, {3, "failure", "fallback_preserved"},
		{4, "skipped", ""},
	} {
		b.Models[tc.index].Status = tc.status
		require.Equal(t, tc.want, b.PauseIntent(tc.index), b.Models[tc.index].Model+" "+tc.status)
	}
	view, err := json.Marshal(b.View())
	require.NoError(t, err)
	require.NotContains(t, string(view), "pause_policy")
}

func TestWhitelistRunnerMergedTerminalDoesNotFinalizeAgainAndStillSyncsAfterPruneError(t *testing.T) {
	for _, pruneErr := range []error{nil, errors.New("prune failed after commit")} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		p := testRunnerClaim(ScheduledTestWhitelistPeriodic)
		store := &whitelistRunnerStore{claim: p, index: 0}
		store.finish = func(p *ScheduledTestPlan, _ int, _ WhitelistAttempt, _ bool) (*ScheduledTestPlan, int, bool, error) {
			p.BatchState = nil // result + next schedule committed together
			return p, -1, true, pruneErr
		}
		calls, syncs := 0, 0
		err := advanceWhitelistRound(ctx, p, store, func(_ context.Context, _ int64, model, _, _ string) WhitelistAttempt {
			calls++
			return WhitelistAttempt{Model: model, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
		}, func(_ context.Context, id int64) {
			require.Equal(t, p.AccountID, id)
			syncs++
		})
		cancel()
		require.ErrorIs(t, err, pruneErr)
		require.Equal(t, 1, calls)
		require.Equal(t, 1, syncs)
		require.Zero(t, store.rounds, "normal completion cannot incur a redundant finalize transaction")
	}
}

func TestWhitelistAttemptRequiresMatchingWireProofBeforePauseOrRestore(t *testing.T) {
	now := time.Now()
	for _, status := range []string{"success", "failure"} {
		for _, policy := range []string{"pause", "restore"} {
			b := &WhitelistBatchState{Models: []WhitelistModelResult{{Model: "m", Status: "pending"}}, PausePolicy: map[string]string{"m": policy}}
			b.Record(0, WhitelistAttempt{Model: "m", Status: status, FinishedAt: now}) // proof is absent
			require.Equal(t, "unknown", b.Models[0].Status)
			require.Empty(t, b.PauseIntent(0))
			require.Nil(t, b.Models[0].RetryAt, "no real proof means no confirmed first failure")
			for _, retryProof := range []string{"", "fixture-other-protocol"} {
				b = &WhitelistBatchState{Models: []WhitelistModelResult{{Model: "m", Status: "pending"}}, PausePolicy: map[string]string{"m": policy}}
				b.Record(0, WhitelistAttempt{Model: "m", Status: "failure", FinishedAt: now, WireProof: "fixture-wire-proof"})
				require.Equal(t, "waiting_retry", b.Models[0].Status)
				b.Record(0, WhitelistAttempt{Model: "m", Status: status, FinishedAt: now.Add(2 * time.Minute), WireProof: retryProof})
				require.Equal(t, "unknown", b.Models[0].Status)
				require.Empty(t, b.PauseIntent(0), "different or absent retry wire proof cannot stop or restore")
			}
		}
	}
}
