package service

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"
)

const (
	nativeTPMGrace               = 500 * time.Millisecond
	nativeTPMFrameLimit          = 64 * 1024
	nativeTPMTimerArmed   uint32 = 1
	nativeTPMTimerStopped uint32 = 2
	nativeTPMTimerExpired uint32 = 3
)

// Check the ambiguity-sensitive fields even when a provider includes optional
// extensions. gjson's ordinary lookup alone would accept duplicate members.
func nativeTPMUniqueFields(object gjson.Result, fields ...string) bool {
	var seen uint64
	valid := object.IsObject()
	object.ForEach(func(key, _ gjson.Result) bool {
		for i, field := range fields {
			if key.String() == field {
				bit := uint64(1) << i
				if seen&bit != 0 {
					valid = false
					return false
				}
				seen |= bit
				break
			}
		}
		return valid
	})
	return valid
}

// The final error's attribution does not depend on whether the stream was
// eligible for recovery (or whether the recovery switch was enabled).
func isOpenAINativeTPMBareError(payload []byte, eventType string) bool {
	if eventType != "error" || !gjson.ValidBytes(payload) {
		return false
	}
	root := gjson.ParseBytes(payload)
	nested := root.Get("error")
	if root.Get("type").String() != "error" ||
		!nativeTPMUniqueFields(root, "type", "error", "response", "code", "status", "status_code", "http_status", "http_status_code") ||
		!nativeTPMUniqueFields(nested, "type", "code", "message", "status", "status_code", "http_status", "http_status_code") ||
		nested.Get("type").Type != gjson.String || nested.Get("type").String() != "tokens" ||
		nested.Get("code").Type != gjson.String || nested.Get("code").String() != "rate_limit_exceeded" {
		return false
	}
	if code := root.Get("code"); code.Exists() && code.Type != gjson.Null && code.String() != "rate_limit_exceeded" {
		return false
	}
	if root.Get("response.error").Exists() {
		return false
	}
	message := extractOpenAISSEErrorMessage(payload)
	if hit, _, _ := detectOpenAICyberPolicy(payload); hit {
		return false
	}
	if _, balance := classifyUpstreamBalanceExhaustion(http.StatusTooManyRequests, payload, true); balance {
		return false
	}
	for _, path := range openAIStreamErrorStatusPaths {
		if status := gjson.GetBytes(payload, path); status.Exists() && status.Type != gjson.Null && status.Int() != http.StatusTooManyRequests {
			return false
		}
	}
	return openAIStreamFailureStatus(payload, message) == http.StatusTooManyRequests &&
		!isOpenAIContextWindowError(message, payload) && !openAIStream403AccountFailure(payload, message) &&
		!isOpenAIUpstreamCapacityShedEvent(payload)
}

// One independent SSE frame. Only used for a possible error header and after
// a qualified error, never to buffer the ordinary response.
type nativeTPMFrame struct {
	lines   []string
	size    int
	header  string
	data    string
	hasData bool
}

func (f *nativeTPMFrame) add(line string) bool {
	if len(line)+1 > nativeTPMFrameLimit-f.size {
		return false
	}
	f.lines = append(f.lines, line)
	f.size += len(line) + 1
	return true
}

func (f *nativeTPMFrame) replay(consume func(string, bool), drained bool) {
	for i, line := range f.lines {
		consume(line, drained && i == len(f.lines)-1)
	}
}

// All parsing, writes and accounting belong to the consumer. The exceptional
// timer can only close this specific upstream body, and never touches gin.
type nativeTPMRecovery struct {
	body            io.ReadCloser
	account         *Account
	clientCancelled func() bool
	id              string
	high            int64
	disabled        bool
	attempted       bool
	active          bool
	progress        bool
	confirmed       bool
	forwardedHigh   bool
	held            nativeTPMFrame
	next            nativeTPMFrame
	header          string
	hasData         bool
	otherLine       bool
	deadline        time.Time
	graceElapsed    time.Duration
	timer           *time.Timer
	timerState      atomic.Uint32
	outcome         string
}

func newNativeTPMRecovery(body io.ReadCloser, account *Account, clientCancelled func() bool) *nativeTPMRecovery {
	return &nativeTPMRecovery{body: body, account: account, high: -1, clientCancelled: clientCancelled}
}

func (r *nativeTPMRecovery) arm() {
	r.deadline = time.Now().Add(nativeTPMGrace)
	r.timerState.Store(nativeTPMTimerArmed)
	r.timer = time.AfterFunc(time.Until(r.deadline), func() {
		if r.timerState.CompareAndSwap(nativeTPMTimerArmed, nativeTPMTimerExpired) {
			_ = r.body.Close()
		}
	})
}

func (r *nativeTPMRecovery) expired() bool {
	return !r.progress && (r.timerState.Load() == nativeTPMTimerExpired || !time.Now().Before(r.deadline))
}

func (r *nativeTPMRecovery) stop() {
	if r.timer != nil {
		r.timerState.CompareAndSwap(nativeTPMTimerArmed, nativeTPMTimerStopped)
		r.timer.Stop()
		if r.graceElapsed == 0 {
			r.graceElapsed = time.Since(r.deadline.Add(-nativeTPMGrace))
		}
	}
}

func (r *nativeTPMRecovery) accept() bool {
	if r.progress {
		return true
	}
	if r.expired() || !r.timerState.CompareAndSwap(nativeTPMTimerArmed, nativeTPMTimerStopped) {
		return false
	}
	r.timer.Stop()
	// CAS and clock are independent; reject even if the callback was late.
	r.graceElapsed = time.Since(r.deadline.Add(-nativeTPMGrace))
	if r.graceElapsed >= nativeTPMGrace {
		r.timerState.Store(nativeTPMTimerExpired)
		return false
	}
	return true
}

// inspect returns the high-water sequence and whether a known event represents
// progress or a terminal. Absence of an optional metadata sequence returns -1.
// The trusted response identity is established only by response.created.
func (r *nativeTPMRecovery) inspect(data, header string, afterError bool) (seq int64, progress, terminal, valid bool) {
	seq = -1
	if !gjson.Valid(data) {
		return
	}
	root := gjson.Parse(data)
	if !nativeTPMUniqueFields(root, "type", "sequence_number", "response_id", "response", "error", "item", "part", "delta", "text", "refusal", "arguments", "input", "code", "message", "status", "status_code") {
		return
	}
	typ := root.Get("type")
	eventType := typ.String()
	if typ.Type != gjson.String || eventType == "" || (header != "" && header != eventType) {
		return
	}
	response := root.Get("response")
	id := response.Get("id")
	explicit := root.Get("response_id")
	if response.Exists() && (!response.IsObject() || !nativeTPMUniqueFields(response, "id", "status", "error")) {
		return
	}
	for _, value := range []gjson.Result{id, explicit} {
		if value.Exists() && (value.Type != gjson.String || value.String() == "" || (r.id != "" && value.String() != r.id)) {
			return
		}
	}
	if id.Exists() && explicit.Exists() && id.String() != explicit.String() {
		return
	}
	if value := root.Get("sequence_number"); value.Exists() {
		if value.Type != gjson.Number {
			return
		}
		n, err := strconv.ParseInt(value.Raw, 10, 64)
		if err != nil || n < 0 || n <= r.high {
			return
		}
		seq = n
	}
	if eventType == "response.created" {
		if afterError || r.id != "" || id.Type != gjson.String || id.String() == "" || seq < 0 {
			return
		}
		r.id = id.String()
		return seq, false, false, true
	}
	if r.id == "" && (id.Exists() || explicit.Exists()) {
		return
	}
	if openAIStreamEventIsMetadata(eventType) || isOpenAIHTTPRelayReadyMetadata(r.account, data, eventType, header) {
		return seq, false, false, true
	}
	if seq < 0 || r.id == "" {
		return
	}
	if eventType == "error" {
		nested := root.Get("error")
		if nested.Exists() && !nativeTPMUniqueFields(nested, "type", "code", "message", "status", "status_code") {
			return
		}
		if typ := nested.Get("type"); typ.Exists() && typ.Type != gjson.Null && typ.Type != gjson.String {
			return
		}
		if root.Get("response.error").Exists() {
			return
		}
		if outer, inner := root.Get("code"), nested.Get("code"); outer.Type == gjson.String && inner.Type == gjson.String &&
			outer.String() != inner.String() {
			return
		}
		hasError := false
		for _, object := range []gjson.Result{root, nested} {
			for _, field := range []string{"code", "message"} {
				value := object.Get(field)
				if !value.Exists() || value.Type == gjson.Null {
					continue
				}
				if value.Type != gjson.String {
					return seq, false, false, false
				}
				hasError = hasError || value.String() != ""
			}
		}
		if !hasError {
			return
		}
		return seq, false, true, true
	}
	switch eventType {
	case "response.completed", "response.done", "response.failed", "response.incomplete", "response.cancelled", "response.canceled":
		if id.String() != r.id {
			return
		}
		status := response.Get("status")
		switch eventType {
		case "response.completed":
			if status.Type != gjson.String || status.String() != "completed" {
				return
			}
		case "response.done":
			if status.Exists() && (status.Type != gjson.String || status.String() != "completed") {
				return
			}
		case "response.failed", "response.incomplete":
			if status.Exists() && (status.Type != gjson.String || status.String() != strings.TrimPrefix(eventType, "response.")) {
				return
			}
		case "response.cancelled", "response.canceled":
			if status.Exists() && (status.Type != gjson.String || status.String() != "cancelled" && status.String() != "canceled") {
				return
			}
		}
		return seq, false, true, true
	}
	field := ""
	object := false
	switch eventType {
	case "response.output_item.added", "response.output_item.done":
		field, object = "item", true
	case "response.content_part.added", "response.content_part.done", "response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		field, object = "part", true
	case "response.output_text.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta", "response.refusal.delta", "response.function_call_arguments.delta", "response.custom_tool_call_input.delta":
		field = "delta"
	case "response.output_text.done", "response.reasoning_text.done", "response.reasoning_summary_text.done":
		field = "text"
	case "response.refusal.done":
		field = "refusal"
	case "response.function_call_arguments.done":
		field = "arguments"
	case "response.custom_tool_call_input.done":
		field = "input"
	default:
		return
	}
	value := root.Get(field)
	if object {
		// The legacy predicate deliberately treats unknown/empty objects as
		// progress. Recovery requires an actual typed item or content part.
		if !nativeTPMUniqueFields(value, "type", "id", "status", "content", "summary", "arguments", "input", "encrypted_content") ||
			value.Get("type").Type != gjson.String || value.Get("type").String() == "" {
			return
		}
		if field == "item" {
			if value.Get("id").Type != gjson.String || value.Get("id").String() == "" || !nativeTPMKnownItem(value) {
				return
			}
			if eventType == "response.output_item.done" {
				progress = true
			} else {
				progress = nativeTPMAddedItemProgress(value, data, eventType)
			}
		} else {
			if !nativeTPMKnownPart(value, strings.HasPrefix(eventType, "response.reasoning_summary_part.")) {
				return
			}
			progress = openAIStreamDataStartsClientOutput(data, eventType)
		}
	} else {
		if value.Type != gjson.String {
			return
		}
		progress = value.String() != ""
	}
	return seq, progress, false, true
}

// Restrict the recovery-only proof of progress to known item/part shapes.
// The ordinary stream still accepts provider extensions unchanged.
func nativeTPMKnownPart(part gjson.Result, summary bool) bool {
	if !nativeTPMUniqueFields(part, "type", "text", "refusal") {
		return false
	}
	field := ""
	switch part.Get("type").String() {
	case "summary_text":
		if summary {
			field = "text"
		}
	case "output_text":
		if !summary {
			field = "text"
		}
	case "refusal":
		if !summary {
			field = "refusal"
		}
	}
	if field == "" {
		return false
	}
	content := part.Get(field)
	return !content.Exists() || content.Type == gjson.String
}

func nativeTPMKnownItem(item gjson.Result) bool {
	switch item.Get("type").String() {
	case "message", "reasoning":
		summary := item.Get("type").String() == "reasoning"
		field := "content"
		if summary {
			field = "summary"
		}
		if summary {
			encrypted := item.Get("encrypted_content")
			if encrypted.Exists() && encrypted.Type != gjson.String {
				return false
			}
		}
		if parts := item.Get(field); parts.Exists() {
			if !parts.IsArray() {
				return false
			}
			for _, part := range parts.Array() {
				if !nativeTPMKnownPart(part, summary) {
					return false
				}
			}
		}
		return true
	case "function_call", "custom_tool_call", "compaction":
		field := "arguments"
		if item.Get("type").String() == "custom_tool_call" {
			field = "input"
		} else if item.Get("type").String() == "compaction" {
			field = "encrypted_content"
		}
		content := item.Get(field)
		return !content.Exists() || content.Type == gjson.String
	case "web_search_call", "file_search_call", "computer_call", "code_interpreter_call", "image_generation_call",
		"tool_search_call", "local_shell_call", "shell_call", "mcp_call", "mcp_list_tools", "mcp_approval_request":
		return true
	default:
		return false
	}
}

func nativeTPMAddedItemProgress(item gjson.Result, data, eventType string) bool {
	switch item.Get("type").String() {
	case "message", "reasoning", "function_call", "custom_tool_call", "compaction":
		return openAIStreamDataStartsClientOutput(data, eventType)
	default:
		// For recognized server/tool call types, a typed item with an actual
		// execution status represents progress; an empty placeholder does not.
		status := item.Get("status")
		return status.Type == gjson.String && status.String() != ""
	}
}

// Track the normal stream without changing its delivery or staging any bytes.
func (r *nativeTPMRecovery) observe(line string) {
	if r.disabled || r.attempted {
		return
	}
	if line == "" {
		r.header, r.hasData, r.otherLine = "", false, false
		return
	}
	if typ, ok := extractOpenAISSEEventLine(line); ok && !r.hasData && !r.otherLine && r.header == "" {
		if typ == "" {
			r.disabled = true
		}
		r.header = typ
		return
	}
	if data, ok := extractOpenAISSEDataLine(line); ok && !r.hasData && !r.otherLine {
		r.hasData = true
		seq, _, _, valid := r.inspect(data, r.header, false)
		if !valid {
			r.disabled = true
		} else if seq >= 0 {
			r.high = seq
		}
		return
	}
	if strings.HasPrefix(line, ":") && !r.hasData && r.header == "" {
		r.otherLine = true
		return
	}
	r.disabled = true
}

func (r *nativeTPMRecovery) tryError(line string) bool {
	if len(line)+2 > nativeTPMFrameLimit-r.held.size {
		return false
	}
	data, ok := extractOpenAISSEDataLine(line)
	if !ok || !isOpenAINativeTPMBareError([]byte(data), effectiveOpenAISSEEventType([]byte(data), r.held.header)) {
		return false
	}
	seq, _, _, valid := r.inspect(data, r.held.header, true)
	if !valid || !r.held.add(line) {
		return false
	}
	r.held.data, r.held.hasData = data, true
	r.high = seq
	r.attempted, r.active = true, true
	r.arm()
	return true
}

// consume returns an end reason only when the original consumer must finish
// a deliberately withheld failure. Otherwise it delivers the unchanged lines.
func (r *nativeTPMRecovery) consume(line string, drained, committed bool, consume func(string, bool)) string {
	if !r.active {
		if len(r.held.lines) > 0 {
			if committed && r.tryError(line) {
				return ""
			}
			r.held.replay(consume, false)
			for _, held := range r.held.lines {
				r.observe(held)
			}
			r.held = nativeTPMFrame{}
		} else if !r.disabled && !r.attempted && committed && r.id != "" && r.header == "" && !r.hasData && !r.otherLine {
			if header, ok := extractOpenAISSEEventLine(line); ok && header == "error" && r.held.add(line) {
				r.held.header = header
				return ""
			}
			if r.tryError(line) {
				return ""
			}
		}
		r.observe(line)
		consume(line, drained)
		return ""
	}
	if r.expired() {
		return "deadline"
	}
	if !r.confirmed {
		if line == "" && r.held.add(line) {
			r.confirmed = true
			return ""
		}
		// A header + data with extra fields is not an independent frame.
		// Restore the original legacy interpretation without waiting further.
		if !r.timerState.CompareAndSwap(nativeTPMTimerArmed, nativeTPMTimerStopped) {
			return "deadline"
		}
		r.stop()
		r.active = false
		r.outcome = "unsupported_error_framing"
		r.held.replay(consume, false)
		r.held = nativeTPMFrame{}
		consume(line, drained)
		return ""
	}

	f := &r.next
	if !f.add(line) {
		return "frame_limit"
	}
	if line != "" {
		if len(f.lines) == 1 && strings.HasPrefix(line, ":") {
			return ""
		}
		if header, ok := extractOpenAISSEEventLine(line); ok && len(f.lines) == 1 {
			f.header = header
			return ""
		}
		if data, ok := extractOpenAISSEDataLine(line); ok && !f.hasData &&
			(len(f.lines) == 1 || len(f.lines) == 2 && f.header != "") {
			f.data, f.hasData = data, true
			return ""
		}
		return "invalid_frame"
	}
	return r.dispatchNext(drained, consume)
}

// Called on a blank line, or on a natural EOF after a complete JSON data line.
// EOF never synthesizes a trailing blank line that the upstream did not send.
func (r *nativeTPMRecovery) dispatchNext(drained bool, consume func(string, bool)) string {
	f := &r.next
	if !f.hasData {
		if len(f.lines) != 1 && (len(f.lines) != 2 || !strings.HasPrefix(f.lines[0], ":")) {
			return "invalid_frame"
		}
		f.replay(consume, drained)
		r.next = nativeTPMFrame{}
		return ""
	}
	seq, progress, terminal, valid := r.inspect(f.data, f.header, true)
	if !valid {
		return "protocol_conflict"
	}
	if r.expired() {
		return "deadline"
	}
	typ := gjson.Get(f.data, "type").String()
	if terminal && typ == "error" && !r.progress &&
		isOpenAINativeTPMBareError([]byte(f.data), typ) {
		return "repeat_tpm"
	}
	if progress || terminal {
		if !r.progress && r.clientCancelled() {
			return "client_cancelled"
		}
		if !r.accept() {
			return "deadline"
		}
	}
	if progress {
		r.progress = true
	}
	if seq >= 0 {
		r.high = seq
		r.forwardedHigh = true
	}
	f.replay(consume, drained)
	r.next = nativeTPMFrame{}
	if terminal {
		r.active = false
		r.outcome = typ
		r.held = nativeTPMFrame{}
	}
	return ""
}

// At EOF the original data line may itself finish an SSE event; a timeout's
// forced body close is not a natural EOF.
func (r *nativeTPMRecovery) end(natural bool, reason string, consume func(string, bool)) string {
	if !r.active {
		if len(r.held.lines) != 0 {
			r.held.replay(consume, true)
			r.held = nativeTPMFrame{}
		}
		return ""
	}
	if r.expired() {
		return "deadline"
	}
	if natural {
		if !r.confirmed {
			r.confirmed = true
		} else if r.next.hasData {
			if failure := r.dispatchNext(true, consume); failure != "" {
				return failure
			}
			if !r.active {
				return ""
			}
		}
	}
	if !r.progress {
		return reason
	}
	r.outcome = reason
	return ""
}
