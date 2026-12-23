//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// openAI403StrikeCounter adds up and clears strikes the way the Redis counter does.
type openAI403StrikeCounter struct {
	mu     sync.Mutex
	counts map[int64]int64
}

func (c *openAI403StrikeCounter) IncrementOpenAI403Count(_ context.Context, accountID int64, _ int) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.counts[accountID]++
	return c.counts[accountID], nil
}

func (c *openAI403StrikeCounter) ResetOpenAI403Count(_ context.Context, accountID int64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.counts, accountID)
	return nil
}

func (c *openAI403StrikeCounter) strikes(accountID int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[accountID]
}

type openAI403StrikeHarness struct {
	svc     *OpenAIGatewayService
	account *Account
	counter *openAI403StrikeCounter
	repo    *rateLimitAccountRepoStub
	bills   *openAIRecordUsageBillingRepoStub
}

type openAIWSPolicyStatusRepo struct {
	rateLimitAccountRepoStub
	overloadedCalls int
}

func (r *openAIWSPolicyStatusRepo) SetOverloaded(context.Context, int64, time.Time) error {
	r.overloadedCalls++
	return nil
}

func newOpenAI403StrikeHarness(cfg *config.Config, extra map[string]any) *openAI403StrikeHarness {
	h := &openAI403StrikeHarness{
		account: &Account{
			ID: 4031, Name: "strike-account", Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
			Status: StatusActive, Schedulable: true, Concurrency: 1,
			Credentials: map[string]any{"api_key": "sk-test"}, Extra: extra,
		},
		counter: &openAI403StrikeCounter{counts: map[int64]int64{}},
		repo:    &rateLimitAccountRepoStub{},
		bills:   &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true}},
	}
	h.svc = newOpenAIRecordUsageServiceWithBillingRepoForTest(
		&openAIRecordUsageLogRepoStub{inserted: true}, h.bills, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, nil)
	h.svc.cfg = cfg
	h.svc.cache = &stubGatewayCache{}
	h.svc.httpUpstream = &httpUpstreamRecorder{}
	h.svc.openaiWSResolver = NewOpenAIWSProtocolResolver(cfg)
	h.svc.rateLimitService = NewRateLimitService(h.repo, nil, cfg, nil, nil)
	h.svc.rateLimitService.SetOpenAI403CounterCache(h.counter)
	return h
}

// settle runs the real settlement and proves that it was not skipped.
func (h *openAI403StrikeHarness) settle(t *testing.T, result *OpenAIForwardResult) {
	t.Helper()
	require.NotNil(t, result)
	calls := h.bills.calls
	require.NoError(t, h.svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result:  result,
		APIKey:  &APIKey{ID: 1001, Group: &Group{RateMultiplier: 1}},
		User:    &User{ID: 2001},
		Account: h.account,
	}))
	require.Equal(t, calls+1, h.bills.calls)
}

const openAI403StrikeDelta = `{"type":"response.output_text.delta","delta":"partial answer"}`

func openAI403StrikeFailure(responseID string) string {
	return fmt.Sprintf(`{"type":"response.failed","response":{"id":%q,"status":"failed","model":"gpt-5.1","error":{"type":"authentication_error","code":"invalid_api_key","status_code":403,"message":"credential rejected"},"usage":{"input_tokens":12,"output_tokens":3}}}`, responseID)
}

func (h *openAI403StrikeHarness) bridgeTurn(t *testing.T, events ...string) *OpenAIForwardResult {
	t.Helper()
	result, err := h.bridgeTurnTo(func([]byte) error { return nil }, events...)
	require.NoError(t, err)
	return result
}

func (h *openAI403StrikeHarness) bridgeTurnTo(write func([]byte) error, events ...string) (*OpenAIForwardResult, error) {
	h.svc.httpUpstream = &httpUpstreamRecorder{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("data: " + strings.Join(events, "\n\ndata: ") + "\n\n")),
	}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	payload := []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello"}`)
	return h.svc.proxyOpenAIWSHTTPBridgeTurn(context.Background(), c, h.account, "sk-test", payload, len(payload),
		"gpt-5.1", "", "", "", "", 1, write)
}

// A credential 403 reported after output must add up to a disable, although
// each of those turns is still settled for the usage it reported.
func TestOpenAIBridgeMidReplyCredential403StrikesReachDisable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newOpenAI403StrikeHarness(&config.Config{}, nil)
	for strike := int64(1); strike <= 3; strike++ {
		result := h.bridgeTurn(t, openAI403StrikeDelta, openAI403StrikeFailure(fmt.Sprintf("resp_strike_%d", strike)))
		require.Equal(t, 12, result.Usage.InputTokens)
		require.Equal(t, 3, result.Usage.OutputTokens)
		h.settle(t, result)
		require.Equal(t, strike, h.counter.strikes(h.account.ID), "settling the failed turn must keep its own strike")
	}
	require.Equal(t, 2, h.repo.tempCalls)
	require.Equal(t, 1, h.repo.setErrorCalls)
	require.Contains(t, h.repo.lastErrorMsg, "consecutive_403=3/3")
}

// A failure the client never received is still one strike, however many events
// announce it.
func TestOpenAIBridgeUndeliveredCredential403StrikesOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newOpenAI403StrikeHarness(&config.Config{}, nil)
	writes := 0
	result, err := h.bridgeTurnTo(func([]byte) error { writes++; return context.DeadlineExceeded }, openAI403StrikeDelta,
		`{"type":"error","error":{"type":"authentication_error","code":"invalid_api_key","status_code":403,"message":"credential rejected"}}`,
		openAI403StrikeFailure("resp_strike_lost"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, writes)
	require.NotNil(t, result)
	require.True(t, result.WSBridgeMeteredError)
	require.Equal(t, "response.failed", result.UpstreamTerminalEvent)
	h.settle(t, result)
	require.Equal(t, int64(1), h.counter.strikes(h.account.ID))
	require.Equal(t, 1, h.repo.tempCalls)
}

// A policy marker before a real credential failure must not make settlement
// treat the failed response as a successful empty terminal and clear its strike.
func TestOpenAIBridgeUndeliveredPolicyThenCredential403KeepsStrike(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := newOpenAI403StrikeHarness(&config.Config{}, nil)
	writes := 0
	result, err := h.bridgeTurnTo(func([]byte) error {
		writes++
		return context.DeadlineExceeded
	}, openAI403StrikeDelta,
		`{"type":"error","error":{"code":"cyber_policy","message":"request blocked"},"usage":{"input_tokens":7,"output_tokens":2}}`,
		openAI403StrikeFailure("resp_strike_policy_then_403"))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, writes)
	require.NotNil(t, result)
	require.True(t, result.WSBridgeMeteredError)
	require.Equal(t, "response.failed", result.UpstreamTerminalEvent)
	h.settle(t, result)
	require.Equal(t, int64(1), h.counter.strikes(h.account.ID))
	require.Equal(t, 1, h.repo.tempCalls)
}

func newOpenAI403StrikeNativeHarness(t *testing.T, events ...string) *openAI403StrikeHarness {
	t.Helper()
	cfg := newOpenAI403StrikeWSConfig()
	h := newOpenAI403StrikeHarness(cfg, map[string]any{"responses_websockets_v2_enabled": true})
	conn := &openAIWSCaptureConn{}
	for _, event := range events {
		conn.events = append(conn.events, []byte(event))
	}
	pool := newOpenAIWSConnPool(cfg)
	t.Cleanup(pool.Close)
	pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: conn})
	h.svc.openaiWSPool = pool
	return h
}

// A policy rejection is about the request. Contradictory credential fields on it
// must not add up to disabling a healthy account, now that strikes are kept.
func TestOpenAIWSPolicyRejectionIsNoCredentialStrike(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const rejection = `{"type":"response.failed","response":{"id":"resp_policy","status":"failed","model":"gpt-5.1","error":{"type":"authentication_error","code":"cyber_policy","status_code":403,"message":"request blocked"},"usage":{"input_tokens":12,"output_tokens":3}}}`
	check := func(t *testing.T, h *openAI403StrikeHarness, result *OpenAIForwardResult) {
		t.Helper()
		require.Equal(t, "response.failed", result.UpstreamTerminalEvent)
		h.settle(t, result)
		require.Zero(t, h.counter.strikes(h.account.ID))
		require.Zero(t, h.repo.tempCalls)
		require.Zero(t, h.repo.setErrorCalls)
	}
	t.Run("bridge", func(t *testing.T) {
		h := newOpenAI403StrikeHarness(&config.Config{}, nil)
		for i := 0; i < 3; i++ {
			check(t, h, h.bridgeTurn(t, openAI403StrikeDelta, rejection))
		}
	})
	t.Run("native_ingress", func(t *testing.T) {
		h := newOpenAI403StrikeNativeHarness(t, openAI403StrikeDelta, rejection)
		check(t, h, h.ingressTurn(t))
	})
}

func TestOpenAIWSPolicyMarkerDoesNotSuppressOtherUpstreamStatuses(t *testing.T) {
	for _, tc := range []struct {
		status int
		saved  func(*openAIWSPolicyStatusRepo) int
	}{
		{http.StatusUnauthorized, func(r *openAIWSPolicyStatusRepo) int { return r.setErrorCalls }},
		{http.StatusTooManyRequests, func(r *openAIWSPolicyStatusRepo) int { return r.rateLimitedCalls }},
		{529, func(r *openAIWSPolicyStatusRepo) int { return r.overloadedCalls }},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			cfg := &config.Config{}
			h := newOpenAI403StrikeHarness(cfg, nil)
			repo := &openAIWSPolicyStatusRepo{}
			h.svc.rateLimitService = NewRateLimitService(repo, nil, cfg, nil, nil)
			failed := fmt.Sprintf(`{"type":"response.failed","response":{"status":"failed","error":{"type":"authentication_error","code":"cyber_policy","status_code":%d,"message":"synthetic rejection"}}}`, tc.status)
			require.Equal(t, "response.failed", h.bridgeTurn(t, openAI403StrikeDelta, failed).UpstreamTerminalEvent)
			require.Equal(t, 1, tc.saved(repo))
		})
	}
}

// The same settlement serves the other client entries that keep a WebSocket upstream.
func TestOpenAIWSMidReplyCredential403StrikeSurvivesSettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		run  func(t *testing.T) (*openAI403StrikeHarness, *OpenAIForwardResult)
	}{
		{"native_ingress", func(t *testing.T) (*openAI403StrikeHarness, *OpenAIForwardResult) {
			h := newOpenAI403StrikeNativeHarness(t, openAI403StrikeDelta, openAI403StrikeFailure("resp_strike_ws"))
			return h, h.ingressTurn(t)
		}},
		{"passthrough_ingress", func(t *testing.T) (*openAI403StrikeHarness, *OpenAIForwardResult) {
			cfg := newOpenAI403StrikeWSConfig()
			cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
			cfg.Gateway.OpenAIWS.IngressModeDefault = OpenAIWSIngressModeCtxPool
			h := newOpenAI403StrikeHarness(cfg, map[string]any{"openai_apikey_responses_websockets_v2_mode": OpenAIWSIngressModePassthrough})
			h.svc.openaiWSPassthroughDialer = &openAIWSCaptureDialer{conn: &openAIWSCaptureConn{events: [][]byte{
				[]byte(openAI403StrikeDelta), []byte(openAI403StrikeFailure("resp_strike_ws")),
			}}}
			return h, h.ingressTurn(t)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, result := tc.run(t)
			require.NotNil(t, result)
			require.Equal(t, "response.failed", result.UpstreamTerminalEvent)
			require.Equal(t, 12, result.Usage.InputTokens)
			require.Equal(t, 3, result.Usage.OutputTokens)
			require.Equal(t, int64(1), h.counter.strikes(h.account.ID), "the failure itself is counted once")
			h.settle(t, result)
			require.Equal(t, int64(1), h.counter.strikes(h.account.ID), "settling the failed turn must keep its own strike")
		})
	}
}

func newOpenAI403StrikeWSConfig() *config.Config {
	cfg := newOpenAIWSV2TestConfig()
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	return cfg
}

// ingressTurn plays one client WebSocket turn and returns what AfterTurn settles.
func (h *openAI403StrikeHarness) ingressTurn(t *testing.T) *OpenAIForwardResult {
	t.Helper()
	settled := make(chan *OpenAIForwardResult, 4)
	hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, turnErr error) {
		if turnErr == nil && result != nil {
			settled <- result
		}
	}}
	served := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(served)
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = r.Clone(r.Context())
		readCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		_, first, err := conn.Read(readCtx)
		cancel()
		if err == nil {
			_ = h.svc.ProxyResponsesWebSocketFromClient(r.Context(), c, conn, h.account, "sk-test", first, hooks)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	require.NoError(t, err)
	defer func() { _ = client.CloseNow() }()
	require.NoError(t, client.Write(ctx, coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1","input":"hello"}`)))
	for _, want := range []string{"response.output_text.delta", "response.failed"} {
		_, event, err := client.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, want, gjson.GetBytes(event, "type").String())
	}
	var result *OpenAIForwardResult
	select {
	case result = <-settled:
	case <-ctx.Done():
		t.Fatal("the failed turn was not settled")
	}
	_ = client.Close(coderws.StatusNormalClosure, "done")
	select {
	case <-served:
	case <-ctx.Done():
		t.Fatal("ingress did not finish")
	}
	return result
}

// Only an explicit upstream failure keeps strikes: every other settled turn
// clears them as before, including the empty terminal of a binary reply.
func TestOpenAISettledTurnStillClears403Strikes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		result      *OpenAIForwardResult
		wantStrikes int64
	}{
		{"http_or_binary_reply", &OpenAIForwardResult{RequestID: "resp_empty", Model: "gpt-5.1"}, 0},
		{"completed", &OpenAIForwardResult{RequestID: "resp_done", Model: "gpt-5.1", UpstreamTerminalEvent: "response.completed"}, 0},
		{"incomplete", &OpenAIForwardResult{RequestID: "resp_part", Model: "gpt-5.1", UpstreamTerminalEvent: "response.incomplete"}, 0},
		{"cancelled", &OpenAIForwardResult{RequestID: "resp_stop", Model: "gpt-5.1", UpstreamTerminalEvent: "response.cancelled"}, 0},
		{"failed", &OpenAIForwardResult{RequestID: "resp_failed", Model: "gpt-5.1", UpstreamTerminalEvent: "response.failed"}, 2},
		{"error", &OpenAIForwardResult{RequestID: "resp_error", Model: "gpt-5.1", UpstreamTerminalEvent: "error"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newOpenAI403StrikeHarness(&config.Config{}, nil)
			h.counter.counts[h.account.ID] = 2
			h.settle(t, tc.result)
			require.Equal(t, tc.wantStrikes, h.counter.strikes(h.account.ID))
		})
	}
	t.Run("bridge_error_then_completed", func(t *testing.T) {
		h := newOpenAI403StrikeHarness(&config.Config{}, nil)
		h.counter.counts[h.account.ID] = 2
		h.settle(t, h.bridgeTurn(t, openAI403StrikeDelta,
			`{"type":"error","error":{"type":"server_error","code":"server_error","message":"recoverable"}}`,
			`{"type":"response.completed","response":{"id":"resp_recovered","status":"completed","usage":{"input_tokens":12,"output_tokens":3}}}`))
		require.Zero(t, h.counter.strikes(h.account.ID))
		require.Zero(t, h.repo.setErrorCalls)
	})
}
