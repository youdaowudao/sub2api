package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func batchImageOpsEntry(job *BatchImageJob, stage, code, message string, upstreamStatus int) *OpsInsertErrorLogInput {
	if job == nil {
		return nil
	}
	meta := NewOpsAsyncTask("batch_image", job.BatchID, stage)
	if meta == nil {
		return nil
	}
	meta.Stage, meta.ResultState, meta.ReasonCode = stage, "failed", code
	meta.UpstreamTaskID = batchImageDerefString(job.ProviderJobName)
	meta.SuccessCount, meta.FailCount, meta.TotalCount = job.SuccessCount, job.FailCount, job.ItemCount
	phase := "internal"
	status := http.StatusInternalServerError
	if stage == "generation" && meta.UpstreamTaskID != "" {
		phase = "upstream"
		status = http.StatusBadGateway
	}
	entry := OpsAsyncFailure(meta, status, phase, message)
	entry.UserID = &job.UserID
	entry.APIKeyID = job.APIKeyID
	entry.GroupID = job.GroupID
	entry.Platform = PlatformGemini
	entry.Model = job.Model
	entry.RequestedModel = job.Model
	entry.InboundEndpoint = "/v1/images/batches"
	entry.RequestPath = entry.InboundEndpoint
	if meta.UpstreamTaskID != "" {
		meta.Dispatch = "sent"
		entry.AccountID = job.AccountID
		entry.UpstreamModel = job.Model
		if job.Provider == BatchImageProviderVertex {
			entry.UpstreamModel = NormalizeVertexBatchModelPath(job.Model)
		}
	} else {
		meta.Dispatch = "unknown"
	}
	if phase == "upstream" {
		entry.ErrorType = "upstream_error"
		if batchImageRequestFailure(code) {
			entry.ErrorPhase = "request"
			entry.ErrorType = "invalid_request_error"
			entry.StatusCode = http.StatusBadRequest
		}
	}
	if upstreamStatus > 0 {
		entry.UpstreamStatusCode = &upstreamStatus
		meta.UpstreamObservedAtMs = time.Now().UnixMilli()
	}
	entry.DurationMs = OpsAsyncDuration(job.CreatedAt, time.Now())
	return entry
}

type batchImageOpsCallbackKey struct{}

type batchImageSubmitEvidence struct {
	report     func(*OpsInsertErrorLogInput)
	stage      string
	attempted  bool
	status     int
	requestID  string
	message    string
	observedAt time.Time
}

func WithBatchImageOpsCallback(ctx context.Context, report func(*OpsInsertErrorLogInput)) context.Context {
	return context.WithValue(ctx, batchImageOpsCallbackKey{}, &batchImageSubmitEvidence{report: report})
}

func batchImageSubmitOps(ctx context.Context) *batchImageSubmitEvidence {
	evidence, _ := ctx.Value(batchImageOpsCallbackKey{}).(*batchImageSubmitEvidence)
	return evidence
}

func beginBatchImageSubmitStage(ctx context.Context, stage string) {
	if e := batchImageSubmitOps(ctx); e != nil {
		*e = batchImageSubmitEvidence{report: e.report, stage: stage}
	}
}

func observeBatchImageSubmitResponse(ctx context.Context, resp *http.Response, err error) {
	if e := batchImageSubmitOps(ctx); e != nil {
		e.attempted = true
		e.observedAt = time.Now()
		if resp != nil {
			e.status = resp.StatusCode
			e.requestID = firstNonEmpty(resp.Header.Get("x-request-id"), resp.Header.Get("x-goog-request-id"))
		}
		var gemini *GeminiAPIError
		var vertex *VertexAPIError
		if errors.As(err, &gemini) {
			e.message = SafeAsyncTaskReason(gemini.Message)
		} else if errors.As(err, &vertex) {
			e.message = SafeAsyncTaskReason(vertex.Message)
		}
	}
}

func batchImageSubmitFailureRecorded(err error) bool {
	var applied *BatchImageSubmitFailureAppliedError
	return err == nil || errors.As(err, &applied)
}

func reportBatchImageSubmitFailure(ctx context.Context, job *BatchImageJob, code, message string, providerErr error, recorded bool) {
	e := batchImageSubmitOps(ctx)
	if e == nil || e.report == nil {
		return
	}
	fact := "generation"
	if code == "BILLING_RELEASE_FAILED" {
		fact = "settlement"
	}
	if code == "PROVIDER_STATE_SAVE_FAILED" {
		fact = "task_state"
	}
	if code == "QUEUE_FAILED" {
		fact = "task_state"
	}
	entry := batchImageOpsEntry(job, fact, code, message, e.status)
	if entry == nil {
		return
	}
	if e.attempted {
		entry.AccountID = job.AccountID
		entry.UpstreamModel = job.Model
		if job.Provider == BatchImageProviderVertex {
			entry.UpstreamModel = NormalizeVertexBatchModelPath(job.Model)
		}
		entry.AsyncTask.Dispatch = "unknown"
		if e.status > 0 {
			entry.AsyncTask.Dispatch = "sent"
		}
		entry.AsyncTask.ObservedRequestID = e.requestID
		entry.AsyncTask.UpstreamObservedAtMs = e.observedAt.UnixMilli()
		if providerErr != nil || code == "PROVIDER_SUBMIT_FAILED" {
			entry.AsyncTask.Stage = e.stage
			entry.ErrorPhase = "upstream"
			entry.ErrorType = "upstream_error"
			if e.message != "" {
				entry.UpstreamErrorMessage = &e.message
			}
		}
	} else if entry.AsyncTask.UpstreamTaskID == "" {
		entry.AsyncTask.Dispatch = "not_sent"
	}
	if fact == "settlement" {
		if !recorded {
			entry.AsyncTask.ResultState = "unknown"
		}
		entry.UpstreamStatusCode = nil
		entry.UpstreamErrorMessage = nil
		entry.AsyncTask.ObservedRequestID = ""
		entry.AsyncTask.UpstreamObservedAtMs = 0
	}
	if fact == "task_state" {
		entry.AsyncTask.ResultState = "unknown"
	}
	if code == "QUEUE_FAILED" || !recorded && fact != "settlement" {
		if entry.AccountID != nil && entry.ErrorPhase == "upstream" {
			event := &OpsUpstreamErrorEvent{AccountID: *entry.AccountID, Platform: entry.Platform, UpstreamStatusCode: e.status, UpstreamRequestID: safeAsyncID(e.requestID), Message: SafeAsyncTaskReason(firstNonEmpty(e.message, message)), Kind: "request_error"}
			entry.UpstreamErrors = []*OpsUpstreamErrorEvent{event}
		}
		NormalizeAsyncTaskLog(entry)
		entry.AsyncTask = nil
	}
	e.report(entry)
}

func batchImageRequestFailure(code string) bool {
	switch strings.ToUpper(code) {
	case "SAFETY_BLOCKED", "INVALID_ARGUMENT":
		return true
	default:
		return false
	}
}

func batchImageFailureSummary(items []CreateBatchImageItemParams) string {
	counts := map[string]int{}
	reasons := map[string]string{}
	var order []string
	for _, item := range items {
		if item.Status != BatchImageItemStatusFailed {
			continue
		}
		code := batchImageDerefString(item.ErrorCode)
		if _, ok := counts[code]; !ok {
			order = append(order, code)
			reasons[code] = SafeAsyncTaskReason(batchImageDerefString(item.ErrorMessage))
		}
		counts[code]++
	}
	var summary strings.Builder
	for _, code := range order {
		if summary.Len() > 1500 {
			break
		}
		fmt.Fprintf(&summary, "%s (%d): %s\n", code, counts[code], reasons[code])
	}
	return truncateString(summary.String(), 1500)
}
