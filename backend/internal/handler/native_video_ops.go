package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) reportNativeVideoFailure(ctx context.Context, c *gin.Context, apiKey *service.APIKey, account *service.Account, endpoint service.GrokMediaEndpoint, failure *service.NativeVideoFailure, requestedModel, createdAt string) {
	if failure == nil || account == nil || apiKey == nil || h.opsService == nil {
		return
	}
	reporter := ProvideAsyncTaskErrorRecorder(h.opsService)
	if !reporter.Enabled(ctx) || shouldSkipOpsErrorLog(ctx, h.opsService, failure.Message, "", c.Request.URL.Path) {
		return
	}
	kind := "grok_video"
	if endpoint.IsSeedance() {
		kind = "seedance_video"
	}
	groupID := derefGroupID(apiKey.GroupID)
	id := failure.TaskID
	meta := service.NewOpsAsyncTask(kind, strings.TrimPrefix(id, "seedance:"), "generation", groupID, apiKey.UserID, apiKey.ID, account.ID)
	if meta == nil {
		return
	}
	meta.Stage, meta.ResultState, meta.ReasonCode, meta.Dispatch = "provider_result", failure.State, failure.Code, "sent"
	meta.UpstreamTaskID = strings.TrimPrefix(id, "seedance:")
	meta.ObservedRequestID = failure.RequestID
	meta.UpstreamObservedAtMs = failure.At.UnixMilli()
	entry := service.OpsAsyncFailure(meta, http.StatusBadGateway, "upstream", failure.Message)
	entry.ErrorType = "upstream_error"
	entry.AccountID = &account.ID
	entry.UserID = &apiKey.UserID
	entry.APIKeyID = &apiKey.ID
	entry.GroupID = apiKey.GroupID
	entry.Platform = account.Platform
	entry.UpstreamStatusCode = &failure.HTTPStatus
	entry.UpstreamModel = failure.Model
	entry.Model = requestedModel
	entry.RequestedModel = requestedModel
	if shouldSkipAsyncTaskFailure(c, entry) {
		return
	}
	if isGrokVideoCreateEndpoint(endpoint) {
		start, _ := time.Parse(time.RFC3339Nano, createdAt)
		entry.DurationMs = service.OpsAsyncDuration(start, failure.At)
	} else {
		pending, err := h.gatewayService.LoadGrokVideoPendingBilling(ctx, id, apiKey.UserID, apiKey.ID)
		if err == nil && pending != nil && pending.OpsGroupID == groupID && pending.OpsAccountID == account.ID && pending.OpsKind == kind {
			entry.RequestID = pending.SubmitRequestID
			entry.ClientRequestID = pending.SubmitClientRequestID
			entry.RequestPath = pending.SubmitPath
			entry.InboundEndpoint = pending.SubmitPath
			entry.RequestedModel = firstNonEmptyString(pending.OriginalModel, pending.Model)
			entry.Model = entry.RequestedModel
			entry.UpstreamModel = firstNonEmptyString(pending.UpstreamModel, entry.UpstreamModel)
			meta.UpstreamRequestID = pending.SubmitUpstreamRequestID
			start, _ := time.Parse(time.RFC3339Nano, pending.CreatedAt)
			entry.DurationMs = service.OpsAsyncDuration(start, failure.At)
		} else {
			entry.Model = ""
			entry.RequestedModel = ""
			entry.RequestPath = c.Request.URL.Path
			entry.RequestID = ""
			entry.ClientRequestID = ""
		}
	}
	entry.UpstreamErrorMessage = &failure.Message
	if !isGrokVideoCreateEndpoint(endpoint) {
		if entry.InboundEndpoint == "" {
			entry.InboundEndpoint = GetInboundEndpoint(c)
		}
		entry.UpstreamEndpoint = GetUpstreamEndpoint(c, account.Platform)
		reporter.Report(ctx, nil, entry)
	} else {
		reporter.Report(ctx, c, entry)
	}
}

func setNativeVideoOpsSnapshot(c *gin.Context, pending *service.GrokVideoPendingBilling, account *service.Account, key *service.APIKey, endpoint service.GrokMediaEndpoint, result *service.OpenAIForwardResult) {
	pending.OpsGroupID = derefGroupID(key.GroupID)
	pending.OpsAccountID = account.ID
	pending.OpsKind = "grok_video"
	if endpoint.IsSeedance() {
		pending.OpsKind = "seedance_video"
	}
	pending.SubmitRequestID, _ = c.Request.Context().Value(ctxkey.RequestID).(string)
	pending.SubmitClientRequestID, _ = c.Request.Context().Value(ctxkey.ClientRequestID).(string)
	pending.SubmitPath = c.Request.URL.Path
	pending.SubmitUpstreamRequestID = firstNonEmptyString(result.RequestID, result.ResponseHeaders.Get("x-request-id"))
}
