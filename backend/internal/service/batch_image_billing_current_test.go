//go:build unit && !red_old

package service

import (
	"context"
	"strings"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func setBillPayer(job *BatchImageJob, params CreateBatchImageJobParams) {
	job.PayerID = params.PayerID
}

func unsubmittedOnly(opts BatchImageTransitionOptions) bool { return opts.UnsubmittedOnly }

func TestBatchImageSettlementService_CommitResponseLost(t *testing.T) {
	repo := newFakeBatchImageRepository()
	job := testSettlingBatchImageJob("imgbatch_commit_unknown")
	job.PayerID = 5
	job.PricingSnapshotVersion = 2
	job.BillableUnitPrice = 0.002369287
	job.Model = strings.Repeat("x", 120)
	job.RetryCount = batchImageSettlementMaxRetries - 1
	repo.jobs[job.BatchID] = job
	billing := &fakeBatchImageBillingRepo{repo: repo, captureCommitErr: ErrBatchImageCommitUncertain}
	svc := &BatchImageSettlementService{Repo: repo, BillingRepo: billing, Pricing: &fakeBatchImagePricingResolver{}}
	result, err := svc.Settle(context.Background(), job.BatchID)
	require.NoError(t, err)
	require.Equal(t, 0.00473857, result.ActualCost)
	require.Len(t, billing.captures, 1)
	require.Len(t, billing.captures[0].Usage.Model, 100)
	require.Empty(t, billing.releases)
	require.Equal(t, BatchImageJobStatusCompleted, job.Status)
	require.Equal(t, batchImageSettlementMaxRetries-1, job.RetryCount)
}

func (r *fakeBatchImageBillingRepo) ReserveBatchImageBalance(ctx context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.reserveErr != nil {
		r.reserves = append(r.reserves, cmd)
		return nil, r.reserveErr
	}
	result, err := r.applyHold(cmd, &r.reserves)
	if err == nil && cmd.CreateJob != nil {
		result.Job, err = r.repo.CreateBatchImageJob(ctx, *cmd.CreateJob)
	}
	return result, err
}

func (r *fakeBatchImageBillingRepo) CaptureBatchImageBalance(ctx context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.captureErr != nil {
		r.captures = append(r.captures, cmd)
		return nil, r.captureErr
	}
	result, err := r.applyHold(cmd, &r.captures)
	if err == nil && cmd.SettleJob != nil {
		err = r.repo.MarkBatchImageJobSettled(ctx, *cmd.SettleJob)
		if err == nil && r.captureCommitErr != nil {
			return nil, r.captureCommitErr
		}
	}
	return result, err
}

func (r *fakeBatchImageBillingRepo) ReleaseBatchImageBalance(ctx context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.releaseErr != nil {
		r.releases = append(r.releases, cmd)
		return nil, r.releaseErr
	}
	if cmd.EndJob != nil && r.err == nil {
		end := cmd.EndJob
		if end.StaleBefore != nil {
			applied, err := r.repo.FailStaleUnsubmittedBatchImageJob(ctx, cmd.BatchID, *end.StaleBefore, *end.Options.ErrorCode, *end.Options.ErrorMessage)
			if err != nil || !applied {
				return &BatchImageBalanceHoldResult{}, err
			}
		} else if err := r.repo.TransitionBatchImageJobStatus(ctx, cmd.BatchID, end.Status, end.Options); err != nil {
			r.releases = append(r.releases, cmd)
			return nil, err
		}
	}
	return r.applyHold(cmd, &r.releases)
}

func testReleaseBatchImageHold(billing *fakeBatchImageBillingRepo, job *BatchImageJob) error {
	_, err := releaseBatchImageBalanceHold(context.Background(), billing, job, nil)
	return err
}

func captureSettlementSession(_ *BatchImageSettlementService, billing *fakeBatchImageBillingRepo) func() string {
	return func() string { return batchImageDerefString(billing.captures[0].Usage.SessionID) }
}

type partnerCaptureObserver struct {
	UsageBillingRepository
	taken *BatchImageBalanceHoldCommand
}

func (r *partnerCaptureObserver) CaptureBatchImageBalance(_ context.Context, c *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	r.taken = c
	return &BatchImageBalanceHoldResult{}, nil
}

func TestPartnerBatchCaptureOnlyCountsCompletedImages(t *testing.T) {
	job := testSettlingBatchImageJob("batch-fixture")
	job.UserID = 71
	job.PartnerSiteID = 92
	job.PartnerPurchaseRate = 0.5
	job.AccountRateMultiplier = 1.25
	job.BaseUnitPrice = 8
	job.BatchDiscountMultiplier = 0.75
	job.ItemCount, job.SuccessCount, job.FailCount = 10, 4, 6
	*job.HoldAmount = 100
	capture := func(expected *PartnerBilling) {
		t.Helper()
		repo := newFakeBatchImageRepository()
		repo.jobs[job.BatchID] = job
		observer := &partnerCaptureObserver{}
		settlement := &BatchImageSettlementService{
			Repo: repo, BillingRepo: observer, Pricing: &fakeBatchImagePricingResolver{unitPrice: 7.5},
		}
		result, err := settlement.Settle(context.Background(), job.BatchID)
		require.NoError(t, err)
		require.Equal(t, float64(30), result.ActualCost)
		require.NotNil(t, observer.taken)
		require.NotNil(t, observer.taken.SettleJob)
		require.Equal(t, float64(30), observer.taken.ActualAmount)
		if expected == nil {
			require.Nil(t, observer.taken.Partner)
			return
		}
		require.NotNil(t, observer.taken.Partner)
		require.Equal(t, expected.SiteID, observer.taken.Partner.SiteID)
		require.True(t, expected.Wholesale.Equal(observer.taken.Partner.Wholesale))
	}
	capture(&PartnerBilling{SiteID: 92, Wholesale: decimal.NewFromInt(15)})
	job.PartnerSiteID = 0
	capture(nil)
}
