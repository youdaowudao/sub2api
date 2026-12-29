//go:build unit && red_old

package service

import "context"

// The baseline has no separate payer, conditional transition or atomic job updates.
func setBillPayer(*BatchImageJob, CreateBatchImageJobParams) {}
func unsubmittedOnly(BatchImageTransitionOptions) bool       { return false }

func (r *fakeBatchImageBillingRepo) ReserveBatchImageBalance(_ context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.reserveErr != nil {
		r.reserves = append(r.reserves, cmd)
		return nil, r.reserveErr
	}
	return r.applyHold(cmd, &r.reserves)
}

func (r *fakeBatchImageBillingRepo) CaptureBatchImageBalance(_ context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.captureErr != nil {
		r.captures = append(r.captures, cmd)
		return nil, r.captureErr
	}
	return r.applyHold(cmd, &r.captures)
}

func (r *fakeBatchImageBillingRepo) ReleaseBatchImageBalance(_ context.Context, cmd *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	if r.releaseErr != nil {
		r.releases = append(r.releases, cmd)
		return nil, r.releaseErr
	}
	return r.applyHold(cmd, &r.releases)
}

func testReleaseBatchImageHold(billing *fakeBatchImageBillingRepo, job *BatchImageJob) error {
	return releaseBatchImageBalanceHold(context.Background(), billing, job, "request-hash")
}

func captureSettlementSession(svc *BatchImageSettlementService, _ *fakeBatchImageBillingRepo) func() string {
	logs := &openAIRecordUsageLogRepoStub{}
	svc.UsageLogRepo = logs
	return func() string { return batchImageDerefString(logs.lastLog.SessionID) }
}
