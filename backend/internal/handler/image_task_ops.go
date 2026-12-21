package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AsyncImageHandler) attachTaskOps(c, taskCtx *gin.Context, task *service.ImageTask) {
	if h.openAI == nil || h.openAI.opsService == nil {
		return
	}
	reporter := ProvideAsyncTaskErrorRecorder(h.openAI.opsService)
	originalPath := c.Request.URL.Path
	evidence := &service.ImageTaskExecutionEvidence{StartedAt: time.Unix(task.CreatedAt, 0), Dispatch: "not_sent"}
	evidence.Capture = func() {
		if evidence.AccountID != 0 || isOpsRoutingCapacityLimited(taskCtx) || service.HasOpsClientBusinessLimited(taskCtx) {
			return
		}
		selected, _ := taskCtx.Get(opsAccountIDKey)
		selectedID, _ := selected.(int64)
		raw, _ := taskCtx.Get(service.OpsUpstreamErrorsKey)
		events, _ := raw.([]*service.OpsUpstreamErrorEvent)
		for i := len(events) - 1; i >= 0; i-- {
			event := events[i]
			if event == nil {
				continue
			}
			if event.AccountID <= 0 || event.AccountID != selectedID {
				return
			}
			if event.Stage == string(service.GatewayFailureStageAccountAuth) {
				evidence.AccountID = event.AccountID
				evidence.AuthFailure = true
			} else if event.UpstreamStatusCode > 0 {
				evidence.AccountID = event.AccountID
				evidence.Dispatch = "sent"
				evidence.HTTPStatus = event.UpstreamStatusCode
				evidence.RequestID = event.UpstreamRequestID
				if event.AtUnixMs > 0 {
					evidence.ObservedAt = time.UnixMilli(event.AtUnixMs)
				}
				evidence.Model = taskCtx.GetString(opsUpstreamModelKey)
			}
			return
		}
	}
	evidence.Report = func(ctx context.Context, stored *service.ImageTaskRecord, status int, payload json.RawMessage, stage string) {
		if !reporter.Enabled(ctx) {
			return
		}
		var failure struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Code    string `json:"code"`
		}
		_ = json.Unmarshal(payload, &failure)
		meta := service.NewOpsAsyncTask("image", stored.ID, stage)
		meta.Stage, meta.ResultState, meta.ReasonCode = stage, "failed", failure.Type
		if failure.Code != "" {
			meta.ReasonCode = failure.Code
		}
		if failure.Type == "result_unknown" || failure.Code == "result_unknown" || stage == "task_state" || stage == "delivery" && stored.CompletedAt == nil {
			meta.ResultState = "unknown"
		}
		meta.Dispatch = evidence.Dispatch
		meta.ObservedRequestID = evidence.RequestID
		if !evidence.ObservedAt.IsZero() {
			meta.UpstreamObservedAtMs = evidence.ObservedAt.UnixMilli()
		}
		entry := service.OpsAsyncFailure(meta, status, "", failure.Message)
		entry.ErrorType = failure.Type
		entry.RequestPath = originalPath
		entry.DurationMs = service.OpsAsyncDuration(evidence.StartedAt, time.Now())
		if stage == "delivery" || stage == "task_state" {
			entry.ErrorPhase = "internal"
			entry.ErrorType = "api_error"
		}
		if evidence.AccountID > 0 && (evidence.Dispatch != "not_sent" || evidence.AuthFailure) {
			id := evidence.AccountID
			entry.AccountID = &id
			entry.UpstreamModel = evidence.Model
			entry.UpstreamEndpoint = evidence.Endpoint
			if entry.ErrorPhase == "" {
				entry.ErrorPhase = "upstream"
				entry.ErrorType = "upstream_error"
			}
		}
		if stage == "generation" && evidence.AuthFailure {
			meta.Stage = "account_auth"
			entry.ErrorPhase = "account_auth"
			entry.ErrorType = "api_error"
		}
		if stage == "generation" && (service.IsOpsRequestScopedError(taskCtx) || failure.Type == "content_policy_violation" || failure.Code == "content_policy_violation") {
			entry.ErrorPhase = "request"
			entry.ErrorType = "invalid_request_error"
		}
		if evidence.HTTPStatus > 0 {
			code := evidence.HTTPStatus
			entry.UpstreamStatusCode = &code
		}
		// Preserve history without presenting a previous attempt's status as the final one.
		localFailure := isOpsRoutingCapacityLimited(taskCtx) || service.HasOpsClientBusinessLimited(taskCtx)
		if v, ok := taskCtx.Get(service.OpsUpstreamErrorsKey); ok && !localFailure {
			if events, ok := v.([]*service.OpsUpstreamErrorEvent); ok {
				for _, event := range events {
					if event == nil || stage != "generation" {
						continue
					}
					copy := *event
					entry.UpstreamErrors = append(entry.UpstreamErrors, &copy)
					if evidence.AccountID <= 0 || event.AccountID != evidence.AccountID {
						continue
					}
					if meta.ObservedRequestID == "" && (evidence.ObservedAt.IsZero() || event.AtUnixMs >= evidence.ObservedAt.UnixMilli()) {
						meta.ObservedRequestID = event.UpstreamRequestID
					}
				}
			}
		}

		if localFailure && evidence.Dispatch == "not_sent" {
			entry.AccountID = nil
			entry.UpstreamModel = ""
			entry.UpstreamEndpoint = ""
			entry.UpstreamStatusCode = nil
			entry.UpstreamErrors = nil
		}
		if entry.ErrorPhase == "" && evidence.Dispatch == "not_sent" && !localFailure {
			if status >= 500 {
				entry.ErrorPhase = "internal"
			} else {
				entry.ErrorPhase = classifyOpsPhase(normalizeOpsErrorType(entry.ErrorType, meta.ReasonCode), entry.ErrorMessage, meta.ReasonCode)
			}
		}
		if stage == "generation" && entry.ErrorPhase == "upstream" && entry.UpstreamErrorMessage == nil {
			reason := entry.ErrorMessage
			entry.UpstreamErrorMessage = &reason
		}
		reporter.Report(ctx, taskCtx, entry)
	}
	taskCtx.Request = taskCtx.Request.WithContext(service.WithImageTaskExecutionEvidence(taskCtx.Request.Context(), evidence))
}

func reportImageTaskStatePanic(ctx context.Context, id string) {
	service.ReportImageTaskFailure(ctx, id, http.StatusInternalServerError, imageTaskErrorPayload("result_unknown", "The final image task state could not be confirmed."), "task_state")
}
