// Package requestobservation carries scalar diagnostics alongside existing
// Responses requests. It holds no payloads or credentials.
package requestobservation

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

type Input struct {
	InputItems          int64  `json:"input_items"`
	InputImages         int64  `json:"input_images"`
	InlineImages        *int64 `json:"inline_images,omitempty"`
	InlineImageBytes    *int64 `json:"inline_image_bytes,omitempty"`
	MaxInlineImageBytes *int64 `json:"max_inline_image_bytes,omitempty"`
	HasPreviousResponse bool   `json:"has_previous_response"`
	HasCompactionItem   bool   `json:"has_compaction_item"`
}

type Snapshot struct {
	*Input
	ReceivedAt           *time.Time     `json:"received_at,omitempty"`
	GatewayRequestID     string         `json:"gateway_request_id,omitempty"`
	WSTurn               int            `json:"ws_turn,omitempty"`
	ClientTransport      string         `json:"client_transport"`
	BodyBytes            *int64         `json:"body_bytes,omitempty"`
	UploadMS             *int64         `json:"upload_ms,omitempty"`
	InboundEncoding      string         `json:"inbound_encoding,omitempty"`
	InboundEncodedBytes  int64          `json:"inbound_encoded_bytes,omitempty"`
	InboundDecodedBytes  int64          `json:"inbound_decoded_bytes,omitempty"`
	UpstreamTransport    string         `json:"upstream_transport,omitempty"`
	UpstreamBodyBytes    *int64         `json:"upstream_body_bytes,omitempty"`
	AttemptedBodyBytes   *int64         `json:"attempted_body_bytes,omitempty"`
	Attempts             int            `json:"send_attempts"`
	UpstreamEncoding     string         `json:"upstream_encoding,omitempty"`
	UpstreamEncodedBytes int64          `json:"upstream_encoded_bytes,omitempty"`
	UpstreamDecodedBytes int64          `json:"upstream_decoded_bytes,omitempty"`
	HistoryReplay        bool           `json:"history_replay"`
	ReplayInputItems     int            `json:"replay_input_items,omitempty"`
	UpstreamRetries      int            `json:"upstream_retries"`
	AccountSwitches      int            `json:"account_switches"`
	BridgeReason         string         `json:"bridge_reason,omitempty"`
	Memory               *MemoryFailure `json:"memory_budget,omitempty"`
	FailurePhase         string         `json:"failure_stage,omitempty"`
	FailureKind          string         `json:"failure_kind,omitempty"`
	ReadLimit            *int64         `json:"read_limit,omitempty"`
	BytesRead            *int64         `json:"bytes_read,omitempty"`
	WSCloseCode          int            `json:"ws_close_code,omitempty"`
	DeclaredBytes        *int64         `json:"declared_bytes,omitempty"`
}

type MemoryFailure struct {
	Requested          int64  `json:"requested_bytes"`
	TotalUsed          int64  `json:"total_used"`
	TotalLimit         int64  `json:"total_limit"`
	WSUsed             *int64 `json:"ws_used,omitempty"`
	WSLimit            *int64 `json:"ws_limit,omitempty"`
	ConnectionUsed     *int64 `json:"connection_used,omitempty"`
	ConnectionLimit    *int64 `json:"connection_limit,omitempty"`
	UserUsed           *int64 `json:"user_used,omitempty"`
	UserLimit          *int64 `json:"user_limit,omitempty"`
	TotalExceeded      bool   `json:"total_exceeded"`
	WSExceeded         bool   `json:"ws_exceeded"`
	ConnectionExceeded bool   `json:"connection_exceeded"`
	UserExceeded       bool   `json:"user_exceeded"`
}

type Observation struct {
	mu            sync.Mutex
	value         Snapshot
	pending       *Input
	bridgeStarted bool
	replayItems   int
	replayPending bool
	bridgeReason  string
}
type contextKey struct{}

func New(transport string) *Observation {
	return &Observation{value: Snapshot{ClientTransport: transport}}
}
func With(ctx context.Context, o *Observation) context.Context {
	return context.WithValue(ctx, contextKey{}, o)
}
func From(ctx context.Context) *Observation {
	if ctx == nil {
		return nil
	}
	o, _ := ctx.Value(contextKey{}).(*Observation)
	return o
}

// FromRequest also supports optional request contexts in existing error logging.
func FromRequest(r *http.Request) *Observation {
	if r == nil {
		return nil
	}
	return From(r.Context())
}
func (o *Observation) Update(edit func(*Snapshot)) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	edit(&o.value)
}
func (o *Observation) Freeze() *Snapshot {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	v := o.value
	return &v
}

func (o *Observation) Receive(size int64, input *Input) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.value.BodyBytes = &size
	o.pending = input
	o.value.Input = nil
}

// Confirm publishes counts only after the existing JSON validation.
func (o *Observation) Confirm(size int64) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.value.BodyBytes != nil && *o.value.BodyBytes == size {
		o.value.Input = o.pending
	}
	o.pending = nil
}

func (o *Observation) BeginTurn(at time.Time) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.value = Snapshot{ClientTransport: "ws", GatewayRequestID: o.value.GatewayRequestID, WSTurn: o.value.WSTurn + 1, ReceivedAt: &at}
	o.pending = nil
	o.bridgeStarted = false
	o.replayPending = false
	o.bridgeReason = ""
}

func (o *Observation) NoteReplay(items int) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.replayItems = items
	o.replayPending = true
}
func (o *Observation) NoteBridge(reason string) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.bridgeReason = reason
}
func (o *Observation) StartBridgeRound() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.bridgeStarted {
		return false
	}
	o.bridgeStarted = true
	return true
}

func (o *Observation) Attempt(transport string, size int64) {
	o.Update(func(v *Snapshot) {
		v.Attempts++
		v.BridgeReason = ""
		if transport == "http" {
			v.BridgeReason = o.bridgeReason
		}
		if o.replayPending {
			v.HistoryReplay = true
			v.ReplayInputItems = o.replayItems
		}
		v.UpstreamTransport = transport
		v.UpstreamEncoding = ""
		v.UpstreamEncodedBytes, v.UpstreamDecodedBytes = 0, 0
		v.UpstreamBodyBytes = nil
		if size >= 0 {
			v.UpstreamBodyBytes = &size
			if v.Attempts == 1 {
				v.AttemptedBodyBytes = &size
			} else if v.AttemptedBodyBytes != nil {
				total := *v.AttemptedBodyBytes + size
				if total >= size {
					v.AttemptedBodyBytes = &total
				} else {
					v.AttemptedBodyBytes = nil
				}
			}
		} else {
			v.AttemptedBodyBytes = nil
		}
	})
}
func IsHTTPResponses(path string) bool {
	switch path {
	case "/v1/responses", "/responses", "/backend-api/codex/responses", "/v1/responses/compact", "/responses/compact", "/backend-api/codex/responses/compact":
		return true
	}
	return false
}

// Encode returns a nullable value for the existing log INSERT.
func Encode(v *Snapshot) any {
	if v == nil {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil || len(raw) > 4096 {
		return nil
	}
	return string(raw)
}
func Decode(raw string) *Snapshot {
	if raw == "" || len(raw) > 4096 {
		return nil
	}
	var v Snapshot
	decoder := json.NewDecoder(strings.NewReader(raw))
	if err := decoder.Decode(&v); err != nil {
		return nil
	}
	if v.ClientTransport != "http" && v.ClientTransport != "ws" {
		return nil
	}
	return &v
}

// RejectedFrame preserves one incoming frame's diagnosis independently of
// a concurrent in-flight turn. It never creates a usage record.
type RejectedFrame struct {
	Cause    error
	Snapshot *Snapshot
}

func (e *RejectedFrame) Error() string { return e.Cause.Error() }
func (e *RejectedFrame) Unwrap() error { return e.Cause }

func (o *Observation) Rejected(size int64, input *Input, err error) error {
	if o == nil || err == nil {
		return err
	}
	snapshot := o.Freeze()
	at := time.Now()
	snapshot = &Snapshot{ClientTransport: "ws", GatewayRequestID: snapshot.GatewayRequestID, BodyBytes: nil, Input: input, FailurePhase: "ws_read", FailureKind: "frame_rejected"}
	if size >= 0 {
		snapshot.ReceivedAt = &at
		snapshot.BodyBytes = &size
	}
	return &RejectedFrame{Cause: err, Snapshot: snapshot}
}

func (o *Observation) UnobservedAttempt() {
	o.Update(func(v *Snapshot) {
		v.UpstreamTransport = ""
		v.UpstreamBodyBytes = nil
		v.UpstreamEncoding = ""
		v.UpstreamEncodedBytes = 0
		v.UpstreamDecodedBytes = 0
	})
}
