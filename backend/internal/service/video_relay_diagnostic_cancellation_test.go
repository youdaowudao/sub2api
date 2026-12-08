//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Cancels at a deterministic checkpoint without timing or a blocked goroutine.
// Entry and tail checks alone cannot reach the third checkpoint on one line.
type diagnosticNthCancelContext struct {
	context.Context
	calls int
}

func (c *diagnosticNthCancelContext) Err() error {
	c.calls++
	if c.calls >= 3 {
		return context.Canceled
	}
	return nil
}
func TestVideoDiagnosticEncodingStopsInsideLine(t *testing.T) {
	ctx := &diagnosticNthCancelContext{Context: context.Background()}
	result := redactVideoDiagnosticEncoding(ctx, strings.Repeat("https://fixture.test/path ", 1000))
	require.Empty(t, result)
	require.Equal(t, 3, ctx.calls, "cancellation must be observed inside the URL loop, before the tail")
}
func TestVideoDiagnosticContinuationStopsInsideLine(t *testing.T) {
	ctx := &diagnosticNthCancelContext{Context: context.Background()}
	line := strings.Repeat("https://fixture.test/path ", 1000) + strings.Repeat("A", 70)
	mask := videoDiagnosticContinuationLines(ctx, line)
	require.Equal(t, 3, ctx.calls, "the same line's URL loop must stop on cancellation")
	require.Equal(t, []bool{false}, mask)
}

func TestVideoDiagnosticNonstandardStatusRemainsReadable(t *testing.T) {
	svc, store, route := diagnosticVideoFixture(t, 600, "ordinary provider error")
	_, failure := svc.sendGrantedRequest(context.Background(), context.Background(), nil, route, &store.task, func() {}, func(ctx context.Context) (*http.Request, error) {
		return route.request(ctx, http.MethodPost, route.collection.String(), nil)
	})
	require.Nil(t, failure)
	require.Equal(t, 1, store.writes)
	saved := DecodeVideoRelayUpstreamDiagnostic(store.diagnostic)
	require.NotNil(t, saved)
	require.Equal(t, 600, saved.HTTPStatus)
	require.Contains(t, saved.Body, "ordinary provider error")
	var shape map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(store.diagnostic), &shape))
}
func TestVideoDiagnosticNormalizationStopsDuringScan(t *testing.T) {
	ctx := &diagnosticNthCancelContext{Context: context.Background()}
	require.Empty(t, normalizeVideoDiagnosticText(ctx, strings.Repeat("ordinary text", 10000)))
	require.Equal(t, 3, ctx.calls)
}
