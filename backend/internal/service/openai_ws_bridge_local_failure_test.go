//go:build !red_old

package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

// These tests exercise new implementation helpers. The old-code RED tests
// use the existing full bridge entry and remain available under red_old.
func TestOpenAIWSBridgeLocalPrewarmWriteFailureReleasesMemory(t *testing.T) {
	for _, failAt := range []int{1, 2} {
		ctx, budget := newBatch4WSMemoryTestContext(t, 1<<20)
		writeErr := errors.New("fixture client write failed")
		writes := 0
		result, err := completeOpenAIWSHTTPBridgePrewarm(ctx, "gpt-5.1", func([]byte) error {
			writes++
			if writes == failAt {
				return writeErr
			}
			return nil
		})
		require.Nil(t, result)
		require.ErrorIs(t, err, writeErr)
		require.ErrorIs(t, err, ErrOpenAIWSBridgeLocalPrewarm)
		require.Equal(t, failAt, writes)
		require.Zero(t, budget.Snapshot().Used)
	}
}

func TestOpenAIWSBridgeLocalPrewarmBudgetExhaustion(t *testing.T) {
	ctx, budget := newBatch4WSMemoryTestContext(t, 1024)
	writes := 0
	result, err := completeOpenAIWSHTTPBridgePrewarm(ctx, strings.Repeat("m", 4096), func([]byte) error {
		writes++
		return nil
	})
	require.Nil(t, result)
	require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
	require.ErrorIs(t, err, ErrOpenAIWSBridgeLocalPrewarm)
	require.Zero(t, writes)
	require.Zero(t, budget.Snapshot().Used)
}

func TestOpenAIWSBridgeStandaloneContextMemoryExhaustion(t *testing.T) {
	for _, tc := range []struct {
		name, item string
		normalize  func([]byte, ...*wsMaterializer) ([]byte, bool)
	}{
		{"agent", `{"type":"function_call_output","namespace":"agent","name":"terminal_info","output":"` + strings.Repeat("x", 4096) + `"}`, NormalizeCodexUntrustedContext},
		{"automation", `{"type":"function_call_output","namespace":"codex_app","name":"automation_update","output":"<heartbeat><automation_id>fixture</automation_id><current_time_iso>2026-12-21T00:00:00Z</current_time_iso><instructions>` + strings.Repeat("x", 4096) + `</instructions></heartbeat>"}`, NormalizeCodexAutomationBootstrap},
		{"delegation", `{"type":"function_call_output","namespace":"codex_tui","name":"create_thread","output":"<codex_delegation><source_thread_id>t</source_thread_id><input>` + strings.Repeat("x", 4096) + `</input></codex_delegation>"}`, NormalizeCodexDelegationBootstrap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, budget := newBatch4WSMemoryTestContext(t, 1024)
			body := []byte(`{"input":[` + tc.item + `]}`)
			next, owner, err := transformWSBody(ctx, body, func(mem *wsMaterializer) ([]byte, error) {
				out, _ := tc.normalize(body, mem)
				return out, nil
			})
			defer owner.Drop()
			require.ErrorIs(t, err, httputil.ErrRequestBodyMemoryBudget)
			require.Nil(t, next)
			require.Zero(t, budget.Snapshot().Used)
		})
	}
}
