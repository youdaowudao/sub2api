//go:build unit

package service

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpsAdminRoutingDiagnosticUsesTrustedSummary(t *testing.T) {
	// The requested model is not a source of diagnostic data.
	err := noAvailableOpenAISelectionError("synthetic (pool=999, filtered: runtime_blocked=999)", false, "pool=9, filtered: model_not_supported=7 runtime_blocked=2")
	d := DecodeOpsAdminDiagnostic(OpsAdminRoutingDiagnostic(err))
	require.NotNil(t, d)
	require.EqualValues(t, 9, *d.Pool)
	require.EqualValues(t, 7, d.Filtered["model_not_supported"])
	require.EqualValues(t, 2, d.Filtered["runtime_blocked"])
	require.False(t, d.Partial)
	empty := DecodeOpsAdminDiagnostic(OpsAdminRoutingDiagnostic(noAvailableOpenAISelectionError("m", false, "pool=0")))
	require.NotNil(t, empty)
	require.Zero(t, *empty.Pool)
	require.Empty(t, OpsAdminRoutingDiagnostic(errors.New("no available OpenAI accounts (pool=99)")))
	require.Empty(t, OpsAdminRoutingDiagnostic(noAvailableOpenAISelectionError("m", true, "pool=1")))
}

func TestOpsAdminDiagnosticBoundsAndRejectsRawValues(t *testing.T) {
	var entries []string
	for _, reason := range opsAdminFilterReasons {
		entries = append(entries, reason+"=99999999")
	}
	err := noAvailableOpenAISelectionError("m", false, "pool=99999999, filtered: "+strings.Join(entries, " ")+" unknown_reason=1")
	raw := OpsAdminRoutingDiagnostic(err)
	require.LessOrEqual(t, len(raw), OpsAdminDiagnosticMaxBytes)
	d := DecodeOpsAdminDiagnostic(raw)
	require.NotNil(t, d)
	require.True(t, d.Partial)
	require.NotContains(t, raw, "unknown_reason")
	require.Empty(t, NormalizeOpsAdminDiagnostic(strings.Repeat("x", 257)))
	require.Empty(t, NormalizeOpsAdminDiagnostic(`{"kind":"stream_eof","secret":"synthetic"}`))
	require.Empty(t, NormalizeOpsAdminDiagnostic(`{"kind":"routing_selection","pool":1,"filtered":{"untrusted":1}}`))
	require.Empty(t, NormalizeOpsAdminDiagnostic(raw+"{}"))
}

func TestOpsAdminForwardDiagnosticUsesOnlyKnownReasons(t *testing.T) {
	for _, tc := range []struct {
		err  error
		kind string
	}{
		{errors.New("stream usage incomplete: missing terminal event"), "stream_missing_terminal"},
		{fmt.Errorf("read: %w", io.ErrUnexpectedEOF), "stream_eof"},
		{fmt.Errorf("read synthetic address: %w", syscall.ECONNRESET), "stream_reset"},
	} {
		diagnostic := OpsAdminForwardDiagnostic(tc.err)
		require.NotNil(t, DecodeOpsAdminDiagnostic(diagnostic))
		require.Equal(t, tc.kind, DecodeOpsAdminDiagnostic(diagnostic).Kind)
		require.NotContains(t, diagnostic, "address")
	}
	require.Empty(t, OpsAdminForwardDiagnostic(errors.New("other upstream failure")))
}
