package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
	"github.com/tidwall/gjson"
)

// GroupProbeTrace is request-local diagnostic state. It is never an
// authentication credential and cannot influence ingress authorization.
type GroupProbeTrace struct {
	group               *Group
	forwardStart        int
	returnedResponseSeq int
	session             string
	mu                  sync.Mutex
	account             *Account
	groupID             int64
	groupName           string
	rows                []GroupProbeAttempt
	emit                func(GroupProbeAttempt)
	started             map[int]time.Time
	incomplete          bool
	blockedReason       string
}

type GroupProbeAttempt struct {
	Sequence      int    `json:"sequence"`
	GroupID       int64  `json:"group_id"`
	GroupName     string `json:"group_name"`
	AccountID     int64  `json:"account_id"`
	AccountName   string `json:"account_name"`
	UpstreamModel string `json:"upstream_model,omitempty"`
	Status        string `json:"status"`
	HTTPStatus    int    `json:"http_status,omitempty"`
	Action        string `json:"action"`
	ElapsedMS     int64  `json:"elapsed_ms,omitempty"`
	Error         string `json:"error,omitempty"`
}

type groupProbeTraceKey struct{}

func NewGroupProbeTrace(group *Group, session string, emit func(GroupProbeAttempt)) *GroupProbeTrace {
	return &GroupProbeTrace{group: group, session: session, groupID: group.ID, groupName: group.Name, emit: emit, started: map[int]time.Time{}}
}

func WithGroupProbeTrace(ctx context.Context, trace *GroupProbeTrace) context.Context {
	return context.WithValue(ctx, groupProbeTraceKey{}, trace)
}

func GroupProbeTraceFromContext(ctx context.Context) *GroupProbeTrace {
	if ctx == nil {
		return nil
	}
	trace, _ := ctx.Value(groupProbeTraceKey{}).(*GroupProbeTrace)
	return trace
}

func (t *GroupProbeTrace) SetAccount(account *Account) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	// Only retain fields used by the diagnostic, not credentials.
	t.account = &Account{ID: account.ID, Name: account.Name, Platform: account.Platform}
}

func (t *GroupProbeTrace) SetGroup(group *Group) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.group, t.groupID, t.groupName = group, group.ID, group.Name
}

func (t *GroupProbeTrace) Snapshot() ([]GroupProbeAttempt, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	complete := !t.incomplete
	for _, row := range t.rows {
		if row.Status == "transport_unconfirmed" || row.Status == "dispatching" || row.Status == "http_accepted" || row.Status == "incomplete" {
			complete = false
		}
	}
	return append([]GroupProbeAttempt(nil), t.rows...), complete
}

func (t *GroupProbeTrace) start(model, action string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.rows) > 0 {
		last := &t.rows[len(t.rows)-1]
		if last.Status == "http_accepted" || last.Status == "dispatching" || last.Status == "forward_complete" {
			last.Status = "transport_unconfirmed"
			last.Error = "Previous response terminal state could not be confirmed"
			t.incomplete = true
			if t.emit != nil {
				t.emit(*last)
			}
		}
	}
	t.returnedResponseSeq = 0
	if t.account == nil || model == "" {
		t.incomplete = true
		return 0
	}
	seq := len(t.rows) + 1
	if action == "" {
		action = "first"
		if len(t.rows) > 0 {
			last := t.rows[len(t.rows)-1]
			switch {
			case last.AccountID != t.account.ID || last.GroupID != t.groupID:
				action = "switch"
			case last.UpstreamModel != model:
				action = "fallback_model"
			default:
				action = "retry"
			}
		}
	}
	row := GroupProbeAttempt{Sequence: seq, GroupID: t.groupID, GroupName: t.groupName, AccountID: t.account.ID, AccountName: t.account.Name, UpstreamModel: model, Status: "dispatching", Action: action}
	t.rows = append(t.rows, row)
	t.started[seq] = time.Now()
	if t.emit != nil {
		t.emit(row)
	}
	return seq
}

func (t *GroupProbeTrace) update(seq int, status string, httpStatus int, message string) {
	if t == nil || seq <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if seq > len(t.rows) {
		return
	}
	row := &t.rows[seq-1]
	row.Status = status
	if httpStatus != 0 {
		row.HTTPStatus = httpStatus
	}
	if message != "" {
		row.Error = SanitizeGroupProbeError(message)
	}
	if started, ok := t.started[seq]; ok {
		row.ElapsedMS = time.Since(started).Milliseconds()
	}
	if t.emit != nil {
		t.emit(*row)
	}
}

// CompleteForward finalizes only the most recent inference attempt matching a
// confirmed forward result. An accepted HTTP response alone is not success.
func (t *GroupProbeTrace) CompleteForward(accountID int64, actualModel string, forwardErr error) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if len(t.rows) <= t.forwardStart {
		if forwardErr == nil {
			t.incomplete = true
		}
		t.mu.Unlock()
		return
	}
	row := t.rows[len(t.rows)-1]
	if row.AccountID != accountID {
		t.incomplete = true
		t.mu.Unlock()
		return
	}
	if actualModel != "" && actualModel != row.UpstreamModel {
		t.incomplete = true
	}
	t.mu.Unlock()
	if forwardErr != nil {
		if row.Status == "http_accepted" {
			t.update(row.Sequence, "failed", 0, "Upstream response did not complete")
		}
		return
	}
	if row.Status == "http_accepted" {
		// Await proof of the actual customer-protocol terminal response
		// from the bounded downstream sink before marking success.
		t.update(row.Sequence, "forward_complete", 0, "")
	} else {
		t.mu.Lock()
		t.incomplete = true
		t.mu.Unlock()
	}
}

// GroupProbeModelReason rejects known media/independent-model operations before
// the public handler's normal group policy and again using the actual wire model.
func GroupProbeModelReason(platform, model string) string {
	if model == "" || strings.TrimSpace(model) != model || strings.ContainsAny(model, "*\r\n") {
		return "non_concrete"
	}
	if platform == PlatformTypeSafe {
		return "protocol"
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	lower = strings.ToLower(xai.StripGrokProviderPrefix(lower))
	base := lower
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	switch {
	case base == defaultGrokRealtimeTestModel, strings.HasPrefix(base, "grok-voice-"), strings.HasPrefix(base, "whisper-"),
		IsGPTImageGenerationModel(model), xai.IsGrokImagineModel(model), isGeminiImageOutputModel(model),
		strings.Contains(lower, "image"), strings.Contains(lower, "imagen"), strings.Contains(lower, "nano-banana"),
		strings.Contains(lower, "video"), strings.Contains(lower, "veo-"), strings.Contains(lower, "audio"),
		strings.Contains(lower, "tts"), strings.Contains(lower, "stt"), strings.Contains(lower, "transcrib"), strings.Contains(lower, "realtime"):
		return "media"
	case strings.Contains(lower, "embedding"), lower == "grok-web-search", strings.Contains(lower, "alpha-search"):
		return "protocol"
	}
	return ""
}

// Inspect only a replay copy. The text probe's existing 128 KiB cap
// applies independently to the wire body and the decoded JSON.
func readGroupProbeReplay(ctx context.Context, req *http.Request) ([]byte, error) {
	const limit = 128 << 10
	if req.GetBody == nil || len(req.Header.Values("Content-Encoding")) > 1 {
		return nil, ErrGroupProbeLocalGuard
	}
	encoding := strings.TrimSpace(req.Header.Get("Content-Encoding"))
	compressed := strings.EqualFold(encoding, "gzip")
	if !compressed && encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, ErrGroupProbeLocalGuard
	}
	replay, err := req.GetBody()
	if err != nil || replay == nil {
		return nil, ErrGroupProbeLocalGuard
	}
	defer func() { _ = replay.Close() }()
	wire, err := pkghttputil.ReadBoundedBodyWithMemoryBudget(ctx, replay, req.ContentLength, limit)
	if err != nil || !compressed {
		return wire, err
	}

	// Antigravity sends one gzip member. Read through its checksum and
	// reject extra members or trailing bytes instead of inspecting a prefix.
	src := bytes.NewReader(wire)
	reader, err := gzip.NewReader(src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	reader.Multistream(false)
	decoded, err := pkghttputil.ReadBoundedBodyWithMemoryBudget(ctx, reader, -1, limit)
	if err != nil {
		return nil, err
	}
	if src.Len() != 0 {
		return nil, ErrGroupProbeLocalGuard
	}
	return decoded, nil
}

// BeginGroupProbeHTTPAttempt is called only at shared transport dispatch,
// after host/client validation. It reads a replayable copy, never consumes the
// real request body, and emits only the model slug. Credential and discovery
// requests are deliberately excluded.
func BeginGroupProbeHTTPAttempt(req *http.Request, action string) (func(*http.Response, error), error) {
	finish, _, err := BeginGroupProbeHTTPAttemptTracked(req, action)
	return finish, err
}

// BeginGroupProbeHTTPAttemptTracked also returns the exact request-local
// sequence for a transport that can internally choose between responses.
func BeginGroupProbeHTTPAttemptTracked(req *http.Request, action string) (func(*http.Response, error), int, error) {
	t := GroupProbeTraceFromContext(req.Context())
	if t != nil {
		if reason := t.BlockedReason(); reason != "" {
			return nil, 0, t.localGuard(reason)
		}
	}
	if t == nil || req.Method != http.MethodPost || req.URL == nil {
		return func(*http.Response, error) {}, 0, nil
	}
	path := req.URL.Path
	lowerPath := strings.ToLower(path)
	for _, part := range []string{"/images/", "/videos/", "/audio/", "/tts", "/stt", "/realtime", "/contents/generations/tasks"} {
		if strings.Contains(lowerPath, part) {
			return nil, 0, t.localGuard("The selected upstream endpoint is not an ordinary text endpoint; request not sent")
		}
	}
	model := ""
	bedrockInvoke := strings.Contains(path, "/model/") && (strings.HasSuffix(path, "/invoke") || strings.HasSuffix(path, "/invoke-with-response-stream"))
	nativeModelAction := strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent") ||
		strings.HasSuffix(path, ":rawPredict") || strings.HasSuffix(path, ":streamRawPredict")
	generation := bedrockInvoke || nativeModelAction || strings.HasSuffix(path, "/messages") || strings.HasSuffix(path, "/chat/completions") || strings.HasSuffix(path, "/responses") || strings.HasSuffix(path, ":generateContent") || strings.HasSuffix(path, ":streamGenerateContent")
	if !generation {
		return func(*http.Response, error) {}, 0, nil
	}
	if nativeModelAction {
		if i := strings.LastIndex(path, "/models/"); i >= 0 {
			model = path[i+len("/models/") : strings.LastIndex(path, ":")]
		}
	}
	if bedrockInvoke {
		i := strings.LastIndex(path, "/model/")
		model = path[i+len("/model/") : strings.LastIndex(path, "/")]
	}
	inspectCtx, release := pkghttputil.WithRequestBodyMemoryScope(req.Context())
	defer release()
	body, err := readGroupProbeReplay(inspectCtx, req)
	if err != nil || !gjson.ValidBytes(body) {
		return nil, 0, t.localGuard("The actual text request could not be confirmed; request not sent")
	}
	if model == "" {
		model = gjson.GetBytes(body, "model").String()
	}
	t.mu.Lock()
	var platform string
	if t.account != nil {
		platform = t.account.Platform
	}
	t.mu.Unlock()
	if GroupProbeModelReason(platform, model) != "" || IsImageGenerationIntentForPlatform(path, model, body, platform) || isGeminiImageGenerationIntent(body, model) {
		return nil, 0, t.localGuard("The selected upstream model is not an ordinary text model; request not sent")
	}
	seq := t.start(model, action)
	if seq == 0 {
		return nil, 0, t.localGuard("The selected upstream account or model could not be confirmed; request not sent")
	}
	return func(resp *http.Response, err error) {
		switch {
		case err != nil || resp == nil:
			t.update(seq, "transport_unconfirmed", 0, "Upstream transport could not be confirmed")
		case resp.StatusCode >= 400:
			t.update(seq, "failed", resp.StatusCode, "Upstream returned an error")
		case resp.StatusCode >= 200 && resp.StatusCode < 300:
			t.update(seq, "http_accepted", resp.StatusCode, "")
		default:
			t.update(seq, "transport_unconfirmed", resp.StatusCode, "Unexpected upstream response")
		}
	}, seq, nil
}

// DiscardUndispatchedAttempt retracts a provisional dispatch only when the
// plugin protocol explicitly confirms that no upstream request was sent.
// The tombstone removes the same row from the live SSE view.
func (t *GroupProbeTrace) DiscardUndispatchedAttempt(sequence int) {
	if t == nil || sequence <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if sequence <= t.forwardStart || sequence != len(t.rows) || t.rows[sequence-1].Status != "dispatching" {
		return
	}
	row := t.rows[sequence-1]
	t.rows = t.rows[:sequence-1]
	delete(t.started, sequence)
	row.Status = "not_sent"
	if t.emit != nil {
		t.emit(row)
	}
}

// RecordTransportAttemptReason augments the exact physical attempt whose
// response a shared transport classified. It does not create an attempt.
func (t *GroupProbeTrace) RecordTransportAttemptReason(sequence int, reason string) {
	if t == nil || sequence <= 0 || reason == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if sequence <= t.forwardStart || sequence > len(t.rows) {
		return
	}
	row := &t.rows[sequence-1]
	row.Error = SanitizeGroupProbeError(reason)
	if t.emit != nil {
		t.emit(*row)
	}
}

// AttributeReturnedResponse preserves the provenance of the original response
// when the transport's internal fallback failed and its existing policy
// returns the original response unchanged.
func (t *GroupProbeTrace) AttributeReturnedResponse(sequence int) {
	if t == nil || sequence <= 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if sequence > t.forwardStart && sequence <= len(t.rows) {
		t.returnedResponseSeq = sequence
	}
}

// RecordOpsError augments a previously observed physical
// attempt, never invents another attempt for a retry/exhaustion notification.
func (t *GroupProbeTrace) RecordOpsError(ev OpsUpstreamErrorEvent) {
	t.mu.Lock()
	if len(t.rows) == 0 {
		t.mu.Unlock()
		return
	}
	row := t.rows[len(t.rows)-1]
	// The Grok transport can return its original response after a second
	// physical request fails. Attribute existing Ops detail to that actual
	// returned response rather than the last chronological attempt.
	if t.returnedResponseSeq > t.forwardStart && t.returnedResponseSeq <= len(t.rows) {
		row = t.rows[t.returnedResponseSeq-1]
		// This exact returned response was already classified by the
		// transport. The upper-level parser may produce only a generic
		// error for its bare text; retain the more precise known fact.
		if row.Error != "" {
			t.mu.Unlock()
			return
		}
	}
	forwardStart := t.forwardStart
	t.mu.Unlock()
	if row.AccountID != ev.AccountID || row.Sequence <= forwardStart {
		return
	}
	if row.Status == "failed" && ev.UpstreamStatusCode == row.HTTPStatus {
		t.update(row.Sequence, "failed", ev.UpstreamStatusCode, ev.Message)
	} else if row.Status == "http_accepted" {
		switch ev.Kind {
		case "stream_error", "stream_failed", openAIStreamFailedAfterOutputKind, "response_error", "first_output_timeout":
			t.update(row.Sequence, "failed", 0, ev.Message)
		}
	}
}

// GroupProbeSessionFromContext is an independent, server-generated session
// namespace. It is never a customer API key or user identity.
func GroupProbeSessionFromContext(ctx context.Context) string {
	if trace := GroupProbeTraceFromContext(ctx); trace != nil {
		return trace.session
	}
	return ""
}

func SanitizeGroupProbeError(message string) string {
	message = logredact.RedactText(sanitizeUpstreamErrorMessage(message))
	if len(message) > 512 {
		message = message[:512]
	}
	return message
}

func (t *GroupProbeTrace) BeginForward(account *Account) {
	if t == nil || account == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.forwardStart = len(t.rows)
	t.returnedResponseSeq = 0
	t.account = &Account{ID: account.ID, Name: account.Name, Platform: account.Platform}
}

func (t *GroupProbeTrace) CurrentGroup() *Group {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.group
}

// ErrGroupProbeLocalGuard is not an upstream fault: the management-only
// safety check prevented the attempted dispatch.
var ErrGroupProbeLocalGuard = errors.New("group probe local dispatch guard")

func IsGroupProbeLocalGuard(err error) bool { return errors.Is(err, ErrGroupProbeLocalGuard) }

func (t *GroupProbeTrace) localGuard(reason string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.blockedReason == "" {
		t.blockedReason = reason
	}
	return fmt.Errorf("%w: %s", ErrGroupProbeLocalGuard, t.blockedReason)
}

// RejectDispatch records a management-only local rejection before physical
// inference dispatch, without creating a fake upstream attempt.
func (t *GroupProbeTrace) RejectDispatch(reason string) {
	if t != nil {
		_ = t.localGuard(reason)
	}
}

// GroupProbePreDispatchError marks an error proven to occur before any
// upstream send. Ordinary customer callers receive their original error.
func GroupProbePreDispatchError(ctx context.Context, err error, reason string) error {
	if trace := GroupProbeTraceFromContext(ctx); trace != nil {
		return trace.localGuard(reason)
	}
	return err
}

func (t *GroupProbeTrace) BlockedReason() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.blockedReason
}

// ConfirmTerminal is called once, after the bounded downstream sink verifies
// normal completion for the actual requested protocol. Never emit optimistic
// success for an accepted HTTP response or an incomplete model response.
func (t *GroupProbeTrace) ConfirmTerminal(success bool, reason string) {
	t.mu.Lock()
	if len(t.rows) == 0 {
		t.mu.Unlock()
		return
	}
	row := t.rows[len(t.rows)-1]
	t.mu.Unlock()
	if success && row.Status == "forward_complete" {
		t.update(row.Sequence, "success", 0, "")
		return
	}
	switch row.Status {
	case "forward_complete", "http_accepted", "dispatching":
		t.update(row.Sequence, "incomplete", 0, reason)
	}
}
