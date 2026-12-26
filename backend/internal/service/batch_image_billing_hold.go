package service

import (
	"context"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"go.uber.org/zap"
)

const (
	batchImageHoldRequestPrefix    = "batch_image_hold:"
	batchImageCaptureRequestPrefix = "batch_image_capture:"
	batchImageReleaseRequestPrefix = "batch_image_release:"
)

func syncBatchFunds(ctx context.Context, cache *BillingCacheService, auth APIKeyAuthCacheInvalidator, job *BatchImageJob, exceeded, refund bool) {
	if job == nil || job.HoldAmount == nil || *job.HoldAmount <= 0 {
		return
	}
	payer := job.PayerID
	if payer == 0 {
		payer = job.UserID
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cacheWriteTimeout)
	defer cancel()
	cache.invalidateMediaFunds(writeCtx, payer, job.UserID, exceeded, refund)
	if auth != nil && (payer == job.UserID || refund) {
		auth.InvalidateAuthCacheByUserID(writeCtx, payer)
	}
}

func BatchImageHoldRequestID(batchID string) string {
	return batchImageHoldRequestPrefix + strings.TrimSpace(batchID)
}

func BatchImageCaptureRequestID(batchID string) string {
	return batchImageCaptureRequestPrefix + strings.TrimSpace(batchID)
}

func BatchImageReleaseRequestID(batchID string) string {
	return batchImageReleaseRequestPrefix + strings.TrimSpace(batchID)
}

func buildBatchImageHoldCommand(job *BatchImageJob, requestID string, actualAmount float64, payloadHash string) (*BatchImageBalanceHoldCommand, error) {
	if job == nil {
		return nil, ErrBatchImageBillingHoldFailed
	}
	if job.APIKeyID == nil || *job.APIKeyID <= 0 {
		return nil, ErrBatchImageSettlementMissingAPIKeyID
	}
	holdAmount := job.EstimatedCost
	if job.HoldAmount != nil {
		holdAmount = *job.HoldAmount
	}
	if holdAmount < 0 {
		holdAmount = 0
	}
	if actualAmount < 0 {
		actualAmount = 0
	}
	return &BatchImageBalanceHoldCommand{
		RequestID:          requestID,
		APIKeyID:           *job.APIKeyID,
		UserID:             job.UserID,
		PayerID:            job.PayerID,
		BatchID:            job.BatchID,
		HoldAmount:         holdAmount,
		ActualAmount:       actualAmount,
		RequestPayloadHash: strings.TrimSpace(payloadHash),
	}, nil
}

func reserveBatchImageBalanceHold(ctx context.Context, repo UsageBillingRepository, params CreateBatchImageJobParams) (*BatchImageBalanceHoldResult, error) {
	if repo == nil {
		return nil, ErrBatchImageBillingHoldFailed
	}
	job := &BatchImageJob{BatchID: params.BatchID, UserID: params.UserID, PayerID: params.PayerID, APIKeyID: params.APIKeyID, HoldAmount: params.HoldAmount}
	cmd, err := buildBatchImageHoldCommand(job, BatchImageHoldRequestID(job.BatchID), 0, batchImageDerefString(params.RequestHash))
	if err != nil {
		return nil, err
	}
	cmd.CreateJob = &params
	result, err := repo.ReserveBatchImageBalance(ctx, cmd)
	if err != nil {
		if errors.Is(err, ErrBatchImageInsufficientBalance) || errors.Is(err, ErrEnterpriseBalanceInsufficient) ||
			errors.Is(err, ErrEnterpriseQuotaExceeded) || errors.Is(err, ErrBatchImageJobExists) {
			return nil, err
		}
		return nil, ErrBatchImageBillingHoldFailed.WithCause(err)
	}
	if result == nil || result.Job == nil {
		return nil, ErrBatchImageBillingHoldFailed
	}
	return result, nil
}

func releaseBatchImageBalanceHold(ctx context.Context, repo UsageBillingRepository, job *BatchImageJob, end *BatchImageTerminalTransition) (bool, error) {
	if end == nil && job != nil && job.EstimatedCost == 0 && (job.HoldAmount == nil || *job.HoldAmount == 0) {
		return false, nil
	}
	if repo == nil || job == nil {
		return false, ErrBatchImageBillingHoldFailed
	}
	cmd, err := buildBatchImageHoldCommand(job, BatchImageReleaseRequestID(job.BatchID), 0, batchImageDerefString(job.RequestHash))
	if err != nil {
		return false, err
	}
	if end == nil && (cmd.HoldAmount <= 0 || cmd.PayerID > 0) {
		// Only old tasks may have a terminal status with an outstanding hold.
		return false, nil
	}
	cmd.EndJob = end
	result, err := repo.ReleaseBatchImageBalance(ctx, cmd)
	if err != nil {
		// Historical release retries sometimes carried different payload hashes.
		if end == nil && errors.Is(err, ErrUsageBillingRequestConflict) {
			logger.L().Warn("batch_image.release_fingerprint_conflict_treated_as_released", zap.String("batch_id", job.BatchID))
			return false, nil
		}
		return false, err
	}
	return result != nil && result.Applied, nil
}
