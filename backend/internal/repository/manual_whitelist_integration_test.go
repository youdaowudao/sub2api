//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func newConcurrentManualFixture(t *testing.T) (*scheduledTestPlanRepository, *service.ScheduledTestPlan) {
	t.Helper()
	a, _ := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	p, acquired, err := r.CreateAndClaimManualWhitelistRun(context.Background(), scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, acquired)
	require.Len(t, p.BatchState.InFlightModels, 2)
	require.Empty(t, p.BatchState.InFlight)
	require.NotEmpty(t, p.BatchState.LeaseToken)
	require.NotNil(t, p.BatchState.LeaseUntil)
	return r, p
}

func manualFixtureSuccess(p *service.ScheduledTestPlan, index int) service.WhitelistAttempt {
	return service.WhitelistAttempt{Model: p.BatchState.Models[index].Model, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
}

func TestConcurrentManualWhitelistCreateOwnsOneAtomicClaim(t *testing.T) {
	a, _ := scheduledWhitelistFixture(t)
	type result struct {
		plan     *service.ScheduledTestPlan
		acquired bool
		err      error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := &scheduledTestPlanRepository{db: integrationDB}
			p, acquired, err := r.CreateAndClaimManualWhitelistRun(context.Background(), scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
			results <- result{p, acquired, err}
		}()
	}
	wg.Wait()
	left, right := <-results, <-results
	require.NoError(t, left.err)
	require.NoError(t, right.err)
	require.NotEqual(t, left.acquired, right.acquired, "only the creating transaction owns execution")
	require.Equal(t, left.plan.BatchState.RunID, right.plan.BatchState.RunID)
	require.Len(t, left.plan.BatchState.InFlightModels, 2)
	r := &scheduledTestPlanRepository{db: integrationDB}
	legacy, _, err := r.ClaimWhitelistStep(context.Background(), left.plan, time.Now().Add(10*time.Minute), time.Now().Add(15*time.Minute))
	require.NoError(t, err)
	require.Nil(t, legacy, "a stale old-format scanner may not execute the new format")
}

func TestConcurrentManualWhitelistCompletionStopAndConnectionChanges(t *testing.T) {
	for _, mode := range []string{"complete", "stop", "proof_changed"} {
		t.Run(mode, func(t *testing.T) {
			r, p := newConcurrentManualFixture(t)
			ctx := context.Background()
			if mode == "stop" {
				input := *p
				input.Enabled = false
				stopped, _, err := r.ControlWhitelistPlan(ctx, &input, false)
				require.NoError(t, err)
				require.Len(t, stopped.BatchState.InFlightModels, 2, "control preserves actual occupancy")
				require.Equal(t, service.WhitelistStopUserRequested, stopped.BatchState.StopReason)
			}
			first := 0
			p, next, err := r.FinishManualWhitelistProbe(ctx, p, first, manualFixtureSuccess(p, first), true)
			require.NoError(t, err)
			require.Equal(t, -1, next)
			require.NotNil(t, p)
			require.Len(t, p.BatchState.InFlightModels, 1)
			require.Len(t, p.BatchState.Models[first].Attempts, 1)
			if mode == "proof_changed" {
				_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET extra=jsonb_set(extra,'{openai_responses_supported}','true'::jsonb,true) WHERE id=$1`, p.AccountID)
				require.NoError(t, err)
			}
			last := 1
			p, next, err = r.FinishManualWhitelistProbe(ctx, p, last, manualFixtureSuccess(p, last), true)
			require.NoError(t, err)
			require.Equal(t, -1, next)
			require.NotNil(t, p.CompletedResult)
			require.Nil(t, p.BatchState)
			batch := p.CompletedResult.BatchDetails
			require.Empty(t, service.ActiveWhitelistModels(batch))
			require.Empty(t, batch.LeaseToken)
			for _, index := range []int{first, last} {
				require.Len(t, batch.Models[index].Attempts, 1)
			}
			switch mode {
			case "complete":
				require.False(t, batch.Cancelled)
			case "stop":
				require.Equal(t, service.WhitelistStopUserRequested, batch.StopReason)
			case "proof_changed":
				require.Equal(t, service.WhitelistStopConnectionChanged, batch.StopReason)
			}
		})
	}
}

func TestConcurrentManualWhitelistLeaseRecoveryMarksEveryStartedItemUnknown(t *testing.T) {
	r, p := newConcurrentManualFixture(t)
	lost := time.Now().Add(-time.Second)
	p.BatchState.LeaseUntil = &lost
	raw, err := json.Marshal(p.BatchState)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(context.Background(), `UPDATE scheduled_test_plans SET batch_state=$2::jsonb,next_run_at=$3 WHERE id=$1`, p.ID, string(raw), lost)
	require.NoError(t, err)
	closed, err := r.ClaimManualWhitelistWork(context.Background(), p, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, closed.CompletedResult)
	batch := closed.CompletedResult.BatchDetails
	for _, row := range batch.Models {
		if row.Status == "skipped" {
			continue
		}
		require.Equal(t, "unknown", row.Status)
		require.Len(t, row.Attempts, 1)
	}
	require.Empty(t, batch.LeaseToken)
	newRound, acquired, err := r.CreateAndClaimManualWhitelistRun(context.Background(), scheduledWhitelistDue(p.AccountID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 2}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, acquired)
	newToken := newRound.BatchState.LeaseToken
	// Simulate a late worker whose local deadline still looks valid. Only the
	// persisted token/run comparison may protect the new owner.
	future := time.Now().Add(5 * time.Minute)
	p.BatchState.LeaseUntil = &future
	late, _, err := r.FinishManualWhitelistProbe(context.Background(), p, 0, manualFixtureSuccess(p, 0), true)
	require.NoError(t, err)
	require.Nil(t, late)
	current, err := r.GetManualWhitelistPlan(context.Background(), p.AccountID)
	require.NoError(t, err)
	require.Equal(t, newToken, current.BatchState.LeaseToken)
	require.Equal(t, newRound.BatchState.RunID, current.BatchState.RunID)
	require.Empty(t, current.BatchState.Models[0].Attempts)
}

func TestConcurrentManualWhitelistStopWaitingFinishesWithoutAnotherTick(t *testing.T) {
	r, p := newConcurrentManualFixture(t)
	ctx := context.Background()
	attempt := manualFixtureSuccess(p, 0)
	attempt.Status = "failure"
	p, _, err := r.FinishManualWhitelistProbe(ctx, p, 0, attempt, true)
	require.NoError(t, err)
	p, _, err = r.FinishManualWhitelistProbe(ctx, p, 1, manualFixtureSuccess(p, 1), true)
	require.NoError(t, err)
	require.NotNil(t, p.BatchState)
	require.Empty(t, p.BatchState.InFlightModels)
	require.Empty(t, p.BatchState.LeaseToken)
	input := *p
	input.Enabled = false
	stopped, _, err := r.ControlWhitelistPlan(ctx, &input, false)
	require.NoError(t, err)
	require.Nil(t, stopped.BatchState)
	require.NotNil(t, stopped.CompletedResult)
	require.NotNil(t, stopped.CurrentWhitelistModels)
	require.Equal(t, service.WhitelistStopUserRequested, stopped.CompletedResult.BatchDetails.StopReason)
}
