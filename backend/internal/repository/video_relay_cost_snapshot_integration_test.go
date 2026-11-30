//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayRepoCostSnapshotSettlement(t *testing.T) {
	ctx := context.Background()
	db2 := videoRelayIndependentDB(t)
	repo, other := NewVideoRelayRepository(integrationDB), NewVideoRelayRepository(db2)
	zero, positive := 0.0, 0.123456789
	quantized := 0.12345679
	unitPrice := 0.02
	rules, err := service.NormalizeVideoRelayPriceRules([]service.VideoRelayPriceRule{{
		Resolution: "sd", MinSeconds: 5, MaxSeconds: 30, Unit: service.VideoRelayPricePerSecond, Price: &unitPrice,
	}}, true)
	require.NoError(t, err)
	estimated, err := service.EstimateVideoRelayCost(rules, "480p", 30, false)
	require.NoError(t, err)
	estimatedExpected := 0.60
	require.Equal(t, &estimatedExpected, estimated)
	for _, tc := range []struct {
		name         string
		cost, stored *float64
	}{
		{"unknown", nil, nil},
		{"zero", &zero, &zero},
		{"positive", &positive, &quantized},
		{"from cost rule", estimated, &estimatedExpected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := newVideoRelayTask(t, 10, 5)
			task.UpstreamCost = tc.cost
			require.NoError(t, repo.Reserve(ctx, &task))
			require.Equal(t, tc.stored, task.UpstreamCost, "reserve returns the stored amount")
			current, err := other.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, tc.stored, current.UpstreamCost)
			_, err = other.Get(ctx, task.TaskID, task.UserID+1, task.APIKeyID)
			require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
			_, err = other.Get(ctx, task.TaskID, task.UserID, task.APIKeyID+1)
			require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
			assertVideoRelayFunds(t, db2, task, 5, 5, 0)

			sent, err := repo.AcquireSend(ctx, current)
			require.NoError(t, err)
			require.Equal(t, tc.stored, sent.UpstreamCost)
			accepted, err := repo.RecordSubmission(ctx, sent, "fixture-request", "provider-video")
			require.NoError(t, err)
			require.Equal(t, tc.stored, accepted.UpstreamCost)

			// A stale caller must not overwrite the snapshot read from the locked task.
			staleCost := 9.0
			stale := *accepted
			stale.UpstreamCost = &staleCost
			change := service.VideoRelaySettlement{Completed: true, AccountType: service.AccountTypeAPIKey}
			done := make(chan error, 2)
			for _, r := range []service.VideoRelayRepository{repo, other} {
				go func() {
					_, _, settleErr := r.Settle(ctx, &stale, change)
					done <- settleErr
				}()
			}
			require.NoError(t, <-done)
			require.NoError(t, <-done)
			finished, err := other.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayCharged, finished.BillingState)
			require.Equal(t, tc.stored, finished.UpstreamCost)
			assertVideoRelayFunds(t, db2, task, 5, 0, 1)

			var accountCost, accountRate *float64
			var actual, total, reportedCost float64
			require.NoError(t, db2.QueryRowContext(ctx, `
				SELECT account_stats_cost, account_rate_multiplier, actual_cost, total_cost,
					COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)
				FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`,
				task.UsageRequestID(), task.APIKeyID).Scan(&accountCost, &accountRate, &actual, &total, &reportedCost))
			require.Equal(t, tc.stored, accountCost)
			require.Nil(t, accountRate)
			require.Equal(t, task.HoldAmount, actual)
			require.Equal(t, task.TotalCost, total)
			expectedStatsCost := task.TotalCost
			if tc.stored != nil {
				expectedStatsCost = *tc.stored
			}
			require.Equal(t, expectedStatsCost, reportedCost)
		})
	}
}

func TestVideoRelayRepoCostSnapshotRefund(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	task := newVideoRelayTask(t, 10, 5)
	cost := 6.0
	task.UpstreamCost = &cost
	require.NoError(t, repo.Reserve(ctx, &task))
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	accepted, err := repo.RecordSubmission(ctx, sent, "fixture-request", "provider-video")
	require.NoError(t, err)
	refunded, _, err := repo.Settle(ctx, accepted, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed})
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, refunded.BillingState)
	require.Equal(t, &cost, refunded.UpstreamCost)
	late, _, err := repo.Settle(ctx, accepted, service.VideoRelaySettlement{Completed: true})
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, late.BillingState)
	require.Equal(t, &cost, late.UpstreamCost)
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
}
