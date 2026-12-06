//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// This intentionally uses only the old serial public repository contract so
// RED can run the business assertion against the original implementation.
func TestManualWhitelistIdleStopReturnsTerminalImmediately(t *testing.T) {
	ctx := context.Background()
	a, _ := scheduledWhitelistFixture(t)
	r := &scheduledTestPlanRepository{db: integrationDB}
	p, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, p, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	attempt := service.WhitelistAttempt{Model: p.BatchState.InFlight, Status: "failure", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
	p, index, _, err = r.FinishWhitelistStep(ctx, p, index, attempt, true)
	require.NoError(t, err)
	require.GreaterOrEqual(t, index, 0)
	attempt = service.WhitelistAttempt{Model: p.BatchState.InFlight, Status: "success", WireProof: "fixture-wire-proof", FinishedAt: time.Now()}
	p, _, _, err = r.FinishWhitelistStep(ctx, p, index, attempt, false)
	require.NoError(t, err)
	require.NotNil(t, p.BatchState)
	require.Empty(t, p.BatchState.InFlight)
	p.Enabled = false
	p, _, err = r.ControlWhitelistPlan(ctx, p, false)
	require.NoError(t, err)
	require.Nil(t, p.BatchState, "an idle stop must finish before returning, without waiting for the next minute scan")
	require.NotNil(t, p.LastRunAt)
}

func TestScheduledWhitelistRejectsStaleEmptyRoundSnapshot(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-good": "gemini-good"}}
	require.NoError(t, accounts.Update(ctx, a))
	r := &scheduledTestPlanRepository{db: integrationDB}
	before, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now()))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, before, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	finished := time.Now()
	p, _, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "failure", WireProof: "fixture-wire", FinishedAt: finished}, false)
	require.NoError(t, err)
	due := finished.Add(2*time.Minute + time.Second)
	stale, index, err := r.ClaimWhitelistStep(ctx, before, due, due.Add(5*time.Minute))
	require.NoError(t, err)
	require.Nil(t, stale, "an empty-round scan must not claim a different round that appeared later")
	require.Equal(t, -1, index)
	current, index, err := r.ClaimWhitelistStep(ctx, p, due, due.Add(5*time.Minute))
	require.NoError(t, err)
	require.NotNil(t, current, "a fresh scan must still recover the periodic retry")
	require.Equal(t, 0, index)
}

func TestManualWhitelistLastResultDetectsRealConfigurationChange(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	a.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-good": "gemini-good"}}
	require.NoError(t, accounts.Update(ctx, a))
	r := &scheduledTestPlanRepository{db: integrationDB}
	p, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()))
	require.NoError(t, err)
	p, index, err := r.ClaimWhitelistStep(ctx, p, time.Now(), time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	a, err = accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	a.Credentials["base_url"] = "https://changed.fixture.invalid"
	require.NoError(t, accounts.Update(ctx, a))
	_, _, _, err = r.FinishWhitelistStep(ctx, p, index, service.WhitelistAttempt{Model: "gemini-good", Status: "success", WireProof: "fixture-wire", FinishedAt: time.Now()}, true)
	require.NoError(t, err)
	history, err := NewScheduledTestResultRepository(integrationDB).ListByPlanID(ctx, p.ID, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.True(t, history[0].BatchDetails.Cancelled, "a changed saved connection must not finish as an ordinary successful round")
}
