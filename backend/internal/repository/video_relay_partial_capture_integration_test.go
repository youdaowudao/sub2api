//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayPartialCaptureIsAtomic(t *testing.T) {
	ctx := context.Background()
	for _, a := range []float64{2.5, 0, 5} {
		t.Run(fmt.Sprint(a), func(t *testing.T) {
			task := newVideoRelayTask(t, 10, 5)
			task.TotalCost = 4
			task.RateMultiplier = 1.25
			repo := NewVideoRelayRepository(integrationDB)
			other := NewVideoRelayRepository(videoRelayIndependentDB(t))
			require.NoError(t, repo.Reserve(ctx, &task))
			sent, err := repo.AcquireSend(ctx, &task)
			require.NoError(t, err)
			accepted, err := repo.RecordSubmission(ctx, sent, "fixture-partial-request", "provider-partial-video")
			require.NoError(t, err)
			change := service.VideoRelaySettlement{Completed: true, Amounts: &service.VideoRelaySettlementAmounts{TotalCost: a / 1.25, ActualCost: a}}
			_, _, err = repo.Settle(ctx, accepted, change)
			require.Error(t, err)
			assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
			change.BuildBilling = func(locked *service.VideoRelayTask, sources *service.VideoRelayBillingSources, amounts service.VideoRelaySettlementAmounts) service.UsageBillingCommand {
				return service.UsageBillingCommand{APIKeyQuotaCost: amounts.ActualCost, APIKeyRateLimitCost: amounts.ActualCost, AccountQuotaCost: amounts.TotalCost * 2}
			}
			excessive := change
			excessive.Amounts = &service.VideoRelaySettlementAmounts{TotalCost: 4, ActualCost: 5.00000001}
			_, _, err = repo.Settle(ctx, accepted, excessive)
			require.Error(t, err)
			assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
			_, err = integrationDB.ExecContext(ctx, "ALTER TABLE usage_logs ADD CONSTRAINT video_partial_test_rollback CHECK (request_id <> "+pq.QuoteLiteral(task.UsageRequestID())+")")
			require.NoError(t, err)
			_, _, insertErr := repo.Settle(ctx, accepted, change)
			_, err = integrationDB.ExecContext(ctx, "ALTER TABLE usage_logs DROP CONSTRAINT video_partial_test_rollback")
			require.NoError(t, err)
			require.Error(t, insertErr)
			assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
			done := make(chan error, 2)
			for _, r := range []service.VideoRelayRepository{repo, other} {
				go func() { _, _, e := r.Settle(ctx, accepted, change); done <- e }()
			}
			require.NoError(t, <-done)
			require.NoError(t, <-done)
			updated, err := other.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, fmt.Sprintf("%.8f", a), *updated.ChargedAmountText)
			require.Equal(t, fmt.Sprintf("%.8f", 5-a), *service.VideoRelayCustomerBilling(updated).RefundedAmount)
			assertVideoRelayFunds(t, integrationDB, task, 10-a, 0, 1)
			var total, actual, quota, window, account float64
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT total_cost,actual_cost FROM usage_logs WHERE request_id=$1", task.UsageRequestID()).Scan(&total, &actual))
			require.Equal(t, a/1.25, total)
			require.Equal(t, a, actual)
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT quota_used,usage_5h FROM api_keys WHERE id=$1", task.APIKeyID).Scan(&quota, &window))
			require.InDelta(t, a, quota, 1e-8)
			require.InDelta(t, a, window, 1e-8)
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COALESCE((extra->>'quota_used')::numeric,0) FROM accounts WHERE id=$1", task.AccountID).Scan(&account))
			require.InDelta(t, total*2, account, 1e-8)
		})
	}
}

func TestVideoRelayFixedCaptureCopiesExactLegacyHold(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 1000000001, 999999999)
	// Keep the historical fixture within usage_logs rate_multiplier precision.
	task.TotalCost, task.RateMultiplier = task.HoldAmount, 1
	repo := NewVideoRelayRepository(integrationDB)
	require.NoError(t, repo.Reserve(ctx, &task))
	// Historical precision is not exactly representable in float64. Keep the
	// existing numeric balance behavior but copy the authoritative hold column.
	_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET hold_amount=999999999.00000001 WHERE task_id=$1", task.TaskID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE users SET frozen_balance=999999999.00000001 WHERE id=$1", task.UserID)
	require.NoError(t, err)
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	accepted, err := repo.RecordSubmission(ctx, sent, "fixture-exact", "provider-exact")
	require.NoError(t, err)
	updated, _, err := repo.Settle(ctx, accepted, service.VideoRelaySettlement{Completed: true, AccountType: service.AccountTypeAPIKey})
	require.NoError(t, err)
	b := service.VideoRelayCustomerBilling(updated)
	require.Equal(t, "999999999.00000001", *b.ChargedAmount)
	require.Equal(t, "0.00000000", *b.RefundedAmount)
}
