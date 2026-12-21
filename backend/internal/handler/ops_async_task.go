package handler

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func ProvideAsyncTaskErrorRecorder(ops *service.OpsService) *service.AsyncTaskErrorRecorder {
	return &service.AsyncTaskErrorRecorder{
		EnabledFunc: func(ctx context.Context) bool { return ops != nil && ops.IsMonitoringEnabled(ctx) },
		RecordFunc: func(ctx context.Context, c *gin.Context, entry *service.OpsInsertErrorLogInput) {
			if ops == nil || entry == nil || entry.AsyncTask == nil {
				return
			}
			if c != nil {
				if shouldSkipAsyncTaskFailure(c, entry) {
					return
				}
				if c.Request != nil {
					if entry.RequestID == "" {
						entry.RequestID, _ = c.Request.Context().Value(ctxkey.RequestID).(string)
					}
					if entry.ClientRequestID == "" {
						entry.ClientRequestID, _ = c.Request.Context().Value(ctxkey.ClientRequestID).(string)
					}
					if entry.RequestPath == "" {
						entry.RequestPath = c.Request.URL.Path
					}
				}
				if key := getOpsAPIKey(c); key != nil {
					if entry.APIKeyID == nil {
						entry.APIKeyID = &key.ID
					}
					if entry.UserID == nil {
						entry.UserID = &key.UserID
					}
					if entry.GroupID == nil {
						entry.GroupID = key.GroupID
					}
					if entry.Platform == "" && key.Group != nil {
						entry.Platform = key.Group.Platform
					}
				}
				if entry.Model == "" {
					entry.Model = c.GetString(opsModelKey)
				}
				if entry.RequestedModel == "" {
					entry.RequestedModel = entry.Model
				}
				if entry.InboundEndpoint == "" {
					entry.InboundEndpoint = GetInboundEndpoint(c)
				}
				if entry.RequestType == nil {
					entry.RequestType = opsRequestTypeFromContext(c)
				}
				applyOpsLatencyFieldsFromContext(c, entry)
				if entry.ErrorPhase == "" {
					if t, code := service.OpsLocalErrorType(c); t != "" {
						entry.ErrorType = normalizeOpsErrorType(t, code)
					}
					entry.ErrorPhase, entry.IsBusinessLimited, entry.ErrorOwner, entry.ErrorSource = classifyOpsErrorLog(c, entry.ErrorType, entry.ErrorMessage, entry.AsyncTask.ReasonCode, entry.StatusCode)
				}
			}
			entry.ErrorType = normalizeOpsErrorType(entry.ErrorType, entry.AsyncTask.ReasonCode)
			if entry.ErrorPhase == "" {
				entry.ErrorPhase = classifyOpsPhase(entry.ErrorType, entry.ErrorMessage, entry.AsyncTask.ReasonCode)
			}
			if entry.ErrorOwner == "" {
				entry.ErrorOwner = classifyOpsErrorOwner(entry.ErrorPhase, entry.ErrorMessage)
			}
			if entry.ErrorSource == "" {
				entry.ErrorSource = classifyOpsErrorSource(entry.ErrorPhase, entry.ErrorMessage)
			}
			entry.Severity = classifyOpsSeverity(entry.ErrorType, entry.StatusCode)
			if entry.ErrorPhase == "request" || entry.ErrorPhase == "auth" {
				entry.IsBusinessLimited = classifyOpsIsBusinessLimited(entry.ErrorType, entry.ErrorPhase, entry.AsyncTask.ReasonCode, entry.StatusCode, entry.ErrorMessage)
			}
			if strings.TrimSpace(entry.ErrorMessage) == "" {
				entry.ErrorMessage = "Asynchronous task failed"
			}
			service.NormalizeAsyncTaskLog(entry)
			if shouldSkipOpsErrorLog(ctx, ops, entry.ErrorMessage, entry.ErrorBody, entry.RequestPath) {
				return
			}
			enqueueOpsErrorLog(ops, entry)
		},
	}
}

func shouldSkipAsyncTaskFailure(c *gin.Context, entry *service.OpsInsertErrorLogInput) bool {
	if c == nil || entry == nil || entry.AsyncTask == nil || entry.ErrorPhase == "internal" || entry.AccountID == nil || entry.AsyncTask.Kind == "grok_realtime" {
		return false
	}
	raw, _ := c.Get(service.OpsUpstreamErrorsKey)
	events, _ := raw.([]*service.OpsUpstreamErrorEvent)
	for i := len(events) - 1; i >= 0; i-- {
		event := events[i]
		if event == nil {
			continue
		}
		return event.AccountID == *entry.AccountID && (entry.AsyncTask.UpstreamObservedAtMs == 0 || event.AtUnixMs >= entry.AsyncTask.UpstreamObservedAtMs) && (event.SkipMonitoring || c.GetBool(service.OpsSkipPassthroughKey))
	}
	return entry.AsyncTask.Dispatch != "not_sent" && c.GetBool(service.OpsSkipPassthroughKey)
}
