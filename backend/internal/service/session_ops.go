package service

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/tidwall/gjson"
)

type SessionDirectionError struct {
	Direction  string
	Err        error
	HTTPStatus int
	Code       string
}

func (e *SessionDirectionError) Error() string { return e.Err.Error() }
func (e *SessionDirectionError) Unwrap() error { return e.Err }
func SessionErrorDirection(err error) string {
	var directed *SessionDirectionError
	if errors.As(err, &directed) {
		return directed.Direction
	}
	return ""
}
func IsUpstreamSessionFailure(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, ErrLiveCallNotFound) {
		return false
	}
	switch coderws.CloseStatus(err) {
	case coderws.StatusNormalClosure, coderws.StatusGoingAway:
		return false
	}
	direction := SessionErrorDirection(err)
	return direction == "upstream_read" || direction == "upstream_write" || direction == "upstream_dial"
}

type SessionEventEvidence struct {
	mu                            sync.Mutex
	eventMessage, eventCode       string
	terminalMessage, terminalCode string
}

func (e *SessionEventEvidence) Observe(payload []byte) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if gjson.GetBytes(payload, "type").String() == "error" && gjson.GetBytes(payload, "error").Exists() {
		e.terminalMessage = SafeAsyncTaskReason(gjson.GetBytes(payload, "error.message").String())
		if e.terminalMessage == "" {
			e.terminalMessage = "Upstream realtime error"
		}
		e.terminalCode = firstNonEmpty(gjson.GetBytes(payload, "error.code").String(), gjson.GetBytes(payload, "error.type").String())
	} else if e.terminalMessage != "" {
		if e.eventMessage == "" {
			e.eventMessage, e.eventCode = e.terminalMessage, e.terminalCode
		}
		e.terminalMessage, e.terminalCode = "", ""
	}
}

// Snapshot separates an earlier observed error followed by more frames from
// the most recent error which can explain an immediate abnormal termination.
func (e *SessionEventEvidence) Snapshot() (eventMessage, eventCode, lastMessage, lastCode string) {
	if e == nil {
		return "", "", "", ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.eventMessage, e.eventCode, e.terminalMessage, e.terminalCode
}

type sessionEvidenceKey struct{}

func WithSessionEvidence(ctx context.Context, e *SessionEventEvidence) context.Context {
	return context.WithValue(ctx, sessionEvidenceKey{}, e)
}
func sessionEvidence(ctx context.Context) *SessionEventEvidence {
	e, _ := ctx.Value(sessionEvidenceKey{}).(*SessionEventEvidence)
	return e
}

func SessionOpsEntry(kind, id, fact string, accountID, userID, keyID, groupID int64, platform, model, path, phase, code, message string, status int, start time.Time) *OpsInsertErrorLogInput {
	meta := NewOpsAsyncTask(kind, id, fact)
	if meta == nil {
		return nil
	}
	meta.Stage = "session"
	meta.ResultState = "failed"
	if fact == "session_event" {
		meta.ResultState = "observed_error"
	}
	meta.ReasonCode = code
	meta.Dispatch = "sent"
	if code == "invalid_request_error" || code == "invalid_request" {
		phase, status = "request", http.StatusBadRequest
	}
	if code == "permission_error" {
		phase, status = "request", http.StatusForbidden
	}
	entry := OpsAsyncFailure(meta, status, phase, message)
	entry.AccountID = &accountID
	entry.UserID = &userID
	entry.APIKeyID = &keyID
	if groupID > 0 {
		entry.GroupID = &groupID
	}
	entry.Platform = platform
	entry.Model = model
	entry.RequestedModel = model
	entry.UpstreamModel = model
	entry.RequestPath = path
	entry.InboundEndpoint = path
	entry.Stream = true
	entry.DurationMs = OpsAsyncDuration(start, time.Now())
	if phase == "upstream" {
		entry.ErrorType = "upstream_error"
	} else if phase == "request" {
		entry.ErrorType = "invalid_request_error"
	}
	return entry
}

type liveOpsFailure struct {
	phase, code, message string
	httpStatus           int
	observedAt           time.Time
}

func (s *OpenAIGatewayService) SetAsyncTaskErrorRecorder(r *AsyncTaskErrorRecorder) {
	s.asyncTaskOps = r
}
func (s *OpenAIGatewayService) reportLiveFailure(record *LiveCallRecord, fact string, failure liveOpsFailure) {
	if record == nil || failure.message == "" || !s.asyncTaskOps.Enabled(context.Background()) {
		return
	}
	status := http.StatusBadGateway
	if failure.phase == "internal" {
		status = http.StatusInternalServerError
	} else if fact == "session_event" && failure.httpStatus < 400 {
		status = http.StatusSwitchingProtocols
	}
	entry := SessionOpsEntry("openai_live", record.CallHash, fact, record.AccountID, record.UserID, record.APIKeyID, record.GroupID, PlatformOpenAI, record.Model, record.InboundEndpoint, failure.phase, failure.code, failure.message, status, record.CreatedAt)
	entry.RequestedModel = record.RequestedModel
	entry.Model = firstNonEmpty(record.RequestedModel, record.Model)
	if !failure.observedAt.IsZero() {
		entry.CreatedAt = failure.observedAt
		entry.DurationMs = OpsAsyncDuration(record.CreatedAt, failure.observedAt)
	}
	if failure.httpStatus > 0 {
		entry.UpstreamStatusCode = &failure.httpStatus
	}
	s.asyncTaskOps.Report(context.Background(), nil, entry)
}

func liveFailureFromError(err error) liveOpsFailure {
	if err == nil || errors.Is(err, context.Canceled) {
		return liveOpsFailure{}
	}
	var directed *SessionDirectionError
	if errors.As(err, &directed) {
		if directed.Direction == "local_setup" {
			return liveOpsFailure{phase: "internal", code: "live_sideband_setup", message: SafeAsyncTaskReason(err.Error())}
		}
		if IsUpstreamSessionFailure(err) {
			code := firstNonEmpty(directed.Code, "live_upstream_connection")
			return liveOpsFailure{phase: "upstream", code: code, message: SafeAsyncTaskReason(err.Error()), httpStatus: directed.HTTPStatus}
		}
	}
	if errors.Is(err, ErrLiveUnavailable) {
		return liveOpsFailure{phase: "internal", code: "live_lease_unavailable", message: "Live session lease could not be maintained"}
	}
	return liveOpsFailure{}
}

type LiveCreateOpsEvidence struct {
	AccountID  int64
	HTTPStatus int
	Phase      string
	Message    string
	RequestID  string
	Previous   []*OpsUpstreamErrorEvent
}

func (e *LiveCreateOpsEvidence) reset() {
	if e == nil {
		return
	}
	previous := e.Previous
	if e.AccountID > 0 && e.Message != "" {
		previous = append(previous, e.event())
	}
	*e = LiveCreateOpsEvidence{Previous: previous, Phase: "internal"}
}

func (e *LiveCreateOpsEvidence) event() *OpsUpstreamErrorEvent {
	return &OpsUpstreamErrorEvent{AccountID: e.AccountID, Platform: PlatformOpenAI, UpstreamStatusCode: e.HTTPStatus, UpstreamRequestID: safeAsyncID(e.RequestID), Kind: "request_error", Message: SafeAsyncTaskReason(e.Message)}
}

func (e *LiveCreateOpsEvidence) Events() []*OpsUpstreamErrorEvent {
	if len(e.Previous) == 0 && e.AccountID == 0 {
		return nil
	}
	return append(append([]*OpsUpstreamErrorEvent(nil), e.Previous...), e.event())
}

type liveCreateEvidenceKey struct{}

func WithLiveCreateOpsEvidence(ctx context.Context, e *LiveCreateOpsEvidence) context.Context {
	return context.WithValue(ctx, liveCreateEvidenceKey{}, e)
}
func liveCreateEvidence(ctx context.Context) *LiveCreateOpsEvidence {
	e, _ := ctx.Value(liveCreateEvidenceKey{}).(*LiveCreateOpsEvidence)
	return e
}
