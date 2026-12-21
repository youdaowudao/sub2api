package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
)

// OpsAsyncTask contains only bounded, administrator-facing task evidence.
// DedupeKey is derived from public task identity, never credentials.
type OpsAsyncTask struct {
	TaskID               string `json:"task_id"`
	Kind                 string `json:"kind"`
	Fact                 string `json:"fact"`
	DedupeKey            string `json:"dedupe_key"`
	Stage                string `json:"stage"`
	ResultState          string `json:"result_state"`
	ReasonCode           string `json:"reason_code,omitempty"`
	Dispatch             string `json:"dispatch"`
	UpstreamTaskID       string `json:"upstream_task_id,omitempty"`
	UpstreamRequestID    string `json:"upstream_request_id,omitempty"`
	ObservedRequestID    string `json:"observed_request_id,omitempty"`
	UpstreamObservedAtMs int64  `json:"upstream_observed_at_ms,omitempty"`
	EvidenceRank         int    `json:"evidence_rank,omitempty"`
	SuccessCount         int    `json:"success_count,omitempty"`
	FailCount            int    `json:"fail_count,omitempty"`
	TotalCount           int    `json:"total_count,omitempty"`
}

func NewOpsAsyncTask(kind, id, fact string, scope ...int64) *OpsAsyncTask {
	if id == "" {
		return nil
	}
	identity, _ := json.Marshal([]any{kind, id, fact, scope})
	digest := sha256.Sum256(identity)
	displayID := safeAsyncID(id)
	if displayID == "" {
		displayID = "[redacted-task-id]"
	}
	return &OpsAsyncTask{TaskID: displayID, Kind: kind, Fact: fact, DedupeKey: hex.EncodeToString(digest[:]), Dispatch: "unknown"}
}

func safeAsyncText(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, ""), "\x00", "")
}

func safeAsyncID(value string) string {
	value = strings.TrimSpace(safeAsyncText(value))
	if strings.Contains(value, "://") || strings.ContainsAny(value, "?&#\r\n \t<>\"\\") {
		return ""
	}
	return truncateString(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value), 256)
}

// SafeAsyncTaskReason does not retain request bodies or raw provider payloads.
var asyncRequestContentWord = regexp.MustCompile(`(?i)\b(?:prompt|input|contents|messages)\b`)

var asyncPrivateTextField = regexp.MustCompile(`(?i)(?:^|[\s,{])(?:prompt|contents?|messages?|input|request_body|api[_-]?key|authorization|cookie|inline[_-]?data|b64_json)["']?\s*[:=]`)

func SafeAsyncTaskReason(message string) string {
	message = truncateString(safeAsyncText(message), 2048)
	trimmed := strings.TrimSpace(message)
	lower := strings.ToLower(trimmed)
	structured := strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") && !strings.HasPrefix(trimmed, "[redacted")
	echoedText := asyncRequestContentWord.MatchString(trimmed) || strings.Contains(message, "提示词") || strings.Contains(message, "输入内容")
	if structured || echoedText {
		return "The operation returned an error containing private request or response data"
	}
	if asyncPrivateTextField.MatchString(message) || strings.Contains(message, "提示词:") || strings.Contains(message, "提示词：") {
		return "The operation returned an error containing private request or response data"
	}
	for _, marker := range []string{`"prompt"`, `"contents"`, `"messages"`, `"input"`, `"authorization"`, `"api_key"`, "inline_data", "inlinedata", "b64_json", "cookie:", "set-cookie", "data:"} {
		if strings.Contains(lower, marker) {
			return "The operation returned an error containing private request or response data"
		}
	}
	message = RedactGeminiImageTaskError(message)
	cleaner := &videoDiagnosticCleaner{ctx: context.Background(), long: strings.NewReplacer()}
	return truncateString(safeAsyncText(cleaner.text(message)), 512)
}

func OpsAsyncDuration(start, end time.Time) *int64 {
	if start.IsZero() || end.Before(start) {
		return nil
	}
	ms := end.Sub(start).Milliseconds()
	if ms > 2147483647 {
		return nil
	}
	return &ms
}

// AsyncTaskErrorRecorder is provided by the existing handler Ops queue.
// Services call it synchronously with a small immutable snapshot after an
// observed task outcome; no Gin context or task payload is retained.
type AsyncTaskErrorRecorder struct {
	EnabledFunc func(context.Context) bool
	RecordFunc  func(context.Context, *gin.Context, *OpsInsertErrorLogInput)
}

func (r *AsyncTaskErrorRecorder) Enabled(ctx context.Context) bool {
	return r != nil && r.RecordFunc != nil && (r.EnabledFunc == nil || r.EnabledFunc(ctx))
}

func (r *AsyncTaskErrorRecorder) Report(ctx context.Context, c *gin.Context, entry *OpsInsertErrorLogInput) {
	if entry != nil && entry.AsyncTask != nil && r.Enabled(ctx) {
		r.RecordFunc(ctx, c, entry)
	}
}

func OpsAsyncFailure(meta *OpsAsyncTask, status int, phase, message string) *OpsInsertErrorLogInput {
	if status <= 0 {
		status = http.StatusBadGateway
	}
	return &OpsInsertErrorLogInput{AsyncTask: meta, StatusCode: status, ErrorPhase: phase, ErrorType: "api_error", ErrorMessage: SafeAsyncTaskReason(message), CreatedAt: time.Now()}
}

// NormalizeAsyncTaskLog bounds new diagnostic fields to their existing SQL
// column limits. It never changes the execution request or task result.
func NormalizeAsyncTaskLog(entry *OpsInsertErrorLogInput) {
	if entry == nil || entry.AsyncTask == nil {
		return
	}
	m := entry.AsyncTask
	m.TaskID = safeAsyncID(m.TaskID)
	if m.TaskID == "" {
		m.TaskID = "[redacted-task-id]"
	}
	m.UpstreamTaskID = safeAsyncID(m.UpstreamTaskID)
	m.UpstreamRequestID = safeAsyncID(m.UpstreamRequestID)
	m.ObservedRequestID = safeAsyncID(m.ObservedRequestID)
	m.ReasonCode = truncateString(safeAsyncID(SafeAsyncTaskReason(m.ReasonCode)), 128)
	entry.RequestID = safeAsyncID(entry.RequestID)
	entry.ClientRequestID = safeAsyncID(entry.ClientRequestID)
	for _, item := range []struct {
		value *string
		limit int
	}{
		{&entry.RequestID, 64}, {&entry.ClientRequestID, 64}, {&entry.Platform, 32}, {&entry.Model, 100}, {&entry.RequestedModel, 100}, {&entry.UpstreamModel, 100}, {&entry.RequestPath, 256}, {&entry.InboundEndpoint, 256}, {&entry.UpstreamEndpoint, 256}, {&entry.ErrorType, 64}, {&entry.ErrorPhase, 32}, {&entry.ErrorOwner, 32}, {&entry.ErrorSource, 64},
	} {
		*item.value = truncateString(safeAsyncText(*item.value), item.limit)
	}
	entry.ErrorMessage = SafeAsyncTaskReason(entry.ErrorMessage)
	// Only generated summaries, never raw upstream payloads, enter the user body.
	if entry.ErrorBody != "" {
		var lines []string
		for _, line := range strings.Split(entry.ErrorBody, "\n") {
			lines = append(lines, SafeAsyncTaskReason(line))
		}
		entry.ErrorBody = truncateString(strings.Join(lines, "\n"), 2048)
	}
	entry.APIKeyPrefix = ""
	entry.UpstreamErrorDetail = nil
	if entry.UpstreamErrorMessage != nil {
		v := SafeAsyncTaskReason(*entry.UpstreamErrorMessage)
		entry.UpstreamErrorMessage = &v
	}
	for _, ev := range entry.UpstreamErrors {
		if ev != nil {
			ev.Message = SafeAsyncTaskReason(ev.Message)
			ev.AccountName = safeAsyncText(ev.AccountName)
			ev.ProxyName = safeAsyncText(ev.ProxyName)
			ev.Platform = safeAsyncText(ev.Platform)
			ev.Kind = safeAsyncText(ev.Kind)
			ev.Stage = safeAsyncText(ev.Stage)
			ev.Scope = safeAsyncText(ev.Scope)
			ev.Detail = ""
			ev.UpstreamResponseBody = ""
			ev.ReportedHeaders = nil
			ev.UpstreamURL = ""
			ev.Reason = truncateString(SafeAsyncTaskReason(ev.Reason), 128)
			ev.UpstreamRequestID = safeAsyncID(ev.UpstreamRequestID)
		}
	}
}

func EncodeOpsAsyncTask(meta *OpsAsyncTask) string {
	if meta == nil || meta.TaskID == "" || meta.Kind == "" || meta.Fact == "" || len(meta.DedupeKey) != 64 {
		return ""
	}
	raw, err := json.Marshal(meta)
	if err != nil || len(raw) > 2048 {
		return ""
	}
	return string(raw)
}

func DecodeOpsAsyncTask(raw string) *OpsAsyncTask {
	if raw == "" || len(raw) > 2048 {
		return nil
	}
	var meta OpsAsyncTask
	if json.Unmarshal([]byte(raw), &meta) != nil || EncodeOpsAsyncTask(&meta) == "" {
		return nil
	}
	return &meta
}
