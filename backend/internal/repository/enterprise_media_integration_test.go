//go:build integration && !red_old

package repository

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type mediaBillingFixture struct {
	task    service.VideoRelayTask
	owner   service.EnterpriseIdentity
	users   *userRepository
	service *service.UserService
	cache   *billingCache
	ledger  service.UsageBillingBatchRepository
	batches service.BatchImageRepository
	videos  service.VideoRelayRepository
}

func newMediaBillingFixture(t *testing.T, limit float64) *mediaBillingFixture {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	task := newVideoRelayTask(t, 0, 30)
	owner := mustCreateUser(t, client, &service.User{Balance: 100})
	task.PayerID = owner.ID
	exec := func(query string, args ...any) {
		_, err := integrationDB.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	// newVideoRelayTask writes to the shared database. Remove its group and
	// ungrouped account before later listing and scheduling tests run.
	t.Cleanup(func() {
		exec(`DELETE FROM batch_image_jobs WHERE user_id=$1`, task.UserID)
		exec(`DELETE FROM video_relay_tasks WHERE user_id=$1`, task.UserID)
		exec(`DELETE FROM usage_logs WHERE user_id=$1`, task.UserID)
		exec(`DELETE FROM usage_billing_dedup WHERE api_key_id IN (SELECT id FROM api_keys WHERE user_id=$1)`, task.UserID)
		exec(`DELETE FROM enterprise_members WHERE user_id=$1`, task.UserID)
		exec(`UPDATE users SET enterprise_id=NULL,enterprise_role=NULL WHERE enterprise_id=$1`, owner.ID)
		exec(`DELETE FROM enterprises WHERE owner_id=$1`, owner.ID)
		exec(`DELETE FROM users WHERE id IN ($1,$2)`, task.UserID, owner.ID)
		exec(`DELETE FROM groups WHERE id=$1`, task.GroupID)
		exec(`DELETE FROM accounts WHERE id=$1`, task.AccountID)
	})
	exec(`INSERT INTO enterprises(owner_id,name) VALUES($1,'media')`, owner.ID)
	exec(`UPDATE users SET enterprise_id=$1,enterprise_role='owner' WHERE id=$1`, owner.ID)
	exec(`UPDATE users SET enterprise_id=$1,enterprise_role='member' WHERE id=$2`, owner.ID, task.UserID)
	exec(`INSERT INTO enterprise_members(user_id,daily_limit,total_limit) VALUES($1,$2,200)`, task.UserID, limit)
	users := newUserRepositoryWithSQL(client, integrationDB)
	cache := NewBillingCache(testRedis(t)).(*billingCache)
	return &mediaBillingFixture{
		task: task, owner: service.EnterpriseIdentity{CompanyID: owner.ID, UserID: owner.ID, Role: service.EnterpriseOwner},
		users: users, service: service.NewUserService(users, nil, nil, cache), cache: cache,
		ledger: NewUsageBillingRepository(client, integrationDB), batches: NewBatchImageRepository(integrationDB),
		videos: NewVideoRelayRepository(integrationDB),
	}
}

func (f *mediaBillingFixture) check(t *testing.T, balance, frozen, daily, total, held float64) {
	t.Helper()
	ctx := context.Background()
	var available, locked, personal float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance,frozen_balance FROM users WHERE id=$1`, f.owner.UserID).Scan(&available, &locked))
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1`, f.task.UserID).Scan(&personal))
	require.InDelta(t, balance, available, 1e-9)
	require.InDelta(t, frozen, locked, 1e-9)
	require.Zero(t, personal)
	spending, err := f.users.EnterpriseSpending(ctx, f.task.UserID)
	require.NoError(t, err)
	require.InDelta(t, daily, spending.DailyUsed, 1e-9)
	require.InDelta(t, total, spending.TotalUsed, 1e-9)
	require.InDelta(t, held, spending.Held, 1e-9)
	var tasks float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT
		(SELECT COALESCE(sum(hold_amount),0) FROM video_relay_tasks WHERE user_id=$1 AND billing_state='held') +
		(SELECT COALESCE(sum(hold_amount),0) FROM batch_image_jobs WHERE user_id=$1 AND status IN ('created','uploading','submitted','running','indexing','settling'))`, f.task.UserID).Scan(&tasks))
	require.InDelta(t, held, tasks, 1e-9)
}

func (f *mediaBillingFixture) batch(t *testing.T, hold float64) *service.BatchImageBalanceHoldCommand {
	t.Helper()
	id, err := service.NewBatchImageID()
	require.NoError(t, err)
	job := &service.CreateBatchImageJobParams{
		BatchID: id, UserID: f.task.UserID, PayerID: f.owner.UserID, APIKeyID: &f.task.APIKeyID, AccountID: &f.task.AccountID,
		Provider: service.BatchImageProviderGeminiAPI, Model: "test-image", ItemCount: 3, HoldAmount: &hold,
		EstimatedCost: hold, BillableUnitPrice: hold / 3, PricingSnapshotVersion: 2,
	}
	return &service.BatchImageBalanceHoldCommand{BatchID: id, UserID: job.UserID, PayerID: job.PayerID, APIKeyID: f.task.APIKeyID,
		RequestID: service.BatchImageHoldRequestID(id), HoldAmount: hold, CreateJob: job}
}

func (f *mediaBillingFixture) cancel(t *testing.T, cmd *service.BatchImageBalanceHoldCommand) {
	t.Helper()
	release := *cmd
	release.RequestID = service.BatchImageReleaseRequestID(cmd.BatchID)
	release.RequestFingerprint = ""
	release.CreateJob = nil
	release.EndJob = &service.BatchImageTerminalTransition{Status: service.BatchImageJobStatusCancelled,
		Options: service.BatchImageTransitionOptions{UnsubmittedOnly: true}}
	_, err := f.ledger.ReleaseBatchImageBalance(context.Background(), &release)
	require.NoError(t, err)
}

func TestEnterpriseMediaBilling(t *testing.T) {
	ctx := context.Background()
	t.Run("concurrent_holds", func(t *testing.T) {
		f := newMediaBillingFixture(t, 10)
		a, b := f.batch(t, 6), f.batch(t, 6)
		key := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: f.task.UserID, GroupID: &f.task.GroupID})
		b.APIKeyID, b.CreateJob.APIKeyID = key.ID, &key.ID
		results := make(chan error, 2)
		for _, cmd := range []*service.BatchImageBalanceHoldCommand{a, b} {
			go func() {
				_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
				results <- err
			}()
		}
		first, second := <-results, <-results
		if first != nil {
			first, second = second, first
		}
		require.NoError(t, first)
		require.ErrorIs(t, second, service.ErrEnterpriseQuotaExceeded)
		f.check(t, 94, 6, 0, 0, 6)
		var count int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM batch_image_jobs WHERE user_id=$1", f.task.UserID).Scan(&count))
		require.Equal(t, 1, count)
	})
	t.Run("cancel_and_reenable", func(t *testing.T) {
		f := newMediaBillingFixture(t, 10)
		cmd := f.batch(t, 8)
		_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
		require.NoError(t, err)
		_, err = f.service.SaveEnterpriseMember(ctx, f.owner, f.task.UserID, service.EnterpriseSettings{})
		require.NoError(t, err)
		limit := 20.0
		_, err = f.service.SaveEnterpriseMember(ctx, f.owner, f.task.UserID, service.EnterpriseSettings{Daily: &limit, Total: &limit})
		require.NoError(t, err)
		_, err = f.ledger.Apply(ctx, &service.UsageBillingCommand{RequestID: cmd.BatchID + "-ordinary", UserID: f.task.UserID, PayerID: f.owner.UserID, APIKeyID: f.task.APIKeyID, BalanceCost: 3})
		require.NoError(t, err)
		f.check(t, 89, 8, 3, 3, 8)
		f.cancel(t, cmd)
		f.check(t, 97, 0, 3, 3, 0)
	})
	t.Run("settlement_and_replay", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		a, b := f.batch(t, 30), f.batch(t, 30)
		for _, cmd := range []*service.BatchImageBalanceHoldCommand{a, b} {
			_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
			require.NoError(t, err)
		}
		f.check(t, 40, 60, 0, 0, 60)
		_, err := integrationDB.ExecContext(ctx, `UPDATE batch_image_jobs SET status='settling',success_count=2,fail_count=1 WHERE batch_id=$1`, a.BatchID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET daily_start=CURRENT_DATE-1,daily_used=7,total_start=date_trunc('month',CURRENT_DATE)-interval '1 month',total_used=7 WHERE user_id=$1`, f.task.UserID)
		require.NoError(t, err)
		settle := &service.BatchImageSettlementService{Repo: f.batches, BillingRepo: f.ledger, Pricing: &service.BatchImageModelPricingResolver{}}
		result, err := settle.Settle(ctx, a.BatchID)
		require.NoError(t, err)
		require.Equal(t, 20.0, result.ActualCost)
		again, err := settle.Settle(ctx, a.BatchID)
		require.NoError(t, err)
		require.True(t, again.AlreadySettled)
		release := &service.BatchImageBalanceHoldCommand{RequestID: service.BatchImageReleaseRequestID(a.BatchID), BatchID: a.BatchID,
			APIKeyID: a.APIKeyID, PayerID: a.PayerID, UserID: a.UserID, HoldAmount: a.HoldAmount,
			EndJob: &service.BatchImageTerminalTransition{Status: service.BatchImageJobStatusFailed}}
		_, err = f.ledger.ReleaseBatchImageBalance(ctx, release)
		require.ErrorIs(t, err, service.ErrBatchImageInvalidTransition)
		f.check(t, 50, 30, 20, 20, 30)
		var count int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE request_id=$1 AND user_id=$2 AND actual_cost=20", result.RequestID, f.task.UserID).Scan(&count))
		require.Equal(t, 1, count)
		f.cancel(t, b)
		f.check(t, 80, 0, 20, 20, 0)
	})
	t.Run("fixed_video_after_deletion", func(t *testing.T) {
		f := newMediaBillingFixture(t, 30)
		require.NoError(t, f.videos.Reserve(ctx, &f.task))
		require.True(t, f.task.QuotaExceeded)
		f.check(t, 70, 30, 0, 0, 30)
		sent, err := f.videos.AcquireSend(ctx, &f.task)
		require.NoError(t, err)
		accepted, err := f.videos.RecordSubmission(ctx, sent, "fixture", "provider-video")
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET deleted_at=NOW() WHERE id=$1", f.task.APIKeyID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE users SET deleted_at=NOW() WHERE id=$1", f.task.UserID)
		require.NoError(t, err)
		change := service.VideoRelaySettlement{Completed: true, AccountType: service.AccountTypeAPIKey,
			Billing: service.UsageBillingCommand{APIKeyQuotaCost: 30, APIKeyRateLimitCost: 30}}
		done, result, err := f.videos.Settle(ctx, accepted, change)
		require.NoError(t, err)
		require.True(t, result.Applied)
		require.Equal(t, service.VideoRelayCharged, done.BillingState)
		f.check(t, 70, 0, 30, 30, 0)
	})
	t.Run("partial_video_and_ordinary_usage", func(t *testing.T) {
		f := newMediaBillingFixture(t, 40)
		require.NoError(t, f.videos.Reserve(ctx, &f.task))
		sent, err := f.videos.AcquireSend(ctx, &f.task)
		require.NoError(t, err)
		accepted, err := f.videos.RecordSubmission(ctx, sent, "fixture", "provider-partial")
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE enterprise_members SET daily_start=CURRENT_DATE-1,daily_used=5 WHERE user_id=$1", f.task.UserID)
		require.NoError(t, err)
		change := service.VideoRelaySettlement{Completed: true, Amounts: &service.VideoRelaySettlementAmounts{TotalCost: 3, ActualCost: 18},
			BuildBilling: func(_ *service.VideoRelayTask, _ *service.VideoRelayBillingSources, amounts service.VideoRelaySettlementAmounts) service.UsageBillingCommand {
				return service.UsageBillingCommand{APIKeyQuotaCost: amounts.ActualCost}
			}}
		ordinary := &service.UsageBillingCommand{RequestID: f.task.TaskID + "-text", UserID: f.task.UserID, PayerID: f.owner.UserID, APIKeyID: f.task.APIKeyID, BalanceCost: 3}
		charged := make(chan error, 1)
		go func() {
			_, err := f.ledger.Apply(ctx, ordinary)
			charged <- err
		}()
		_, result, err := f.videos.Settle(ctx, accepted, change)
		require.NoError(t, <-charged)
		require.NoError(t, err)
		require.True(t, result.Applied)
		f.check(t, 79, 0, 21, 21, 0)
	})
	t.Run("batch_group_checked_before_dispatch", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		_, err := integrationDB.ExecContext(ctx, "UPDATE api_keys SET group_id=NULL WHERE id=$1", f.task.APIKeyID)
		require.NoError(t, err)
		cmd := f.batch(t, 8)
		_, err = f.ledger.ReserveBatchImageBalance(ctx, cmd)
		require.NoError(t, err)
		opts := service.BatchImageTransitionOptions{CheckMemberAccess: true}
		require.NoError(t, f.batches.TransitionBatchImageJobStatus(ctx, cmd.BatchID, service.BatchImageJobStatusUploading, opts))
		f.cancel(t, cmd)
		cmd = f.batch(t, 8)
		_, err = f.ledger.ReserveBatchImageBalance(ctx, cmd)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE enterprise_members SET group_ids='{}' WHERE user_id=$1", f.task.UserID)
		require.NoError(t, err)
		err = f.batches.TransitionBatchImageJobStatus(ctx, cmd.BatchID, service.BatchImageJobStatusUploading, opts)
		require.ErrorIs(t, err, service.ErrBatchImagePermissionChanged)
		f.cancel(t, cmd)
		f.check(t, 100, 0, 0, 0, 0)
	})
	t.Run("company_suspended_before_send", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		cmd := f.batch(t, 8)
		_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
		require.NoError(t, err)
		queuedFixture(t, f.videos, f.task, 1)
		queue := f.videos.(service.VideoRelayQueueRepository)
		claim, err := queue.ClaimQueue(ctx)
		require.NoError(t, err)
		suspended := true
		require.NoError(t, f.users.SaveEnterpriseControls(ctx, f.owner.UserID, service.EnterpriseControlChange{CompanyDisabled: &suspended}))
		err = f.batches.TransitionBatchImageJobStatus(ctx, cmd.BatchID, service.BatchImageJobStatusUploading, service.BatchImageTransitionOptions{CheckMemberAccess: true})
		require.ErrorIs(t, err, service.ErrBatchImagePermissionChanged)
		f.cancel(t, cmd)
		_, err = queue.AcquireQueueSend(ctx, claim, func(*service.VideoRelayQueueSources) error { return nil })
		require.ErrorIs(t, err, service.ErrVideoRelayQueuePermission)
		_, result, err := f.videos.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
		require.NoError(t, err)
		require.True(t, result.Applied)
		f.check(t, 100, 0, 0, 0, 0)
	})
	t.Run("invalidated_permissions", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		task := queuedFixture(t, f.videos, f.task, 1)
		queue := f.videos.(service.VideoRelayQueueRepository)
		claim, err := queue.ClaimQueue(ctx)
		require.NoError(t, err)
		require.Equal(t, task.TaskID, claim.TaskID)
		_, err = integrationDB.ExecContext(ctx, `UPDATE enterprise_members SET group_ids='{}' WHERE user_id=$1`, f.task.UserID)
		require.NoError(t, err)
		_, err = queue.AcquireQueueSend(ctx, claim, func(s *service.VideoRelayQueueSources) error {
			require.Equal(t, 50, s.User.Concurrency)
			require.False(t, s.User.CanUseKeyGroup(s.Group))
			return service.ErrVideoRelayQueuePermission
		})
		require.ErrorIs(t, err, service.ErrVideoRelayQueuePermission)
		_, result, err := f.videos.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
		require.NoError(t, err)
		require.True(t, result.Applied)
		f.check(t, 100, 0, 0, 0, 0)
	})
	t.Run("cache", func(t *testing.T) {
		f := newMediaBillingFixture(t, 30)
		key := enterpriseQuotaKey(f.task.UserID)
		for _, tc := range []struct {
			initial, result string
			refund          bool
		}{
			{"ok", "", false}, {"over", "", true}, {"ok", "ok", true}, {"save:token", "dirty:save:token", true},
		} {
			require.NoError(t, f.cache.SetUserBalance(ctx, f.owner.UserID, 100))
			require.NoError(t, f.cache.rdb.Set(ctx, key, tc.initial, time.Minute).Err())
			require.NoError(t, f.cache.InvalidateEnterpriseMedia(ctx, f.owner.UserID, f.task.UserID, tc.refund))
			amount, status, err := f.cache.EnterpriseAdmission(ctx, f.owner.UserID, f.task.UserID)
			require.NoError(t, err)
			require.Nil(t, amount)
			require.Equal(t, tc.result, status)
		}
	})
	t.Run("rejected_hold_leaves_no_job", func(t *testing.T) {
		f := newMediaBillingFixture(t, 200)
		cmd := f.batch(t, 101)
		_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
		require.ErrorIs(t, err, service.ErrEnterpriseBalanceInsufficient)
		_, err = f.batches.GetBatchImageJobByBatchID(ctx, cmd.BatchID)
		require.True(t, errors.Is(err, service.ErrBatchImageJobNotFound))
		f.check(t, 100, 0, 0, 0, 0)
	})
	t.Run("legacy_refund_before_terminal_state", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		// Before the migration a personal task could be refunded before the
		// task state was recorded. A later retry must leave the next hold alone.
		_, err := integrationDB.ExecContext(ctx, "UPDATE users SET balance=100,enterprise_id=NULL,enterprise_role=NULL WHERE id=$1", f.task.UserID)
		require.NoError(t, err)
		a, b := f.batch(t, 20), f.batch(t, 30)
		for _, cmd := range []*service.BatchImageBalanceHoldCommand{a, b} {
			cmd.PayerID, cmd.CreateJob.PayerID = 0, 0
			cmd.CreateJob.PricingSnapshotVersion = 1
			_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
			require.NoError(t, err)
		}
		release := &service.BatchImageBalanceHoldCommand{BatchID: a.BatchID, UserID: a.UserID, APIKeyID: a.APIKeyID,
			RequestID: service.BatchImageReleaseRequestID(a.BatchID), HoldAmount: a.HoldAmount}
		_, err = f.ledger.ReleaseBatchImageBalance(ctx, release)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE batch_image_jobs SET status='settling',retry_count=5,last_error_code='SETTLEMENT_BILLING_FAILED' WHERE batch_id=$1", a.BatchID)
		require.NoError(t, err)
		settle := &service.BatchImageSettlementService{Repo: f.batches, BillingRepo: f.ledger, Pricing: &service.BatchImageModelPricingResolver{}}
		_, err = settle.Settle(ctx, a.BatchID)
		require.ErrorIs(t, err, service.ErrBatchImageSettlementBillingFailed)
		job, err := f.batches.GetBatchImageJobByBatchID(ctx, a.BatchID)
		require.NoError(t, err)
		require.Equal(t, service.BatchImageJobStatusFailed, job.Status)
		var balance, frozen float64
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance, frozen_balance FROM users WHERE id=$1", a.UserID).Scan(&balance, &frozen))
		require.Equal(t, 70.0, balance)
		require.Equal(t, 30.0, frozen)
		_, err = integrationDB.ExecContext(ctx, "UPDATE users SET deleted_at=NOW() WHERE id=$1", a.UserID)
		require.NoError(t, err)
		f.cancel(t, b)
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance, frozen_balance FROM users WHERE id=$1", a.UserID).Scan(&balance, &frozen))
		require.Equal(t, 100.0, balance)
		require.Zero(t, frozen)
	})
	t.Run("only_failed_handoff_is_recovered", func(t *testing.T) {
		f := newMediaBillingFixture(t, 100)
		a, b := f.batch(t, 10), f.batch(t, 10)
		for _, cmd := range []*service.BatchImageBalanceHoldCommand{a, b} {
			_, err := f.ledger.ReserveBatchImageBalance(ctx, cmd)
			require.NoError(t, err)
			require.NoError(t, f.batches.UpdateBatchImageJobProviderSubmit(ctx, service.UpdateBatchImageJobProviderSubmitParams{
				BatchID: cmd.BatchID, ProviderJobName: "provider-" + cmd.BatchID,
			}))
		}
		require.NoError(t, f.batches.RecordBatchImageJobSubmitFailure(ctx, a.BatchID, "QUEUE_FAILED", "unavailable", false))
		jobs, err := f.batches.ListStaleUnsubmittedBatchImageJobs(ctx, time.Now().Add(-time.Hour), 100)
		require.NoError(t, err)
		require.Len(t, jobs, 1)
		require.Equal(t, a.BatchID, jobs[0].BatchID)
		require.NoError(t, f.batches.TransitionBatchImageJobStatus(ctx, a.BatchID, service.BatchImageJobStatusRunning, service.BatchImageTransitionOptions{}))
		require.NoError(t, f.batches.ClearBatchImageQueueFailure(ctx, a.BatchID))
		require.NoError(t, f.batches.RecordBatchImageJobSubmitFailure(ctx, a.BatchID, "QUEUE_FAILED", "late", false))
		job, err := f.batches.GetBatchImageJobByBatchID(ctx, a.BatchID)
		require.NoError(t, err)
		require.Nil(t, job.LastErrorCode)
		f.check(t, 80, 20, 0, 0, 20)
	})
}
