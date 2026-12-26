//go:build unit

package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"testing"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/stretchr/testify/require"
)

func gzipProbeJSON(t *testing.T, body []byte) []byte {
	t.Helper()
	var wire bytes.Buffer
	w := gzip.NewWriter(&wire)
	_, err := w.Write(body)
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return wire.Bytes()
}

func TestGroupProbeGzipReplayPreservesWireAndAttempts(t *testing.T) {
	// Supply real wire bytes independently of the upstream version's builder:
	// the pre-merge builder always emitted plain JSON.
	body := []byte(`{"model":"gemini-2.5-flash","request":{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}}`)
	wire := gzipProbeJSON(t, body)
	trace := NewGroupProbeTrace(&Group{ID: 1}, "retry", nil)
	ctx := WithGroupProbeTrace(context.Background(), trace)
	budget := pkghttputil.NewBodyMemoryBudget(1 << 20)
	ctx, release := pkghttputil.WithRequestBodyMemoryBudget(ctx, budget)
	defer release()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1internal:streamGenerateContent?alt=sse", bytes.NewReader(wire))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "gzip")
	trace.BeginForward(&Account{ID: 7, Platform: PlatformAntigravity})
	for _, action := range []string{"first", "transport_retry"} {
		finish, err := BeginGroupProbeHTTPAttempt(req, action)
		require.NoError(t, err)
		require.Equal(t, "gzip", req.Header.Get("Content-Encoding"))
		require.Equal(t, int64(len(wire)), req.ContentLength)
		require.Zero(t, budget.Snapshot().Used)
		finish(&http.Response{StatusCode: http.StatusBadGateway}, nil)
	}
	rows, _ := trace.Snapshot()
	require.Len(t, rows, 2)
	for i, row := range rows {
		require.Equal(t, i+1, row.Sequence)
		require.Equal(t, int64(7), row.AccountID)
		require.Equal(t, "gemini-2.5-flash", row.UpstreamModel)
	}
	require.Equal(t, "transport_retry", rows[1].Action)
	retry, err := req.GetBody()
	require.NoError(t, err)
	for _, src := range []io.ReadCloser{req.Body, retry} {
		got, err := io.ReadAll(src)
		require.NoError(t, src.Close())
		require.NoError(t, err)
		require.Equal(t, wire, got)
	}
}

func TestGroupProbeReplayDispatchLimits(t *testing.T) {
	const limit = 128 << 10
	model := []byte(`{"model":"gemini-2.5-flash"}`)
	atLimit := append(bytes.Clone(model), bytes.Repeat([]byte(" "), limit-len(model))...)
	overLimit := append(bytes.Clone(atLimit), ' ')
	wire := gzipProbeJSON(t, model)
	var stored bytes.Buffer
	plainMember, err := gzip.NewWriterLevel(&stored, gzip.NoCompression)
	require.NoError(t, err)
	_, err = plainMember.Write(atLimit)
	require.NoError(t, err)
	require.NoError(t, plainMember.Close())
	require.Greater(t, stored.Len(), limit)
	corrupt := bytes.Clone(wire)
	corrupt[len(corrupt)-8] ^= 1
	for _, tc := range []struct {
		name     string
		encoding string
		body     []byte
		allow    bool
	}{
		{"plain at cap", "", atLimit, true},
		{"gzip at decoded cap", "GZip", gzipProbeJSON(t, atLimit), true},
		{"oversized wire", "", overLimit, false},
		{"oversized gzip wire with legal JSON size", "gzip", stored.Bytes(), false},
		{"oversized decoded", "gzip", gzipProbeJSON(t, overLimit), false},
		{"bad checksum", "gzip", corrupt, false},
		{"truncated", "gzip", wire[:len(wire)-1], false},
		{"trailing", "gzip", append(bytes.Clone(wire), 0), false},
		{"another member", "gzip", append(bytes.Clone(wire), gzipProbeJSON(t, nil)...), false},
		{"stacked", "gzip, gzip", wire, false},
		{"double gzip", "gzip", gzipProbeJSON(t, wire), false},
		{"unknown", "br", model, false},
		{"malformed JSON", "gzip", gzipProbeJSON(t, []byte("{")), false},
		{"mapped image", "gzip", gzipProbeJSON(t, []byte(`{"model":"gpt-image-1"}`)), false},
		{"image intent", "gzip", gzipProbeJSON(t, []byte(`{"model":"gemini-2.5-flash","generationConfig":{"responseModalities":["IMAGE"]}}`)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trace := NewGroupProbeTrace(&Group{ID: 1}, "bounds", nil)
			trace.BeginForward(&Account{ID: 9, Platform: PlatformAntigravity})
			ctx := WithGroupProbeTrace(context.Background(), trace)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1internal:streamGenerateContent", bytes.NewReader(tc.body))
			require.NoError(t, err)
			req.ContentLength = -1 // No declared size to shortcut the actual byte limits.
			if tc.encoding != "" {
				req.Header.Set("Content-Encoding", tc.encoding)
			}
			finish, err := BeginGroupProbeHTTPAttempt(req, "")
			if tc.allow {
				require.NoError(t, err)
				finish(&http.Response{StatusCode: http.StatusOK}, nil)
				rows, _ := trace.Snapshot()
				require.Len(t, rows, 1)
				require.Equal(t, "gemini-2.5-flash", rows[0].UpstreamModel)
				return
			}
			require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
			require.Nil(t, finish)
			rows, _ := trace.Snapshot()
			require.Empty(t, rows)
			require.NotEmpty(t, trace.BlockedReason())
		})
	}
}

func TestGroupProbeReplayBudgetAndNonProbeBypass(t *testing.T) {
	wire := gzipProbeJSON(t, []byte(`{"model":"gemini-2.5-flash"}`))
	budget := pkghttputil.NewBodyMemoryBudget(int64(len(wire) + 1))
	ctx, release := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer release()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/v1internal:streamGenerateContent", bytes.NewReader(wire))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", "gzip")
	replay := req.GetBody
	copies := 0
	req.GetBody = func() (io.ReadCloser, error) {
		copies++
		return replay()
	}
	finish, err := BeginGroupProbeHTTPAttempt(req, "")
	require.NoError(t, err)
	finish(&http.Response{StatusCode: http.StatusOK}, nil)
	require.Zero(t, copies)
	trace := NewGroupProbeTrace(&Group{ID: 1}, "budget", nil)
	trace.BeginForward(&Account{ID: 7, Platform: PlatformAntigravity})
	_, err = BeginGroupProbeHTTPAttempt(req.WithContext(WithGroupProbeTrace(ctx, trace)), "")
	require.ErrorIs(t, err, ErrGroupProbeLocalGuard)
	require.Equal(t, 1, copies)
	require.Zero(t, budget.Snapshot().Used)
	rows, _ := trace.Snapshot()
	require.Empty(t, rows)
}
