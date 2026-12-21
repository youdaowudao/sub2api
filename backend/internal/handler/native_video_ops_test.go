//go:build unit && !red_old

package handler

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGrokVideoFailureLookupPreservesBoundAccountAndSubmitIdentity(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false)
	setupOpsErrorLogTestQueue(t, 8)
	h.opsService = service.NewOpsService(&ingressRejectOpsRepo{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ctx := context.Background()
	require.NoError(t, h.gatewayService.StoreGrokVideoPendingBilling(ctx, "task", 10, 20, service.GrokVideoPendingBilling{Model: "fixture-requested", UpstreamModel: "fixture-upstream", OpsGroupID: 24, OpsAccountID: 1, OpsKind: "grok_video", SubmitRequestID: "fixture-original", SubmitUpstreamRequestID: "fixture-submit-provider", SubmitPath: "/v1/videos/generations"}))
	state := "pending"
	upstream.call = func(_ *http.Request, _ int64) (*http.Response, error) {
		return &http.Response{StatusCode: 202, Header: http.Header{"X-Request-Id": []string{"fixture-observed"}, "Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"request_id":"task","status":"` + state + `","error":{"message":"provider timeout"}}`))}, nil
	}
	c, w := grokMediaSlotContext(ctx, false)
	h.GrokVideoStatus(c)
	require.Equal(t, 202, w.Code)
	require.Zero(t, bindings.pendingReads)
	require.Empty(t, opsErrorLogQueue)
	state = "failed"
	var dedupeKey string
	for range 2 {
		c, w = grokMediaSlotContext(ctx, false)
		h.GrokVideoStatus(c)
		require.Equal(t, 202, w.Code)
		slots.assertReleased(t)
		select {
		case log := <-opsErrorLogQueue:
			require.Equal(t, "fixture-original", log.entry.RequestID)
			require.Equal(t, "fixture-upstream", log.entry.UpstreamModel)
			require.EqualValues(t, 1, *log.entry.AccountID)
			require.Equal(t, 202, *log.entry.UpstreamStatusCode)
			if dedupeKey != "" {
				require.Equal(t, dedupeKey, log.entry.AsyncTask.DedupeKey)
			}
			dedupeKey = log.entry.AsyncTask.DedupeKey
		case <-time.After(time.Second):
			t.Fatal("missing native video failure")
		}
	}
	require.Equal(t, 2, bindings.pendingReads)
	require.Equal(t, 3, upstream.calls)
	require.Zero(t, bindings.writes)
}
