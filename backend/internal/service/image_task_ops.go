package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptrace"
	"sync/atomic"
	"time"
)

type imageTaskEvidenceKey struct{}
type imageTaskStageKey struct{}

// ImageTaskExecutionEvidence belongs to a single detached image task.
// These scalars reflect the actual generation invocation, not scheduling.
type ImageTaskExecutionEvidence struct {
	AccountID     int64
	AuthFailure   bool
	Capture       func()
	Model         string
	Endpoint      string
	Dispatch      string
	HTTPStatus    int
	RequestID     string
	ObservedAt    time.Time
	StartedAt     time.Time
	Report        func(context.Context, *ImageTaskRecord, int, json.RawMessage, string)
	stateReported bool
}

func WithImageTaskExecutionEvidence(ctx context.Context, evidence *ImageTaskExecutionEvidence) context.Context {
	return context.WithValue(ctx, imageTaskEvidenceKey{}, evidence)
}
func ImageTaskEvidence(ctx context.Context) *ImageTaskExecutionEvidence {
	if ctx == nil {
		return nil
	}
	evidence, _ := ctx.Value(imageTaskEvidenceKey{}).(*ImageTaskExecutionEvidence)
	return evidence
}
func ResetImageTaskDispatch(ctx context.Context) {
	if e := ImageTaskEvidence(ctx); e != nil {
		e.AccountID = 0
		e.AuthFailure = false
		e.Model = ""
		e.Endpoint = ""
		e.Dispatch = "not_sent"
		e.HTTPStatus = 0
		e.RequestID = ""
		e.ObservedAt = time.Time{}
	}
}

func WithImageTaskFailureStage(ctx context.Context, stage string) context.Context {
	return context.WithValue(ctx, imageTaskStageKey{}, stage)
}
func ImageTaskFailureStage(ctx context.Context) string {
	stage, _ := ctx.Value(imageTaskStageKey{}).(string)
	if stage == "" {
		return "generation"
	}
	return stage
}

// ObserveAsyncImageDispatch records only the actual generation call. The
// existing transport retry and response processing keep their ownership.
func ObserveAsyncImageDispatch(req *http.Request, account *Account, model string, traceSupported bool) func(*http.Response) {
	evidence := ImageTaskEvidence(req.Context())
	if evidence == nil {
		return func(*http.Response) {}
	}
	evidence.AccountID, evidence.Model, evidence.Endpoint = account.ID, model, req.URL.Path
	evidence.Dispatch, evidence.HTTPStatus, evidence.RequestID = "unknown", 0, ""
	var gotConn, wrote atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { gotConn.Store(true) }, WroteRequest: func(info httptrace.WroteRequestInfo) {
		if info.Err == nil {
			wrote.Store(true)
		}
	}}
	*req = *req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	return func(resp *http.Response) {
		evidence.ObservedAt = time.Now()
		if resp != nil {
			evidence.Dispatch, evidence.HTTPStatus = "sent", resp.StatusCode
			evidence.RequestID = firstNonEmpty(resp.Header.Get("x-request-id"), resp.Header.Get("x-oneapi-request-id"), resp.Header.Get("x-goog-request-id"), resp.Header.Get("xai-request-id"))
		} else if wrote.Load() {
			evidence.Dispatch = "sent"
		} else if traceSupported && !gotConn.Load() {
			evidence.Dispatch = "not_sent"
		}
		if a := geminiImageTaskResponseFromContext(req.Context()); a != nil && a.Unsent {
			evidence.Dispatch = "not_sent"
		}
	}
}

func SupportsImageDispatchTrace(upstream any) bool {
	t, ok := upstream.(interface{ SupportsVideoRelayConnectionTrace() bool })
	return ok && t.SupportsVideoRelayConnectionTrace()
}

func ReportImageTaskFailure(ctx context.Context, id string, status int, taskErr json.RawMessage, stage string) {
	evidence := ImageTaskEvidence(ctx)
	if evidence == nil || evidence.Report == nil {
		return
	}
	if evidence.Capture != nil {
		evidence.Capture()
	}
	if stage == "task_state" {
		if evidence.stateReported {
			return
		}
		evidence.stateReported = true
	}
	evidence.Report(ctx, &ImageTaskRecord{ID: id, CreatedAt: evidence.StartedAt.Unix()}, status, taskErr, stage)
}
