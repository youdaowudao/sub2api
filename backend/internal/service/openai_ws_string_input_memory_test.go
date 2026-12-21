//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type stringInputBudgetCaptureConn struct {
	openAIWSCaptureConn
	budget      *pkghttputil.BodyMemoryBudget
	usedAtWrite int64
}

func (c *stringInputBudgetCaptureConn) WriteJSON(ctx context.Context, value any) error {
	c.usedAtWrite = c.budget.Snapshot().Used
	return c.openAIWSCaptureConn.WriteJSON(ctx, value)
}

func TestWriteOpenAIWSIngressPayloadStringInputMemory(t *testing.T) {
	const budgetLimit = 1 << 20
	payload := []byte(`{"type":"response.create","input":"original\ntext"}`)
	for _, tt := range []struct {
		name   string
		codex  bool
		closed bool
	}{
		{name: "converted", codex: true},
		{name: "non-Codex"},
		{name: "write failure", codex: true, closed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudget(budgetLimit)
			ctx, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer done()
			ctx, wsDone, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 16)
			require.NoError(t, err)
			defer wsDone()
			initialUsed := budget.Snapshot().Used

			// Calculate the expected independently-owned final copy plus encoder
			// reservation using the same existing accounting primitives.
			wirePayload := payload
			var owner *pkghttputil.WSBodyMemoryOwner
			if tt.codex {
				wirePayload, owner, err = transformWSBody(ctx, payload, func(mem *wsMaterializer) ([]byte, error) {
					out, _, err := normalizeOpenAIWSCodexStringInput(payload, mem)
					return out, err
				})
				require.NoError(t, err)
				require.NotNil(t, owner)
				require.Equal(t, "original\ntext", gjson.GetBytes(wirePayload, "input.0.content").String())
				require.Greater(t, budget.Snapshot().Used, initialUsed)
			}
			_, releaseEncoder, err := reserveWSJSONEncodingWork(ctx, json.RawMessage(wirePayload), true)
			require.NoError(t, err)
			expectedUsed := budget.Snapshot().Used
			releaseEncoder()
			owner.Drop()
			require.Equal(t, initialUsed, budget.Snapshot().Used)

			capture := &stringInputBudgetCaptureConn{budget: budget}
			capture.closed = tt.closed
			lease := &openAIWSConnLease{conn: newOpenAIWSConn("string-input-budget", 1, capture, nil)}
			err = writeOpenAIWSIngressPayload(ctx, lease, payload, tt.codex, time.Second)
			if tt.closed {
				require.Error(t, err)
				require.Empty(t, capture.writes)
			} else {
				require.NoError(t, err)
				require.Len(t, capture.writes, 1)
				if tt.codex {
					require.Equal(t, []any{map[string]any{"type": "message", "role": "user", "content": "original\ntext"}}, capture.writes[0]["input"])
				} else {
					require.Equal(t, "original\ntext", capture.writes[0]["input"])
				}
			}
			require.Equal(t, expectedUsed, capture.usedAtWrite, "wire copy and its encoder must be reserved until write returns")
			require.Equal(t, initialUsed, budget.Snapshot().Used, "temporary wire copy and encoder must both be returned")
			require.Equal(t, gjson.String, gjson.GetBytes(payload, "input").Type)
			require.Equal(t, "original\ntext", gjson.GetBytes(payload, "input").String())
		})
	}
}

func TestWriteOpenAIWSIngressPayloadStringInputBudgetRejectedBeforeWrite(t *testing.T) {
	for _, tt := range []struct {
		name           string
		limit          int64
		payload        []byte
		conversionFits bool
	}{
		{name: "escaped string decoding", limit: 1024, payload: []byte(`{"input":"escape\nme"}`)},
		{name: "final wire encoding", limit: 100 << 10, payload: []byte(`{"input":"hello","padding":"` + strings.Repeat("x", 32<<10) + `"}`), conversionFits: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			budget := pkghttputil.NewBodyMemoryBudget(tt.limit)
			ctx, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
			defer done()
			ctx, wsDone, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 16)
			require.NoError(t, err)
			defer wsDone()
			initialUsed := budget.Snapshot().Used
			if tt.conversionFits {
				// Isolate final encoding from the earlier successful conversion.
				converted, owner, err := transformWSBody(ctx, tt.payload, func(mem *wsMaterializer) ([]byte, error) {
					out, _, err := normalizeOpenAIWSCodexStringInput(tt.payload, mem)
					return out, err
				})
				require.NoError(t, err)
				_, _, err = reserveWSJSONEncodingWork(ctx, json.RawMessage(converted), true)
				require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
				owner.Drop()
				require.Equal(t, initialUsed, budget.Snapshot().Used)
			}
			capture := &stringInputBudgetCaptureConn{budget: budget}
			lease := &openAIWSConnLease{conn: newOpenAIWSConn("string-input-rejected", 1, capture, nil)}
			err = writeOpenAIWSIngressPayload(ctx, lease, tt.payload, true, time.Second)
			require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
			require.Zero(t, capture.usedAtWrite)
			require.Empty(t, capture.writes)
			require.Equal(t, initialUsed, budget.Snapshot().Used)
			require.Equal(t, gjson.String, gjson.GetBytes(tt.payload, "input").Type)
		})
	}
}

func TestWSOAuthPromptCacheBreakpointMemory(t *testing.T) {
	body := []byte(`{"model":"gpt-5.4","input":[{"type":"message","role":"user","prompt_cache_breakpoint":true,"content":[{"type":"input_text","text":"hello","prompt_cache_breakpoint":true,"vendor_extension":{"keep":true}}]}],"vendor_field":{"keep":true}}`)
	budget := pkghttputil.NewBodyMemoryBudget(1 << 20)
	ctx, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer done()
	ctx, wsDone, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 16)
	require.NoError(t, err)
	defer wsDone()
	initialUsed := budget.Snapshot().Used
	out, owner, err := transformWSBody(ctx, body, func(mem *wsMaterializer) ([]byte, error) {
		next, _, err := normalizeOpenAIOAuthResponsesCompatibilityBody(body, mem)
		return next, err
	})
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.Equal(t, initialUsed+int64(len(out)), budget.Snapshot().Used)
	require.False(t, gjson.GetBytes(out, "input.0.prompt_cache_breakpoint").Exists())
	require.False(t, gjson.GetBytes(out, "input.0.content.0.prompt_cache_breakpoint").Exists())
	require.True(t, gjson.GetBytes(out, "input.0.content.0.vendor_extension.keep").Bool())
	require.True(t, gjson.GetBytes(out, "vendor_field.keep").Bool())
	require.True(t, gjson.GetBytes(body, "input.0.prompt_cache_breakpoint").Bool())
	owner.Drop()
	require.Equal(t, initialUsed, budget.Snapshot().Used)

	// Constrain the remaining capacity so the nested edits cannot all be
	// materialized. Any intermediate reservations must be returned on failure.
	headroom := int64(len(body))
	snapshot := budget.Snapshot()
	filler, err := pkghttputil.ReserveWSBodyMemoryOwner(ctx, snapshot.WSLimit-snapshot.WSUsed-headroom)
	require.NoError(t, err)
	defer filler.Drop()
	beforeFailure := budget.Snapshot().Used
	rejected, rejectedOwner, err := transformWSBody(ctx, body, func(mem *wsMaterializer) ([]byte, error) {
		next, _, err := normalizeOpenAIOAuthResponsesCompatibilityBody(body, mem)
		return next, err
	})
	require.ErrorIs(t, err, pkghttputil.ErrRequestBodyMemoryBudget)
	require.Nil(t, rejected)
	require.Nil(t, rejectedOwner)
	require.Equal(t, beforeFailure, budget.Snapshot().Used)
	require.True(t, gjson.GetBytes(body, "input.0.prompt_cache_breakpoint").Bool())
}
