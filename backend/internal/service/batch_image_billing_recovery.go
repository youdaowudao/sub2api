package service

import (
	"context"
	"errors"
	"time"
)

const (
	defaultBatchImageBillingRecoveryStaleAfter = 10 * time.Minute
	defaultBatchImageBillingRecoveryLimit      = 100
)

type BatchImageBillingRecoveryService struct {
	Ops          *AsyncTaskErrorRecorder
	Repo         BatchImageRepository
	Queue        BatchImageQueue
	Billing      UsageBillingRepository
	BillingCache *BillingCacheService
	AuthCache    APIKeyAuthCacheInvalidator
	StaleAfter   time.Duration
	Limit        int
}

func (s *BatchImageBillingRecoveryService) ReleaseStaleUnsubmittedOnce(ctx context.Context) (int, error) {
	if s == nil || s.Repo == nil || s.Billing == nil {
		return 0, nil
	}
	staleAfter := s.StaleAfter
	if staleAfter <= 0 {
		staleAfter = defaultBatchImageBillingRecoveryStaleAfter
	}
	limit := s.Limit
	if limit <= 0 {
		limit = defaultBatchImageBillingRecoveryLimit
	}
	cutoff := time.Now().Add(-staleAfter)
	jobs, err := s.Repo.ListStaleUnsubmittedBatchImageJobs(ctx, cutoff, limit)
	if err != nil {
		return 0, err
	}
	released := 0
	var lastErr error
	queueFailed := false
	for _, job := range jobs {
		if job == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return released, err
		}
		if job.Status == BatchImageJobStatusSubmitted {
			if s.Queue == nil || queueFailed {
				continue
			}
			err := s.Queue.Enqueue(ctx, job.BatchID)
			if err != nil && !errors.Is(err, ErrBatchImageAlreadyQueued) {
				lastErr = err
				queueFailed = true
				continue
			}
			if err := s.Repo.ClearBatchImageQueueFailure(ctx, job.BatchID); err != nil {
				lastErr = err
			}
			continue
		}
		msg := "batch image submission did not reach provider before recovery cutoff"
		code := "SUBMIT_STALE_BEFORE_PROVIDER"
		end := &BatchImageTerminalTransition{Status: BatchImageJobStatusFailed, StaleBefore: &cutoff, Options: BatchImageTransitionOptions{
			ErrorCode: &code, ErrorMessage: &msg,
		}}
		applied, err := releaseBatchImageBalanceHold(ctx, s.Billing, job, end)
		if errors.Is(err, ErrBatchImageCommitUncertain) {
			syncBatchFunds(ctx, s.BillingCache, s.AuthCache, job, false, true)
		}
		if err != nil {
			lastErr = err
			continue
		}
		if !applied {
			continue
		}
		syncBatchFunds(ctx, s.BillingCache, s.AuthCache, job, false, true)
		job.Status = BatchImageJobStatusFailed
		entry := batchImageOpsEntry(job, "generation", code, msg, 0)
		entry.AsyncTask.ResultState = "unknown"
		s.Ops.Report(ctx, nil, entry)
		released++
	}
	return released, lastErr
}
