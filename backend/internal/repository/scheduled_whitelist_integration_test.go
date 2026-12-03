//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func scheduledWhitelistFixture(t *testing.T) (*service.Account, service.AccountRepository) {
	t.Helper()
	client := testEntClient(t)
	a := mustCreateAccount(t, client, &service.Account{
		Name: "scheduled-whitelist-fixture", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping":       map[string]any{"gemini-bad": "gemini-bad", "gemini-good": "gemini-good", "gemini-image": "gemini-image", "alias": "gemini-bad"},
			"model_mapping_order": []any{"gemini-bad", "gemini-good", "gemini-image", "alias"},
		},
	})
	t.Cleanup(func() {
		ctx := context.Background()
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", a.ID)
		require.NoError(t, err)
	})
	return a, NewAccountRepository(client, integrationDB, nil)
}

func scheduledWhitelistDue(accountID int64, kind string, due time.Time) *service.ScheduledTestPlan {
	return &service.ScheduledTestPlan{AccountID: accountID, Kind: kind, MaxResults: 5, Enabled: true, CronExpression: "*/30 * * * *", NextRunAt: &due}
}

func TestScheduledWhitelistRepositoryClaimsCancelAndRestart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, accounts := scheduledWhitelistFixture(t)
	r1, r2 := &scheduledTestPlanRepository{db: integrationDB}, &scheduledTestPlanRepository{db: integrationDB}
	now := time.Now().Add(-time.Second)

	// Two independent workers race through real database transactions. The
	// account-row lock must serialize even before either kind of plan exists.
	type started struct {
		plan *service.ScheduledTestPlan
		err  error
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	startedCh := make(chan started, 2)
	for _, r := range []*scheduledTestPlanRepository{r1, r2} {
		wg.Add(1)
		go func(r *scheduledTestPlanRepository) {
			defer wg.Done()
			<-start
			p, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, now))
			startedCh <- started{p, err}
		}(r)
	}
	close(start)
	wg.Wait()
	first, second := <-startedCh, <-startedCh
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.NotNil(t, first.plan.BatchState)
	require.NotNil(t, second.plan.BatchState)
	require.Equal(t, first.plan.ID, second.plan.ID)
	require.Equal(t, first.plan.BatchState.RunID, second.plan.BatchState.RunID)
	manual := first.plan
	periodic, err := r1.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, now))
	require.NoError(t, err)
	p, _, err := r2.ClaimWhitelistStep(ctx, periodic, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.Nil(t, p, "queued manual round occupies the account before its first upstream")

	type claimed struct {
		plan  *service.ScheduledTestPlan
		index int
		err   error
	}
	claims := make(chan claimed, 2)
	start = make(chan struct{})
	for _, r := range []*scheduledTestPlanRepository{r1, r2} {
		wg.Add(1)
		go func(r *scheduledTestPlanRepository) {
			defer wg.Done()
			<-start
			p, index, err := r.ClaimWhitelistStep(ctx, manual, time.Now(), time.Now().Add(5*time.Minute))
			claims <- claimed{p, index, err}
		}(r)
	}
	close(start)
	wg.Wait()
	left, right := <-claims, <-claims
	require.NoError(t, left.err)
	require.NoError(t, right.err)
	if left.plan == nil {
		left, right = right, left
	}
	require.NotNil(t, left.plan)
	require.Nil(t, right.plan)
	require.Equal(t, 0, left.index)
	require.NotEmpty(t, left.plan.BatchState.LeaseToken)
	_, _, err = r2.ControlWhitelistPlan(ctx, &service.ScheduledTestPlan{AccountID: a.ID, Kind: service.ScheduledTestWhitelistManual, BatchState: &service.WhitelistBatchState{RunID: "old-run"}}, false)
	require.Error(t, err, "an old browser run cannot cancel the current round")
	cancelled, changed, err := r2.ControlWhitelistPlan(ctx, &service.ScheduledTestPlan{AccountID: a.ID, Kind: service.ScheduledTestWhitelistManual, BatchState: &service.WhitelistBatchState{RunID: manual.BatchState.RunID}}, false)
	require.NoError(t, err)
	require.False(t, changed)
	require.False(t, cancelled.Enabled)
	require.True(t, cancelled.BatchState.Cancelled)
	require.NotEmpty(t, cancelled.BatchState.InFlight, "keep occupancy until the original request terminates")
	p, _, err = r2.ClaimWhitelistStep(ctx, periodic, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.Nil(t, p)
	p, index, changed, err := r1.FinishWhitelistStep(ctx, left.plan, left.index, service.WhitelistAttempt{Status: "success", WireProof: "fixture-wire-proof", Model: left.plan.BatchState.InFlight, FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Equal(t, -1, index)
	require.False(t, changed)
	require.Empty(t, p.BatchState.InFlight)
	require.True(t, p.BatchState.Cancelled)
	require.NoError(t, r1.FinishWhitelistRound(ctx, p, time.Now()))
	results := NewScheduledTestResultRepository(integrationDB)
	svc := service.NewScheduledTestService(r1, results, accounts)
	view, err := svc.GetManualWhitelistRun(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, view.Result)
	require.Equal(t, "cancelled", view.ApplyReason)
	require.False(t, view.Applicable)

	// Restart after an abandoned claim: only the unconfirmed in-flight item is
	// made unknown; another pending model can be claimed once the lease expires.
	old, index, err := r1.ClaimWhitelistStep(ctx, periodic, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, old)
	require.Equal(t, 0, index)
	restart := old.BatchState.LeaseUntil.Add(time.Second)
	newer, index, err := r2.ClaimWhitelistStep(ctx, periodic, restart, restart.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, newer)
	require.Equal(t, 1, index)
	require.Equal(t, "unknown", newer.BatchState.Models[0].Status)
	require.NotEqual(t, old.BatchState.LeaseToken, newer.BatchState.LeaseToken)
	late, _, changed, err := r1.FinishWhitelistStep(ctx, old, 0, service.WhitelistAttempt{Model: "gemini-bad", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: restart}, true)
	require.NoError(t, err)
	require.Nil(t, late)
	require.False(t, changed, "a stale worker cannot apply its old terminal result")
	newer, index, changed, err = r2.FinishWhitelistStep(ctx, newer, index, service.WhitelistAttempt{Model: "gemini-good", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: restart}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	require.NoError(t, r2.FinishWhitelistRound(ctx, newer, restart.Add(30*time.Minute)))
	got, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Empty(t, got.ScheduledWhitelistState().Paused)
}

func TestScheduledWhitelistPeriodicPauseAndRestoreUsesExistingAccountState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a, accounts := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	p, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	cron := p.CronExpression
	p, index, err := r.ClaimWhitelistStep(ctx, p, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Equal(t, "gemini-bad", p.BatchState.Models[index].Model)
	firstFailure := time.Now()
	p, index, changed, err := r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: firstFailure, Error: "provider did not support model"}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, "gemini-good", p.BatchState.Models[index].Model)
	loaded, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Empty(t, loaded.ScheduledWhitelistState().Paused, "one failure must not stop a model")
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	early, _, err := r.ClaimWhitelistStep(ctx, p, firstFailure.Add(time.Minute), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.Nil(t, early, "retry cannot run before first failure + 2 minutes")
	retryAt := firstFailure.Add(2*time.Minute + time.Second)
	p, index, err = r.ClaimWhitelistStep(ctx, p, retryAt, retryAt.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Equal(t, "gemini-bad", p.BatchState.Models[index].Model)
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: retryAt, Error: "confirmed unavailable"}, true)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, -1, index)
	loaded, err = accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, loaded.IsScheduledWhitelistPaused("gemini-bad"))
	require.False(t, loaded.IsScheduledWhitelistPaused("gemini-good"))
	require.False(t, loaded.IsScheduledWhitelistPaused("alias"))
	require.Equal(t, "gemini-bad", loaded.GetMappedModel("gemini-bad"), "configuration whitelist remains intact")
	require.Equal(t, p.ID, loaded.ScheduledWhitelistState().Paused["gemini-bad"].PlanID)
	require.False(t, loaded.IsSchedulableForModelWithContext(ctx, "gemini-bad"))
	require.True(t, loaded.IsSchedulableForModelWithContext(ctx, "gemini-good"))
	require.Nil(t, p.BatchState, "final action must close the round itself")
	history, err := NewScheduledTestResultRepository(integrationDB).ListByPlanID(ctx, p.ID, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "paused", history[0].BatchDetails.Models[0].Action)
	require.Nil(t, history[0].BatchDetails.PausePolicy, "internal action hints are not needed in history")
	require.NotNil(t, p.NextRunAt)
	nextRound := *p.NextRunAt
	// An unrelated/model-specific real cooldown must not be removed by the new
	// strict success. The paused model remains in the next test's saved universe.
	require.NoError(t, accounts.SetModelRateLimit(ctx, a.ID, "gemini-bad", time.Now().Add(time.Hour), "fixture real cooldown"))
	p, index, err = r.ClaimWhitelistStep(ctx, p, nextRound.Add(time.Second), nextRound.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, p)
	require.Equal(t, "gemini-bad", p.BatchState.Models[index].Model)
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: nextRound.Add(time.Second)}, true)
	require.NoError(t, err)
	require.True(t, changed)
	loaded, err = accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, loaded.IsScheduledWhitelistPaused("gemini-bad"))
	require.Greater(t, loaded.GetModelRateLimitRemainingTime("gemini-bad"), time.Minute)
	// Finish/close the round without cancelling an actual request already in
	// flight; then ensure the periodic CRUD preserves its interval on deletion.
	stop, changed, err := r.ControlWhitelistPlan(ctx, &service.ScheduledTestPlan{ID: p.ID, AccountID: a.ID, Kind: service.ScheduledTestWhitelistPeriodic, CronExpression: cron, MaxResults: p.MaxResults}, false)
	require.NoError(t, err)
	require.False(t, changed)
	require.False(t, stop.Enabled)
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	require.NoError(t, r.FinishWhitelistRound(ctx, p, time.Now()))
	servicePlan, err := r.DeleteSingleOrFindBatch(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, a.ID, servicePlan.AccountID)
	_, _, err = r.ControlWhitelistPlan(ctx, servicePlan, true)
	require.NoError(t, err)
	_, err = r.GetByID(ctx, p.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestScheduledWhitelistPlanVisibilityAndLegacyDelete(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	results := NewScheduledTestResultRepository(integrationDB)
	svc := service.NewScheduledTestService(r, results, accounts)
	now := time.Now().Add(time.Hour)
	single, err := r.Create(ctx, &service.ScheduledTestPlan{AccountID: a.ID, ModelID: "gemini-good", CronExpression: "17 11 * * 2", Enabled: true, MaxResults: 5, NextRunAt: &now, AutoRecover: true})
	require.NoError(t, err)
	periodic, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, now))
	require.NoError(t, err)
	manual, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, now))
	require.NoError(t, err)
	for _, id := range []int64{single.ID, periodic.ID, manual.ID} {
		_, err := results.Create(ctx, &service.ScheduledTestResult{PlanID: id, Status: "success", StartedAt: time.Now(), FinishedAt: time.Now()})
		require.NoError(t, err)
	}
	legacy := service.WithSingleScheduledPlans(ctx)
	plans, err := svc.ListPlansByAccount(legacy, a.ID)
	require.NoError(t, err)
	require.Len(t, plans, 1)
	require.Equal(t, single.ID, plans[0].ID)
	plans, err = svc.ListPlansByAccount(ctx, a.ID)
	require.NoError(t, err)
	require.Len(t, plans, 2, "manual plan must not appear even for full administration")
	for _, id := range []int64{periodic.ID, manual.ID} {
		_, err = svc.GetPlan(legacy, id)
		require.Error(t, err)
		require.Error(t, svc.DeletePlan(legacy, id))
		history, err := svc.ListResults(legacy, id, 1)
		require.NoError(t, err)
		require.Empty(t, history)
	}
	require.Error(t, svc.DeletePlan(ctx, manual.ID))
	history, err := svc.ListResults(ctx, manual.ID, 1)
	require.NoError(t, err)
	require.Empty(t, history)
	history, err = svc.ListResults(legacy, single.ID, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.NoError(t, svc.DeletePlan(legacy, single.ID))
	_, err = r.GetByID(ctx, single.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
	require.NoError(t, svc.DeletePlan(legacy, single.ID), "legacy absent-plan delete stays idempotent")
	ids, err := r.EnabledScheduleAccountIDs(ctx, []int64{a.ID}, true)
	require.NoError(t, err)
	require.False(t, ids[a.ID], "legacy key sees no enabled single plan")
	ids, err = r.EnabledScheduleAccountIDs(ctx, []int64{a.ID}, false)
	require.NoError(t, err)
	require.True(t, ids[a.ID], "periodic whitelist plan contributes the actual list badge")
	require.NoError(t, svc.DeletePlan(ctx, periodic.ID))
	ids, err = r.EnabledScheduleAccountIDs(ctx, []int64{a.ID}, false)
	require.NoError(t, err)
	require.False(t, ids[a.ID], "manual-only state must not contribute the scheduled badge")
}

func TestScheduledWhitelistConcurrentControlCannotReviveDeletedPlanOrOldInterval(t *testing.T) {
	ctx := context.Background()
	a, _ := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	p, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, p, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, p)
	p, index, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: p.BatchState.Models[index].Model, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.Equal(t, 1, index)
	// Edit while the last request is active, before its terminal transaction.
	// The terminal transaction must use the current locked interval.
	updated := *p
	updated.CronExpression = "0 0 * * *"
	next, err := service.ComputeScheduledTestNextRun(updated.CronExpression, time.Now())
	require.NoError(t, err)
	updated.NextRunAt = &next
	_, _, err = r.ControlWhitelistPlan(ctx, &updated, false)
	require.NoError(t, err)
	p, index, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: p.BatchState.Models[index].Model, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.Equal(t, -1, index)
	require.Nil(t, p.BatchState)
	latest, err := r.GetByID(ctx, p.ID)
	require.NoError(t, err)
	require.Equal(t, "0 0 * * *", latest.CronExpression)
	expected, err := service.ComputeScheduledTestNextRun(latest.CronExpression, *latest.LastRunAt)
	require.NoError(t, err)
	require.True(t, expected.Equal(*latest.NextRunAt), "the old round may not overwrite the new interval")

	// A later deletion made while a request is active must not be silently
	// undone by a concurrent disabled-state edit before request completion.
	fakeDue := latest.NextRunAt.Add(time.Second)
	claimed, index, err := r.ClaimWhitelistStep(ctx, latest, fakeDue, fakeDue.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, claimed)
	deleteInput, err := r.DeleteSingleOrFindBatch(ctx, latest.ID)
	require.NoError(t, err)
	deleting, _, err := r.ControlWhitelistPlan(ctx, deleteInput, true)
	require.NoError(t, err)
	require.True(t, deleting.BatchState.Remove)
	lateEdit := *latest
	lateEdit.Enabled = false
	_, _, err = r.ControlWhitelistPlan(ctx, &lateEdit, false)
	require.Error(t, err)
	finished, index, _, err := r.FinishWhitelistStep(ctx, claimed, index, service.WhitelistAttempt{Model: claimed.BatchState.InFlight, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: fakeDue}, false)
	require.NoError(t, err)
	require.Equal(t, -1, index)
	require.True(t, finished.BatchState.Remove)
	require.NoError(t, r.FinishWhitelistRound(ctx, finished, time.Now()))
	_, err = r.GetByID(ctx, latest.ID)
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestScheduledWhitelistOrdinaryNonterminalSuccessDoesNotLockAccount(t *testing.T) {
	ctx := context.Background()
	a, _ := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	plan, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, plan, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, 0, index)
	oldToken := p.BatchState.LeaseToken
	blocker, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	var id int64
	require.NoError(t, blocker.QueryRowContext(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", a.ID).Scan(&id))
	// There is still another model to test and no owned pause to restore.
	// With the account row intentionally locked by another transaction, the
	// normal step can still progress using only its conditionally updated plan.
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	p, index, changed, err := r.FinishWhitelistStep(short, p, index, service.WhitelistAttempt{Model: p.BatchState.InFlight, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, 1, index)
	require.Equal(t, "gemini-good", p.BatchState.InFlight)
	require.NotEqual(t, oldToken, p.BatchState.LeaseToken)
	require.NoError(t, blocker.Commit())
}

func TestScheduledWhitelistFastFinishAndControlKeepLatestBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, _ := scheduledWhitelistFixture(t)
	r1, r2 := &scheduledTestPlanRepository{db: integrationDB}, &scheduledTestPlanRepository{db: integrationDB}
	plan, err := r1.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	claimed, index, err := r1.ClaimWhitelistStep(ctx, plan, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	cancelInput := &service.ScheduledTestPlan{AccountID: a.ID, Kind: service.ScheduledTestWhitelistManual, BatchState: &service.WhitelistBatchState{RunID: claimed.BatchState.RunID}}
	blocker, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	var id int64
	require.NoError(t, blocker.QueryRowContext(ctx, "SELECT id FROM scheduled_test_plans WHERE id=$1 FOR UPDATE", plan.ID).Scan(&id))
	// Queue the worker's fast UPDATE first. Control must then read that
	// committed update under its account->plan lock ordering, rather than
	// reading the old batch while the worker's UPDATE is still waiting.
	type outcome struct {
		plan *service.ScheduledTestPlan
		err  error
	}
	finished, stopped := make(chan outcome, 1), make(chan outcome, 1)
	go func() {
		p, _, _, err := r1.FinishWhitelistStep(ctx, claimed, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}, true)
		finished <- outcome{p, err}
	}()
	waiting := func(want int) bool {
		var n int
		err := integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND wait_event_type='Lock' AND query LIKE '%scheduled_test_plans%'`).Scan(&n)
		return err == nil && n >= want
	}
	require.Eventually(t, func() bool { return waiting(1) }, 5*time.Second, 10*time.Millisecond)
	go func() {
		p, _, err := r2.ControlWhitelistPlan(ctx, cancelInput, false)
		stopped <- outcome{p, err}
	}()
	require.Eventually(t, func() bool { return waiting(2) }, 5*time.Second, 10*time.Millisecond)
	require.NoError(t, blocker.Commit())
	f, c := <-finished, <-stopped
	require.NoError(t, f.err)
	require.NoError(t, c.err)
	require.NotNil(t, f.plan)
	require.NotNil(t, c.plan)
	require.True(t, c.plan.BatchState.Cancelled)
	require.Equal(t, "success", c.plan.BatchState.Models[0].Status)
	require.Len(t, c.plan.BatchState.Models[0].Attempts, 1)
	require.Equal(t, "gemini-good", c.plan.BatchState.InFlight)
	require.Equal(t, f.plan.BatchState.LeaseToken, c.plan.BatchState.LeaseToken)
}

func TestScheduledWhitelistKnownFallbackAndOwnedPauseDoNotRepeatActions(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	a.Credentials[service.GeminiModelFallbacksKey] = map[string]any{"gemini-bad": map[string]any{"enabled": true, "targets": []any{"gemini-backup"}, "revision": "fixture-r1"}}
	_, err := testEntClient(t).Account.UpdateOneID(a.ID).SetCredentials(a.Credentials).Save(ctx)
	require.NoError(t, err)
	r := &scheduledTestPlanRepository{db: integrationDB}
	plan, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	current, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	state := current.ScheduledWhitelistState()
	state.Paused["gemini-good"] = service.WhitelistTestPause{PlanID: plan.ID, RunID: "prior-run", At: time.Now(), Reason: "prior confirmed failure"}
	raw, err := json.Marshal(state)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(extra,'{scheduled_whitelist_test}',$2::jsonb,true) WHERE id=$1`, a.ID, string(raw))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, plan, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	first := time.Now()
	p, index, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: first}, true)
	require.NoError(t, err)
	require.Equal(t, "gemini-good", p.BatchState.InFlight)
	second := first.Add(10 * time.Second)
	p, index, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: second}, true)
	require.NoError(t, err)
	require.Equal(t, -1, index)
	retry := first.Add(2*time.Minute + time.Second)
	p, index, err = r.ClaimWhitelistStep(ctx, p, retry, retry.Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "gemini-bad", p.BatchState.InFlight)
	blocker, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	var id int64
	require.NoError(t, blocker.QueryRowContext(ctx, "SELECT id FROM accounts WHERE id=$1 FOR UPDATE", a.ID).Scan(&id))
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	p, index, changed, err := r.FinishWhitelistStep(short, p, index, service.WhitelistAttempt{Model: "gemini-bad", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: retry}, true)
	require.NoError(t, err, "known fallback does not need the locked account on a nonterminal result")
	require.False(t, changed)
	require.Equal(t, -1, index)
	require.Equal(t, "fallback_preserved", p.BatchState.Models[0].Action)
	require.NoError(t, blocker.Commit())
	secondRetry := second.Add(2*time.Minute + time.Second)
	p, index, err = r.ClaimWhitelistStep(ctx, p, secondRetry, secondRetry.Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "gemini-good", p.BatchState.InFlight)
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: secondRetry}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	require.Nil(t, p.BatchState)
	current, err = accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, current.IsScheduledWhitelistPaused("gemini-bad"))
	require.Equal(t, "prior-run", current.ScheduledWhitelistState().Paused["gemini-good"].RunID, "no redundant pause/outbox write")
}

func TestScheduledWhitelistExpiredLastClaimFinalizesUnknownWithoutReclaiming(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-good": "gemini-good"}}
	_, err := testEntClient(t).Account.UpdateOneID(a.ID).SetCredentials(a.Credentials).Save(ctx)
	require.NoError(t, err)
	r := &scheduledTestPlanRepository{db: integrationDB}
	plan, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, plan, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, 0, index)
	lost := p.BatchState.LeaseUntil.Add(time.Second)
	closed, index, err := r.ClaimWhitelistStep(ctx, plan, lost, lost.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, closed)
	require.Equal(t, -1, index, "expired last request must never be reissued")
	require.Nil(t, closed.BatchState)
	history, err := NewScheduledTestResultRepository(integrationDB).ListByPlanID(ctx, plan.ID, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "unknown", history[0].BatchDetails.Models[0].Status)
	require.Len(t, history[0].BatchDetails.Models[0].Attempts, 1)
	current, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Empty(t, current.ScheduledWhitelistState().Paused)
}

func TestScheduledWhitelistRetryWithDifferentWireProofNeverPauses(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-good": "gemini-good"}}
	_, err := testEntClient(t).Account.UpdateOneID(a.ID).SetCredentials(a.Credentials).Save(ctx)
	require.NoError(t, err)
	r := &scheduledTestPlanRepository{db: integrationDB}
	plan, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now().Add(-time.Second)))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, plan, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	first := time.Now()
	p, index, changed, err := r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Status: "failure", Model: "gemini-good", FinishedAt: first, WireProof: "fixture-protocol-first"}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	retry := first.Add(2*time.Minute + time.Second)
	p, index, err = r.ClaimWhitelistStep(ctx, p, retry, retry.Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "fixture-protocol-first", p.BatchState.Models[index].Attempts[0].WireProof)
	p, index, changed, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Status: "failure", Model: "gemini-good", FinishedAt: retry, WireProof: "fixture-different-protocol"}, true)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, -1, index)
	require.Nil(t, p.BatchState)
	current, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Empty(t, current.ScheduledWhitelistState().Paused)
	history, err := NewScheduledTestResultRepository(integrationDB).ListByPlanID(ctx, plan.ID, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "unknown", history[0].BatchDetails.Models[0].Status)
	require.Empty(t, history[0].BatchDetails.Models[0].Action)
	require.Empty(t, history[0].Batch.Models[0].Attempts[0].WireProof)
}
