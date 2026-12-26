package service

import (
	"strconv"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const streamDiagnosticsWindow = 7 * 24 * time.Hour

// Only an explicit admin action can start a window. Neither a settings
// snapshot nor the browser supplies the expiration to persist.
func (settings *SystemSettings) SetOpenAIStreamDiagnostics(enabled bool) {
	now := time.Now()
	settings.writeStreamDiagnostics = !enabled || !streamDiagnosticsActive(settings.OpenAIStreamDiagnosticsUntil, now)
	if !enabled {
		settings.OpenAIStreamDiagnosticsUntil = 0
	} else if settings.writeStreamDiagnostics {
		settings.OpenAIStreamDiagnosticsUntil = now.Add(streamDiagnosticsWindow).UnixMilli()
	}
}

func streamDiagnosticsActive(until int64, now time.Time) bool {
	return until > now.UnixMilli() && until <= now.Add(streamDiagnosticsWindow).UnixMilli()
}

func parseStreamDiagnosticsUntil(raw string) int64 {
	until, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || !streamDiagnosticsActive(until, time.Now()) {
		return 0
	}
	return until
}

type streamDiagnosticsConfig struct {
	until         int64
	monitoringOff bool
}

var streamDiagnosticsRuntime atomic.Pointer[streamDiagnosticsConfig]

// Called under the existing settings write lock. Merge only the two keys
// present in this write, including when monitoring is changed independently.
func publishStreamDiagnosticsWrite(updates map[string]string) {
	until, hasUntil := updates[SettingKeyOpenAIStreamDiagnosticsUntil]
	monitoring, hasMonitoring := updates[SettingKeyOpsMonitoringEnabled]
	if !hasUntil && !hasMonitoring {
		return
	}
	for {
		prev := streamDiagnosticsRuntime.Load()
		var next streamDiagnosticsConfig
		if prev != nil {
			next = *prev
		}
		if hasUntil {
			next.until = parseStreamDiagnosticsUntil(until)
		}
		if hasMonitoring {
			next.monitoringOff = !parseOpsMonitoringEnabled(monitoring)
		}
		if streamDiagnosticsRuntime.CompareAndSwap(prev, &next) {
			return
		}
	}
}

// One tracker per HTTP attempt. Only fixed categories, counters and flags may
// outlive observe. In particular, never retain a gjson substring of a frame.
type openAIStreamOutput struct {
	FirstEvent     string            `json:"first_event"`
	Subtype        string            `json:"subtype,omitempty"`
	Reason         string            `json:"reason"`
	DataIndex      int               `json:"data_index,omitempty"`
	Sequence       *int64            `json:"sequence_number,omitempty"`
	Write          string            `json:"write"`
	Written        streamOutputFlags `json:"written"`
	QueueHeartbeat bool              `json:"queue_heartbeat,omitempty"`
	Keepalive      bool              `json:"keepalive,omitempty"`
}

type streamOutputFlags struct {
	Text      bool `json:"text"`
	Reasoning bool `json:"reasoning"`
	Tool      bool `json:"tool"`
	Other     bool `json:"other"`
	Unknown   bool `json:"unknown"`
}

type streamOutputTrace struct {
	output    openAIStreamOutput
	pending   streamOutputFlags
	dataIndex int
}

func newStreamOutputTrace() *streamOutputTrace {
	cached := streamDiagnosticsRuntime.Load()
	if cached == nil || cached.until == 0 || cached.monitoringOff || !streamDiagnosticsActive(cached.until, time.Now()) {
		return nil
	}
	return &streamOutputTrace{}
}

// Reuse the real output boundary. Visible output and TTFT are different
// decisions, so neither of them can substitute for startsClientOutput.
func (t *streamOutputTrace) observe(data, event string, startsClientOutput bool) {
	t.dataIndex++
	if !startsClientOutput || event == "response.failed" || event == "error" {
		return
	}
	first := t.output.FirstEvent == ""
	if first {
		t.output.DataIndex = t.dataIndex
		t.output.Write = "buffered"
		seq := gjson.Get(data, "sequence_number")
		if seq.Type == gjson.Number {
			if n, err := strconv.ParseInt(seq.Raw, 10, 64); err == nil && n >= 0 {
				t.output.Sequence = &n
			}
		}
	}
	kind, subtype, reason := classifyStreamOutput(data, event, &t.pending)
	if first {
		t.output.FirstEvent, t.output.Subtype, t.output.Reason = kind, subtype, reason
	}
}

// Return only constants. Unknown upstream names may themselves contain private data.
func classifyStreamOutput(data, event string, flags *streamOutputFlags) (string, string, string) {
	switch event {
	case "response.relay_ready":
		flags.Unknown = true
		return "relay_ready", "", "not_empty_or_conflicting"
	case "response.output_text.delta", "response.output_text.done", "response.refusal.delta", "response.refusal.done":
		field := "delta"
		if event == "response.output_text.done" {
			field = "text"
		} else if event == "response.refusal.done" {
			field = "refusal"
		}
		value := gjson.Get(data, field)
		if value.Type == gjson.String && value.Raw != `""` && value.Raw != "" {
			flags.Text = true
			if field == "delta" {
				return "text_delta", "", "nonempty_text"
			}
			return "text_done", "", "nonempty_text"
		}
		flags.Unknown = true
		return "text", "", "unrecognized_shape"
	case "response.reasoning_summary_text.delta", "response.reasoning_text.delta",
		"response.reasoning_summary_text.done", "response.reasoning_text.done",
		"response.reasoning_summary_part.added", "response.reasoning_summary_part.done":
		flags.Reasoning = true
		return "reasoning", "", "reasoning_event"
	case "response.function_call_arguments.delta", "response.function_call_arguments.done",
		"response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		flags.Tool = true
		return "tool", "", "tool_input"
	case "response.output_item.added", "response.output_item.done":
		kind := "output_item_added"
		if event == "response.output_item.done" {
			kind = "output_item_done"
		}
		item := gjson.Get(data, "item")
		switch item.Get("type").String() {
		case "reasoning":
			flags.Reasoning = true
			if item.Get("encrypted_content").String() != "" {
				return kind, "reasoning", "encrypted_content_present"
			}
			return kind, "reasoning", "reasoning_item"
		case "message":
			hasText := false
			item.Get("content").ForEach(func(_, part gjson.Result) bool {
				if part.Get("text").String() != "" || part.Get("refusal").String() != "" {
					hasText = true
					return false
				}
				return true
			})
			if !hasText {
				flags.Unknown = true
				return kind, "message", "no_recognized_content"
			}
			flags.Text = true
			return kind, "message", "message_content"
		case "function_call", "custom_tool_call", "web_search_call", "file_search_call",
			"computer_call", "image_generation_call", "code_interpreter_call", "mcp_call":
			flags.Tool = true
			return kind, "tool", "tool_item"
		case "compaction":
			flags.Other = true
			return kind, "compaction", "compaction_item"
		default:
			flags.Unknown = true
			return kind, "unknown", "unrecognized_item"
		}
	case "response.content_part.added", "response.content_part.done":
		part := gjson.Get(data, "part")
		if part.Get("text").String() != "" || part.Get("refusal").String() != "" {
			flags.Text = true
			return "content_part", "text", "nonempty_text"
		}
		flags.Unknown = true
		return "content_part", "unknown", "unrecognized_part"
	case "response.audio.delta", "response.image_generation_call.partial_image":
		flags.Other = true
		return "media", "", "media_event"
	case "response.output_text.annotation.added":
		return "annotation", "", "notification"
	default:
		flags.Unknown = true
		return "unknown", "", "default_output_rule"
	}
}

// Count only successfully flushed events. A buffer flush confirms gateway
// writes, never receipt by a remote client. A partial write is inconclusive.
func (t *streamOutputTrace) flushed() {
	if t.output.FirstEvent == "" {
		return
	}
	t.output.Write = "written"
	t.output.Written = t.pending
}

func (t *streamOutputTrace) failure(c *gin.Context, localStarted, disconnected bool) *openAIStreamOutput {
	out := t.output
	out.QueueHeartbeat = c.GetInt(GatewayStreamHeartbeatBytesKey) > 0
	out.Keepalive = c.GetInt(openAIStreamKeepaliveBytesKey) > 0
	if out.FirstEvent == "" {
		out.FirstEvent = "unknown"
		out.Reason = "writer_size"
		if localStarted {
			out.Reason = "local_output_flag"
		}
		out.Write = "unknown"
		out.Written.Unknown = true
	}
	if disconnected {
		out.Write = "write_failed"
		out.Written.Unknown = true
	}
	return &out
}
