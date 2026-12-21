//go:build unit && !red_old

package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestRunningRequestsObservedOnRealHTTPAndBridgeTurns(t *testing.T) {
	h, _, upstream, router, cleanup := newGrokCredentialFailoverHandler(t, "revoked", true)
	defer cleanup()
	tracker := h.concurrencyHelper.concurrencyService.RunningTracker()
	snapshots := make(chan service.RunningSnapshot, 4)
	upstream.onRequest = func(_ *http.Request, _ int64) { snapshots <- tracker.Snapshot() }
	request := func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(w, r.WithContext(service.WithRunningTracker(r.Context(), tracker)))
	}
	check := func(kind string) {
		t.Helper()
		select {
		case snapshot := <-snapshots:
			require.True(t, snapshot.Available)
			require.Len(t, snapshot.Rows, 1)
			row := snapshot.Rows[0]
			require.Equal(t, kind, row.Kind)
			require.EqualValues(t, 802, row.AccountID)
			require.EqualValues(t, 903, row.UserID)
			require.EqualValues(t, 902, row.APIKeyID)
			require.NotNil(t, row.GroupID)
			require.EqualValues(t, 901, *row.GroupID)
			require.Equal(t, "grok", row.RequestedModel)
			require.NotEmpty(t, row.UpstreamModel)
		case <-time.After(5 * time.Second):
			t.Fatal("actual upstream did not observe an execution")
		}
	}
	for _, tc := range []struct{ path, body string }{
		{"/openai/v1/responses", `{"model":"grok","input":"hello","stream":false}`},
		{"/openai/v1/messages", `{"model":"grok","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`},
		{"/openai/v1/chat/completions", `{"model":"grok","messages":[{"role":"user","content":"hello"}],"stream":false}`},
		{"/openai/v1/chat/completions", `{"model":"grok","messages":[{"role":"user","content":"hello"}],"stop":["END"],"stream":false}`},
	} {
		req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		request(recorder, req)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		check(service.RunningRequest)
		require.Empty(t, tracker.Snapshot().Rows)
	}

	server := httptest.NewServer(http.HandlerFunc(request))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/openai/v1/responses", nil)
	require.NoError(t, err)
	defer conn.CloseNow()
	for i := 0; i < 2; i++ {
		require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"grok","input":"hello","stream":false}`)))
		_, payload, err := conn.Read(ctx)
		require.NoError(t, err)
		require.Contains(t, string(payload), "resp_healthy")
		check(service.RunningWSTurn)
		require.Eventually(t, func() bool { return len(tracker.Snapshot().Rows) == 0 }, 2*time.Second, 10*time.Millisecond)
	}
}

func TestRunningRequestsObserveNativePassthroughAndRetriedBridgeTurns(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		retry int
		same  bool
	}{
		{service.OpenAIWSIngressModeCtxPool, 0, false},
		{service.OpenAIWSIngressModePassthrough, 0, false},
		{service.OpenAIWSIngressModeHTTPBridge, 2, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			repo := newWSGroupPricingAPIKeyRepoStub(1)
			repo.apiKey.User.Balance = 100
			repo.apiKey.User.RPMLimit = 100
			repo.group.RPMLimit = 100
			svc := newWSGroupPricingAPIKeyService(repo)
			billing := &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
			var mu sync.Mutex
			var observed []service.RunningSnapshot
			var actual []string
			var tracker *service.RunningRequestTracker
			got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
				firstPayload:       wsGroupPricingFirst,
				secondPayload:      `{"type":"response.create","model":"gpt-5.6-terra","input":[{"role":"user","content":"hello"}],"stream":false}`,
				channelMapping:     map[string]string{"gpt-5.6-terra": "gpt-5.6-sol"},
				billingModelSource: service.BillingModelSourceRequested,
				ingressMode:        tc.mode, standardMode: true, standardInflight: true,
				standardBridgeRetryAt: tc.retry, standardBridgeSameAccount: tc.same,
				apiKeyService: svc, apiKeyCredential: wsGroupPricingKey,
				standardBillingCache: billing, standardRPMCache: &wsLogicalTurnRPMProbe{}, standardBillingRepo: &compatStreamUsageBillingRepo{},
				bridgeConcurrency: &concurrencyCacheMock{
					acquireUserSlotFn:     func(context.Context, int64, int, string) (bool, error) { return true, nil },
					acquireAccountSlotFn:  func(context.Context, int64, int, string) (bool, error) { return true, nil },
					acquireIngressLeaseFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
				},
				onUpstreamRequest: func(c *service.ConcurrencyService, payload []byte) {
					mu.Lock()
					defer mu.Unlock()
					tracker = c.RunningTracker()
					observed = append(observed, tracker.Snapshot())
					actual = append(actual, gjson.GetBytes(payload, "model").String())
				},
			})
			require.Len(t, got.logs, 2)
			mu.Lock()
			snapshots := append([]service.RunningSnapshot(nil), observed...)
			models := append([]string(nil), actual...)
			tk := tracker
			mu.Unlock()
			expected := 2
			if tc.retry > 0 {
				expected++
			}
			require.Len(t, snapshots, expected)
			ids := map[uint64]bool{}
			for i, snapshot := range snapshots {
				require.Len(t, snapshot.Rows, 1)
				row := snapshot.Rows[0]
				require.Equal(t, service.RunningWSTurn, row.Kind)
				require.NotNil(t, row.GroupID)
				require.EqualValues(t, wsGroupPricingGroupID, *row.GroupID)
				require.Equal(t, models[i], row.UpstreamModel)
				if i == 0 {
					require.Equal(t, "gpt-5.6-sol", row.RequestedModel)
				} else {
					require.Equal(t, "gpt-5.6-terra", row.RequestedModel)
				}
				require.False(t, ids[row.ExecutionID])
				ids[row.ExecutionID] = true
			}
			require.NotNil(t, tk)
			require.Eventually(t, func() bool { return len(tk.Snapshot().Rows) == 0 }, time.Second, 10*time.Millisecond)
		})
	}
}

func TestRunningRequestsObserveActualCacheMutation(t *testing.T) {
	env := newCachedBillingEnv(t, 1000, 900)
	env.seed(time.Now().Add(time.Hour))
	concurrency := service.NewConcurrencyService(nil)
	tracker := concurrency.RunningTracker()
	env.requestContext = func(ctx context.Context) context.Context { return service.WithRunningTracker(ctx, tracker) }
	var observations []service.RunningSnapshot
	env.upstream.onRequest = func(req *http.Request) { observations = append(observations, tracker.Snapshot()) }
	rec := env.patchTTL("abc", "7200s")
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, observations, 1)
	require.Len(t, observations[0].Rows, 1)
	row := observations[0].Rows[0]
	require.Equal(t, service.RunningCacheOperation, row.Kind)
	require.EqualValues(t, 900, row.AccountID)
	require.Equal(t, env.apiKey.UserID, row.UserID)
	require.Empty(t, tracker.Snapshot().Rows)
	rec = env.serve(http.MethodDelete, "/v1beta/cachedContents/abc", "", gin.Params{{Key: "cacheID", Value: "abc"}}, env.h.GeminiCachedContentsDelete)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, observations, 2)
	require.Len(t, observations[1].Rows, 1)
	require.Equal(t, service.RunningCacheOperation, observations[1].Rows[0].Kind)
	require.Empty(t, tracker.Snapshot().Rows)
}

func TestRunningRequestsCacheCreateCompensationDoesNotAddExecution(t *testing.T) {
	concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
	env := newCachedBillingEnvWithConcurrency(t, 500, concurrency, 900, 901)
	tracker := concurrency.RunningTracker()
	env.requestContext = func(ctx context.Context) context.Context { return service.WithRunningTracker(ctx, tracker) }
	env.upstream.createBody = `{"name":"cachedContents/up1","expireTime":"2099-01-01T00:00:00Z"}`
	observations := map[string][]service.RunningRequestRow{}
	env.upstream.onRequest = func(req *http.Request) { observations[req.Method] = tracker.Snapshot().Rows }
	rec := env.create()
	require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
	require.Equal(t, 1, env.upstream.methodCalls(http.MethodPost))
	require.Equal(t, 1, env.upstream.methodCalls(http.MethodDelete))
	require.Len(t, observations[http.MethodPost], 1)
	require.Equal(t, service.RunningRequest, observations[http.MethodPost][0].Kind)
	require.Equal(t, "gemini-2.5-pro", observations[http.MethodPost][0].UpstreamModel)
	require.Empty(t, observations[http.MethodDelete])
	require.Empty(t, tracker.Snapshot().Rows)
	require.Empty(t, env.repo.records)
	require.Empty(t, env.usage.totals())
}

func TestRunningRequestsWSLongModelBeforeTurnPreservesReason(t *testing.T) {
	concurrency := service.NewConcurrencyService(nil)
	ctx := service.WithRunningTracker(context.Background(), concurrency.RunningTracker())
	key := &service.APIKey{ID: 1, UserID: 2}
	observer := &runningWSObserver{}
	large := strings.Repeat("模型", 1000)
	observer.observe(2, large, large) // Native parses the next turn before acquiring its slot.
	turn := observer.begin(ctx, 2, key, service.RunningModelMetadataFromString("fallback"), true)
	slot, err := concurrency.AcquireAccountSlot(turn, 3, 0)
	require.NoError(t, err)
	defer slot.ReleaseFunc()
	rows := concurrency.RunningTracker().Snapshot().Rows
	require.Len(t, rows, 1)
	require.Empty(t, rows[0].RequestedModel)
	require.Empty(t, rows[0].UpstreamModel)
	require.True(t, rows[0].RequestedModelTooLong)
	require.True(t, rows[0].UpstreamModelTooLong)
	observer.end()
	require.Empty(t, concurrency.RunningTracker().Snapshot().Rows)
}

func TestRunningRequestsWSCompletedLocalTurnsDiscardMetadata(t *testing.T) {
	observer := &runningWSObserver{}
	for turn := 1; turn <= 100; turn++ {
		observer.observe(turn, "fixture-model", "mapped-fixture-model")
		observer.forget(turn)
	}
	require.Empty(t, observer.models)
	observer.observe(101, "real-model", "mapped-real-model")
	observer.begin(context.Background(), 101, &service.APIKey{ID: 1, UserID: 2}, service.RunningModelMetadataFromString("fallback"), true)
	observer.end()
	require.Equal(t, "real-model", observer.retryModel("fallback").Name)
}
