//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestWSReplayCollectorCompletenessUsesOwnedOutputs(t *testing.T) {
	for _, memory := range []bool{false, true} {
		for _, all := range []bool{false, true} {
			t.Run(fmt.Sprintf("memory=%t/all=%t", memory, all), func(t *testing.T) {
				ctx := context.Background()
				budget := pkghttputil.NewBodyMemoryBudget(4 << 20)
				if memory {
					ctx, budget = newBatch4WSMemoryTestContext(t, 4<<20)
				}
				collector := newWSReplayCollector(ctx)
				collector.AddEvent("response.completed", []byte(`{"response":{"output":[{"id":"msg_a","type":"message","role":"assistant","content":[{"type":"output_text","text":"answer"}]}]}}`))
				result := &OpenAIForwardResult{}
				collector.attachResult(result, all, true)
				require.Equal(t, all, result.wsReplayOutputsComplete)
				if all {
					require.Len(t, result.wsReplayInput, 1)
				}
				result.releaseWSReplayMemory()
				collector.release()
				if memory {
					require.Zero(t, budget.Snapshot().WSUsed)
				}
			})
		}
	}
}

func TestOpenAIWSWindowIdentityOwnsRetainedValue(t *testing.T) {
	ctx, budget := newBatch4WSMemoryTestContext(t, 64<<20)
	embedded, err := json.Marshal(map[string]string{"window_id": strings.Repeat("prior-window", 2048)})
	require.NoError(t, err)
	first, err := json.Marshal(map[string]any{"client_metadata": map[string]string{"x-codex-turn-metadata": string(embedded)}})
	require.NoError(t, err)
	value, owner, err := readOpenAIWSWindowID(ctx, first)
	require.NoError(t, err)
	require.Equal(t, openAIWSPayloadCodexWindowID(first), value)
	require.Positive(t, budget.Snapshot().WSUsed)
	retained := owner.Hold()
	owner.Drop()
	require.Positive(t, budget.Snapshot().WSUsed, "previous window remains charged while retained")
	second := []byte(`{"client_metadata":{"x-codex-window-id":"next-window","x-codex-turn-metadata":"{\"window_id\":\"ignored\"}"}}`)
	next, nextOwner, err := readOpenAIWSWindowID(ctx, second)
	require.NoError(t, err)
	require.Equal(t, "next-window", next, "direct ID retains official precedence")
	require.Equal(t, openAIWSPayloadCodexWindowID(second), next)
	_, boundary, err := normalizeOpenAIWSContextWindowBoundaryWithID(second, value, next)
	require.NoError(t, err)
	require.True(t, boundary.Changed)
	retained.Drop()
	require.Positive(t, budget.Snapshot().WSUsed, "current window still owns its storage")
	nextOwner.Drop()
	require.Zero(t, budget.Snapshot().Used)
	require.Zero(t, budget.Snapshot().WSUsed)
}

func TestOpenAIWSRejectedFieldHashDoesNotRetainReleasedBody(t *testing.T) {
	ctx, budget := newBatch4WSMemoryTestContext(t, 1<<20)
	body, owner, err := pkghttputil.CloneWSBody(ctx, []byte(`{"model":"gpt-5.1","input":"before rewrite"}`))
	require.NoError(t, err)
	state := newOpenAIWSRejectedFieldRetryState(ctx, body)
	require.Nil(t, state.initialBody, "the loop guard must not keep bytes after their owner can be released")
	owner.Drop()
	require.Zero(t, budget.Snapshot().WSUsed)
	require.False(t, state.Allow(body), "initial body hash must still prevent a retry loop")
	require.True(t, state.Allow([]byte(`{"model":"gpt-5.1","input":"after rewrite"}`)))
}

func TestOpenAIWSReplayToolContextReadsOnlyNeededNamesWithinBudget(t *testing.T) {
	ctx, budget := newBatch4WSMemoryTestContext(t, 128<<10)
	huge := strings.Repeat(`\u0078`, 64<<10)
	call := json.RawMessage(`{"type":"function_call","call_id":"call_1","name":"exec"}`)
	paired := json.RawMessage(`{"type":"function_call_output","call_id":"call_1","name":"` + huge + `","output":"ok"}`)
	mem := newWSMaterializer(ctx)
	require.True(t, openAIWSRawItemsHaveToolCallContextForOutputs([]json.RawMessage{call, paired}, mem))
	require.NoError(t, mem.err, "a paired output does not need to decode its name")
	mem.close()
	body := []byte(`{"input":[` + string(call) + `,` + string(paired) + `]}`)
	coverage, err := AnalyzeWSBodyToolCoverage(ctx, body)
	require.NoError(t, err, "real coverage scan must not decode an irrelevant name")
	require.True(t, coverage.ContextCoversAllCallIDs)
	mem = newWSMaterializer(ctx)
	require.True(t, openAIWSRawPayloadHasToolCallOutput(body, mem))
	require.NoError(t, mem.err)
	mem.close()
	mem = newWSMaterializer(ctx)
	require.True(t, openAIWSRawPayloadHasToolCallOutput([]byte(`{"input":`+string(paired)+`}`), mem))
	require.NoError(t, mem.err)
	mem.close()
	standalone := json.RawMessage(`{"type":"function_call_output","name":"` + huge + `","output":"ok"}`)
	mem = newWSMaterializer(ctx)
	require.False(t, openAIWSRawItemsHaveToolCallContextForOutputs([]json.RawMessage{standalone}, mem))
	require.ErrorIs(t, mem.err, pkghttputil.ErrRequestBodyMemoryBudget, "needed standalone name must use budgeted materialization")
	mem.close()
	require.Zero(t, budget.Snapshot().WSUsed)
}

// Unit components run after a real bounded first read has consumed its credit.
// Object releases return to this zero baseline; cleanup separately ends the session.
func newBatch4WSMemoryTestContext(t *testing.T, limit int64) (context.Context, *pkghttputil.BodyMemoryBudget) {
	t.Helper()
	budget := pkghttputil.NewBodyMemoryBudget(limit)
	ctx, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	ctx, release, err := pkghttputil.BeginWSRequestBodyMemory(ctx, 64)
	require.NoError(t, err)
	t.Cleanup(func() {
		release()
		done()
		require.Zero(t, budget.Snapshot().Used)
		require.Zero(t, budget.Snapshot().WSUsed)
	})
	_, owner, err := pkghttputil.ReadWSBody(ctx, strings.NewReader(`{}`), 64)
	require.NoError(t, err)
	owner.Drop()
	require.Zero(t, budget.Snapshot().Used)
	return ctx, budget
}

func TestOpenAIWSToolScansPreserveStandaloneWhitespaceCallID(t *testing.T) {
	ctx, budget := newBatch4WSMemoryTestContext(t, 128<<10)
	item := json.RawMessage(`{"type":"function_call_output","call_id":" ","name":"create_thread","output":"task"}`)
	body := []byte(`{"input":[` + string(item) + `]}`)
	coverage, err := AnalyzeWSBodyToolCoverage(ctx, body)
	require.NoError(t, err)
	require.False(t, coverage.HasFunctionCallOutput)
	mem := newWSMaterializer(ctx)
	require.False(t, openAIWSRawItemsHasFunctionCallOutput([]json.RawMessage{item}, mem))
	require.False(t, openAIWSRawPayloadHasToolCallOutput(body, mem))
	require.NoError(t, mem.err)
	mem.close()
	require.Zero(t, budget.Snapshot().WSUsed)
}

func TestOpenAIWSToolScansSkipNamesForNonStandaloneOutputTypes(t *testing.T) {
	for _, typ := range []string{"custom_tool_call_output", "tool_search_output", "mcp_tool_call_output"} {
		t.Run(typ, func(t *testing.T) {
			ctx, budget := newBatch4WSMemoryTestContext(t, 128<<10)
			item := json.RawMessage(`{"type":"` + typ + `","name":"` + strings.Repeat(`\u0078`, 64<<10) + `","output":"ok"}`)
			body := []byte(`{"input":[` + string(item) + `]}`)
			coverage, err := AnalyzeWSBodyToolCoverage(ctx, body)
			require.NoError(t, err)
			require.True(t, coverage.HasFunctionCallOutput)
			require.False(t, coverage.ContextCoversAllCallIDs)
			mem := newWSMaterializer(ctx)
			require.True(t, openAIWSRawItemsHasFunctionCallOutput([]json.RawMessage{item}, mem))
			require.False(t, openAIWSRawItemsHaveToolCallContextForOutputs([]json.RawMessage{item}, mem))
			require.True(t, openAIWSRawPayloadHasToolCallOutput(body, mem))
			require.NoError(t, mem.err, "name is irrelevant for this output type")
			mem.close()
			require.Zero(t, budget.Snapshot().WSUsed)
		})
	}
}

func TestOpenAIWSOutputPresenceDoesNotDecodeIrrelevantCallID(t *testing.T) {
	for _, typ := range []string{"custom_tool_call_output", "tool_search_output", "mcp_tool_call_output"} {
		t.Run(typ, func(t *testing.T) {
			ctx, budget := newBatch4WSMemoryTestContext(t, 128<<10)
			item := json.RawMessage(`{"type":"` + typ + `","call_id":"` + strings.Repeat(`\u0078`, 64<<10) + `","name":"ignored","output":"ok"}`)
			mem := newWSMaterializer(ctx)
			require.True(t, openAIWSRawItemsHasFunctionCallOutput([]json.RawMessage{item}, mem))
			require.True(t, openAIWSRawPayloadHasToolCallOutput([]byte(`{"input":[`+string(item)+`]}`), mem))
			require.True(t, openAIWSRawPayloadHasToolCallOutput([]byte(`{"input":`+string(item)+`}`), mem))
			require.NoError(t, mem.err, "output presence depends only on this type, not its call_id")
			mem.close()
			require.Zero(t, budget.Snapshot().WSUsed)
		})
	}
}
