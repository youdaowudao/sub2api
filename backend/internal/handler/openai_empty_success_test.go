//go:build unit

package handler

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesConfirmedEmptySuccessStopsWithoutReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name    string
		started bool
	}{
		{"json_failure", false},
		{"after_queue_heartbeat", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupOpsErrorLogTestQueue(t, 2)
			t.Cleanup(func() { resetOpsErrorLoggerStateForTest(t) })
			accounts := solToolsTestAccounts(true, true)
			for i := range accounts {
				accounts[i].Extra["openai_passthrough"] = true
			}
			upstream := newAstraProCapturedUpstream(&http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}, "X-Request-Id": {"empty-rid"}},
				Body:       io.NopCloser(strings.NewReader("data: [DONE]\n\n")),
			})
			h, repo := newSolToolsFailoverHandler(t, accounts, upstream)
			pool := service.NewUsageRecordWorkerPoolWithOptions(service.UsageRecordWorkerPoolOptions{WorkerCount: 1, QueueSize: 4})
			t.Cleanup(pool.Stop)
			h.usageRecordWorkerPool = pool
			template, rec := newAstraProFailoverContext(t, `{"model":"public-alias","input":"hello","stream":true}`)
			ops := service.NewOpsService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(OpsErrorLoggerMiddleware(ops))
			router.POST("/v1/responses", func(c *gin.Context) {
				for key, value := range template.Keys {
					c.Set(key, value)
				}
				if tc.started {
					wire := ": keepalive\n\n"
					_, err := c.Writer.WriteString(wire)
					require.NoError(t, err)
					c.Writer.Flush()
					c.Set(service.GatewayStreamHeartbeatBytesKey, len(wire))
				}
				h.Responses(c)
				raw, ok := c.Get(service.OpsUpstreamErrorsKey)
				require.True(t, ok, "new failure must record one real upstream event")
				events, ok := raw.([]*service.OpsUpstreamErrorEvent)
				require.True(t, ok)
				require.Len(t, events, 1)
				require.Equal(t, "stream_failed", events[0].Kind)
				require.Equal(t, "openai_responses_empty_success", events[0].Reason)
				require.Equal(t, http.StatusOK, events[0].UpstreamStatusCode)
				require.Equal(t, "empty-rid", events[0].UpstreamRequestID)
				if tc.started {
					mark, ok := service.GetOpsStreamError(c)
					require.True(t, ok)
					require.True(t, mark.CountTowardsSLA)
					require.Equal(t, http.StatusBadGateway, mark.IntendedStatus)
				}
			})
			router.ServeHTTP(rec, template.Request)
			_, ids, _ := upstream.snapshot()
			require.Len(t, ids, 1, "the new failure must never transparently replay")
			require.Equal(t, 1, repo.selectorCalls())
			require.Zero(t, pool.Stats().SubmittedTasks, "failed attempt must not submit normal usage")
			require.Zero(t, pool.Stats().SyncFallbackTasks)
			require.NotContains(t, rec.Body.String(), "[DONE]")
			require.Contains(t, rec.Body.String(), "上游未返回有效内容或用量")
			if tc.started {
				require.Equal(t, http.StatusOK, rec.Code)
				require.Contains(t, rec.Body.String(), "event: response.failed")
			} else {
				require.Equal(t, http.StatusBadGateway, rec.Code)
			}
			require.Equal(t, int64(1), OpsErrorLogQueueLength(), "one logical failed request, not a recovered row")
			job := <-opsErrorLogQueue
			require.Equal(t, http.StatusBadGateway, job.entry.StatusCode)
			require.NotContains(t, job.entry.ErrorMessage, "Recovered upstream error")
			require.NotNil(t, job.entry.UpstreamErrorsJSON)
			queuedEvents, err := service.ParseOpsUpstreamErrors(*job.entry.UpstreamErrorsJSON)
			require.NoError(t, err)
			require.Len(t, queuedEvents, 1)
			require.Equal(t, "stream_failed", queuedEvents[0].Kind)
			require.Equal(t, "openai_responses_empty_success", queuedEvents[0].Reason)
			require.Equal(t, http.StatusOK, queuedEvents[0].UpstreamStatusCode)
			require.Equal(t, "empty-rid", queuedEvents[0].UpstreamRequestID)
		})
	}
}

func TestResponsesLegacyEmptyCompletedStillSwitchesAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	accounts := solToolsTestAccounts(true, true)
	for i := range accounts {
		accounts[i].Extra["openai_passthrough"] = true
	}
	sse := func(body string) *http.Response {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}
	}
	upstream := newAstraProCapturedUpstream(
		sse("data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"),
		sse("data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n"),
	)
	h, repo := newSolToolsFailoverHandler(t, accounts, upstream)
	c, rec := newAstraProFailoverContext(t, `{"model":"public-alias","input":"hello","stream":true}`)
	h.Responses(c)
	_, ids, _ := upstream.snapshot()
	require.Len(t, ids, 2)
	require.NotEqual(t, ids[0], ids[1])
	require.Equal(t, 2, repo.selectorCalls())
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), "ok")
	require.NotContains(t, rec.Body.String(), "response.failed")
}
