//go:build unit

package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// These regressions use entry points and fixtures present at the batch baseline.
func TestBatch4UnboundOpenAIContinuationStopsBeforeForward(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer upstream.Close()

	groupID := int64(4211)
	accounts := []service.Account{
		{
			ID:          9911,
			Name:        "openai-ws-sticky-miss-acct",
			Platform:    service.PlatformOpenAI,
			Type:        service.AccountTypeAPIKey,
			Status:      service.StatusActive,
			Schedulable: true,
			Concurrency: 2,
			Priority:    1,
			Credentials: map[string]any{
				"api_key":  "sk-first",
				"base_url": upstream.URL,
			},
			Extra: map[string]any{
				"openai_apikey_responses_websockets_v2_enabled": true,
				"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeCtxPool,
			},
		},
	}

	cfg := &config.Config{}
	cfg.RunMode = config.RunModeSimple
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
	cfg.Gateway.MaxAccountSwitches = 2

	accountRepo := &openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}
	rateLimitSvc := service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheSvc.Stop)
	gatewaySvc := service.NewOpenAIGatewayService(
		accountRepo,
		nil, nil, nil, nil, nil, nil,
		cfg,
		nil, nil,
		service.NewBillingService(cfg, nil),
		rateLimitSvc,
		billingCacheSvc,
		nil,
		&service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil,
	)

	cache := &concurrencyCacheMock{
		acquireIngressLeaseFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
		acquireUserSlotFn: func(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
		acquireAccountSlotFn: func(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
	}
	h := &OpenAIGatewayHandler{
		gatewayService:      gatewaySvc,
		billingCacheService: billingCacheSvc,
		apiKeyService:       &service.APIKeyService{},
		concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(cache), SSEPingFormatNone, time.Second),
		maxAccountSwitches:  2,
	}

	apiKey := &service.APIKey{
		ID:      1811,
		GroupID: &groupID,
		User:    &service.User{ID: 1711, Status: service.StatusActive},
		Group:   &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	handlerDone := make(chan struct{})
	router.GET("/openai/v1/responses", func(c *gin.Context) {
		h.ResponsesWebSocket(c)
		close(handlerDone)
	})
	handlerServer := httptest.NewServer(router)
	defer handlerServer.Close()

	dialCtx, cancelDial := context.WithTimeout(context.Background(), 3*time.Second)
	clientConn, _, err := coderws.Dial(
		dialCtx,
		"ws"+strings.TrimPrefix(handlerServer.URL, "http")+"/openai/v1/responses",
		&coderws.DialOptions{CompressionMode: coderws.CompressionContextTakeover},
	)
	cancelDial()
	require.NoError(t, err)
	defer func() { _ = clientConn.CloseNow() }()

	writeCtx, cancelWrite := context.WithTimeout(context.Background(), 3*time.Second)
	err = clientConn.Write(writeCtx, coderws.MessageText, []byte(
		`{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_expired_or_unknown_1","input":[{"type":"message","role":"user","content":"What was the marker?"}]}`,
	))
	cancelWrite()
	require.NoError(t, err)

	readCtx, cancelRead := context.WithTimeout(context.Background(), 3*time.Second)
	msgType, rawEvent, err := clientConn.Read(readCtx)
	cancelRead()
	require.NoError(t, err)
	require.Equal(t, coderws.MessageText, msgType)
	require.Equal(t, "error", gjson.GetBytes(rawEvent, "type").String())
	require.Equal(t, "invalid_request_error", gjson.GetBytes(rawEvent, "error.type").String())
	require.Equal(t, "previous_response_not_found", gjson.GetBytes(rawEvent, "error.code").String())

	readCloseCtx, cancelReadClose := context.WithTimeout(context.Background(), 3*time.Second)
	_, _, closeReadErr := clientConn.Read(readCloseCtx)
	cancelReadClose()
	require.Error(t, closeReadErr)
	var closeErr coderws.CloseError
	require.ErrorAs(t, closeReadErr, &closeErr)
	require.Equal(t, coderws.StatusPolicyViolation, closeErr.Code)
	require.Equal(t, "previous_response_not_found", closeErr.Reason)

	select {
	case <-handlerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not finish after sticky-miss previous_response_not_found")
	}

	require.Equal(t, int32(0), upstreamHits.Load(), "sticky-miss delta must never strip previous_response_id and hit upstream")
}

// batch4NewOpenAIWSUserSlotTestServer starts a WebSocket gateway in front of one
// upstream account. userSlotFree decides every user slot acquisition attempt;
// the account slot is always free. The returned counter reports how many
// messages reached the upstream.
type batch4WSOptions struct {
	capacityFirst bool
	noRetry       bool
	retryAfterMs  string
	ctx           context.Context
	waitCache     *batch4WSWaitCache
	done          chan struct{}
	twoAccounts   bool
}

type batch4WSWaitCache struct {
	*concurrencyCacheMock
	queueFull      bool
	acquireErrorAt int32
	calls          atomic.Int32
	queued         chan struct{}
	queueCalls     atomic.Int32
	dequeueCalls   atomic.Int32
}

func (c *batch4WSWaitCache) AcquireUserSlot(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
	n := c.calls.Add(1)
	if n == c.acquireErrorAt {
		return false, errors.New("synthetic reacquire failure")
	}
	return c.concurrencyCacheMock.AcquireUserSlot(ctx, userID, maxConcurrency, requestID)
}
func (c *batch4WSWaitCache) IncrementWaitCount(context.Context, int64, int) (bool, error) {
	c.queueCalls.Add(1)
	if c.queued != nil {
		select {
		case c.queued <- struct{}{}:
		default:
		}
	}
	return !c.queueFull, nil
}
func (c *batch4WSWaitCache) DecrementWaitCount(context.Context, int64) error {
	c.dequeueCalls.Add(1)
	return nil
}

func batch4NewOpenAIWSUserSlotTestServer(t *testing.T, userSlotFree func(attempt int32) bool, options ...batch4WSOptions) (string, *atomic.Int32) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	opts := batch4WSOptions{}
	if len(options) > 0 {
		opts = options[0]
	}
	if opts.retryAfterMs == "" {
		opts.retryAfterMs = "1"
	}
	var upstreamMessages atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{CompressionMode: coderws.CompressionContextTakeover})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		for {
			_, _, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			turn := upstreamMessages.Add(1)
			if opts.capacityFirst && turn == 1 {
				if err := conn.Write(r.Context(), coderws.MessageText, []byte(fmt.Sprintf(`{"type":"error","error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after-ms":%q}}}`, opts.retryAfterMs))); err != nil {
					return
				}
				continue
			}
			completed := fmt.Sprintf(`{"type":"response.completed","response":{"id":"resp_slot_wait_%d","model":"gpt-5.1","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":1,"output_tokens":1}}}`, turn)
			if err := conn.Write(r.Context(), coderws.MessageText, []byte(completed)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(upstream.Close)

	groupID := int64(4301)
	accounts := []service.Account{{
		ID:          9951,
		Name:        "openai-ws-slot-wait",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 5,
		Priority:    1,
		Credentials: map[string]any{
			"api_key":  "sk-slot-wait",
			"base_url": upstream.URL,
		},
		Extra: map[string]any{
			"openai_apikey_responses_websockets_v2_enabled": true,
			"openai_apikey_responses_websockets_v2_mode":    service.OpenAIWSIngressModeCtxPool,
		},
	}}

	if opts.capacityFirst {
		accounts[0].Credentials["pool_mode"] = true
		accounts[0].Credentials["pool_mode_retry_count"] = float64(1)
		if opts.noRetry {
			accounts[0].Credentials["pool_mode_retry_count"] = float64(0)
		}
	}

	if opts.twoAccounts {
		second := accounts[0]
		second.ID = 9952
		second.Priority = 2
		accounts = append(accounts, second)
	}

	cfg := &config.Config{}
	cfg.RunMode = config.RunModeSimple
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3

	accountRepo := &openAIWSFailoverHandlerAccountRepoStub{accounts: accounts}
	rateLimitSvc := service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	billingCacheSvc := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCacheSvc.Stop)
	gatewaySvc := service.NewOpenAIGatewayService(
		accountRepo, nil, nil, nil, nil, nil, nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil), rateLimitSvc, billingCacheSvc, nil,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil,
	)

	var userAttempts atomic.Int32
	cache := &concurrencyCacheMock{
		acquireIngressLeaseFn: func(context.Context, int64, int, string) (bool, error) { return true, nil },
		acquireUserSlotFn: func(ctx context.Context, userID int64, maxConcurrency int, requestID string) (bool, error) {
			return userSlotFree(userAttempts.Add(1)), nil
		},
		acquireAccountSlotFn: func(ctx context.Context, accountID int64, maxConcurrency int, requestID string) (bool, error) {
			return true, nil
		},
	}
	var slotCache service.ConcurrencyCache = cache
	if opts.waitCache != nil {
		opts.waitCache.concurrencyCacheMock = cache
		slotCache = opts.waitCache
	}

	h := &OpenAIGatewayHandler{
		gatewayService:      gatewaySvc,
		billingCacheService: billingCacheSvc,
		apiKeyService:       &service.APIKeyService{},
		concurrencyHelper:   NewConcurrencyHelper(service.NewConcurrencyService(slotCache), SSEPingFormatNone, time.Second),
		maxAccountSwitches:  1,
	}

	apiKey := &service.APIKey{
		ID:      1951,
		GroupID: &groupID,
		User:    &service.User{ID: 1851, Status: service.StatusActive},
		Group:   &service.Group{ID: groupID, Platform: service.PlatformOpenAI, Status: service.StatusActive},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if opts.ctx != nil {
			c.Request = c.Request.WithContext(opts.ctx)
		}
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: apiKey.User.ID, Concurrency: 1})
		c.Next()
	})
	router.GET("/openai/v1/responses", func(c *gin.Context) {
		if opts.done != nil {
			defer close(opts.done)
		}
		h.ResponsesWebSocket(c)
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	return "ws" + strings.TrimPrefix(server.URL, "http") + "/openai/v1/responses", &upstreamMessages
}

func batch4DialOpenAIWSUserSlotTestClient(t *testing.T, url string) *coderws.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, _, err := coderws.Dial(ctx, url, &coderws.DialOptions{CompressionMode: coderws.CompressionContextTakeover})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseNow() })
	return conn
}

func batch4WriteOpenAIWSUserSlotTestMessage(t *testing.T, conn *coderws.Conn, message string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	require.NoError(t, conn.Write(ctx, coderws.MessageText, []byte(message)))
}

func batch4ReadOpenAIWSUserSlotTestEvent(conn *coderws.Conn) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, event, err := conn.Read(ctx)
	return event, err
}

func TestBatch4WSUserSlotWaitResumesTurn(t *testing.T) {
	// Attempts 1-2 find the user at the limit, attempt 3 admits the first turn.
	// The second turn re-acquires its slot: attempt 4 is busy, attempt 5 admits it.
	url, upstreamMessages := batch4NewOpenAIWSUserSlotTestServer(t, func(attempt int32) bool {
		return attempt == 3 || attempt >= 5
	})
	conn := batch4DialOpenAIWSUserSlotTestClient(t, url)

	batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"first"}]}`)
	event, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err, "a busy user slot must queue the turn instead of closing the connection")
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
	require.Equal(t, "resp_slot_wait_1", gjson.GetBytes(event, "response.id").String())

	batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_slot_wait_1","input":[{"role":"user","content":"second"}]}`)
	event, err = batch4ReadOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err, "a later turn must also queue for its slot on the same connection")
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
	require.Equal(t, "resp_slot_wait_2", gjson.GetBytes(event, "response.id").String())

	require.Equal(t, int32(2), upstreamMessages.Load())
}

func TestBatch4CodexManifestFallbackRespectsGroup(t *testing.T) {
	for _, emptySuccess := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty_success=%t", emptySuccess), func(t *testing.T) {
			h, upstream, groupID := newCodexModelsFailoverTestHandlerWithAccountCount(http.StatusServiceUnavailable, 1, 1)
			if emptySuccess {
				upstream.firstBody = `{"models":[]}`
			}
			// A wildcard does not generate the configured-local early return. The
			// actual upstream must fail or return empty before fallback is exercised.
			group := &service.Group{ID: groupID, Platform: service.PlatformOpenAI,
				ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"gpt-*"}}}
			rec := performCodexModelsRequestForGroup(t, h, group, "")
			require.NotEmpty(t, upstream.calls(), "must reach upstream rather than the configured catalog early return")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NotEmpty(t, rec.Header().Get("ETag"))
			models := gjson.GetBytes(rec.Body.Bytes(), "models").Array()
			require.NotEmpty(t, models)
			for _, model := range models {
				slug := model.Get("slug").String()
				require.True(t, strings.HasPrefix(slug, "gpt-"), slug)
				require.NotContains(t, slug, "image")
				require.NotContains(t, slug, "*")
			}
		})
	}
}

func TestBatch4WSCapacityRetriesSameAccount(t *testing.T) {
	url, upstreamMessages := batch4NewOpenAIWSUserSlotTestServer(t, func(int32) bool { return true }, batch4WSOptions{capacityFirst: true})
	conn := batch4DialOpenAIWSUserSlotTestClient(t, url)
	batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"retry capacity"}]}`)
	event, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err)
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
	require.Equal(t, "resp_slot_wait_2", gjson.GetBytes(event, "response.id").String())
	require.Equal(t, int32(2), upstreamMessages.Load(), "single-account pool must retry the uncommitted capacity failure once")
}

func TestBatch4WSRetryWaitsForReacquiredUserSlot(t *testing.T) {
	cache := &batch4WSWaitCache{}
	done := make(chan struct{})
	url, sent := batch4NewOpenAIWSUserSlotTestServer(t, func(attempt int32) bool { return attempt == 1 || attempt >= 4 }, batch4WSOptions{capacityFirst: true, waitCache: cache, done: done})
	conn := batch4DialOpenAIWSUserSlotTestClient(t, url)
	batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"retry after wait"}]}`)
	event, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err)
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
	require.Equal(t, int32(2), sent.Load())
	require.Equal(t, int32(1), cache.queueCalls.Load(), "reacquire must enter the queue")
	require.Equal(t, int32(1), cache.dequeueCalls.Load())
	require.GreaterOrEqual(t, cache.calls.Load(), int32(4))
	require.NoError(t, conn.Close(coderws.StatusNormalClosure, "done"))
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not release retry slots")
	}
	require.Equal(t, int32(2), atomic.LoadInt32(&cache.releaseUserCalled))
}

func TestBatch4WSRetryWaitFailureStopsBeforeResend(t *testing.T) {
	previousWait := openAIWSUserSlotWait
	openAIWSUserSlotWait = 250 * time.Millisecond
	t.Cleanup(func() { openAIWSUserSlotWait = previousWait })
	for _, kind := range []string{"queue_full", "timeout", "cancelled", "acquire_error"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			cache := &batch4WSWaitCache{queueFull: kind == "queue_full", queued: make(chan struct{}, 1)}
			if kind == "acquire_error" {
				cache.acquireErrorAt = 2
			}
			done := make(chan struct{})
			url, sent := batch4NewOpenAIWSUserSlotTestServer(t, func(attempt int32) bool { return attempt == 1 }, batch4WSOptions{capacityFirst: true, waitCache: cache, ctx: ctx, done: done})
			conn := batch4DialOpenAIWSUserSlotTestClient(t, url)
			batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"retry must wait"}]}`)
			if kind == "cancelled" {
				select {
				case <-cache.queued:
					cancel()
				case <-time.After(3 * time.Second):
					t.Fatal("retry did not enter wait queue")
				}
			}
			_, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
			want := coderws.StatusTryAgainLater
			if kind == "acquire_error" {
				want = coderws.StatusInternalError
			}
			require.Equal(t, want, coderws.CloseStatus(err), "%v", err)
			require.Equal(t, int32(1), sent.Load(), "failed reacquire must not resend upstream")
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("handler did not finish")
			}
			require.Equal(t, int32(1), atomic.LoadInt32(&cache.releaseUserCalled))
			expectedDequeues := int32(1)
			if kind == "queue_full" || kind == "acquire_error" {
				expectedDequeues = 0
			}
			require.Equal(t, expectedDequeues, cache.dequeueCalls.Load())
		})
	}
}

func TestBatch4WSLogsOriginalRetryAfterOnSwitch(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	ctx := logger.IntoContext(context.Background(), zap.New(core))
	done := make(chan struct{})
	url, sent := batch4NewOpenAIWSUserSlotTestServer(t, func(int32) bool { return true }, batch4WSOptions{capacityFirst: true, noRetry: true, retryAfterMs: "315000", twoAccounts: true, ctx: ctx, done: done})
	conn := batch4DialOpenAIWSUserSlotTestClient(t, url)
	batch4WriteOpenAIWSUserSlotTestMessage(t, conn, `{"type":"response.create","model":"gpt-5.1","input":[{"role":"user","content":"switch account"}]}`)
	event, err := batch4ReadOpenAIWSUserSlotTestEvent(conn)
	require.NoError(t, err)
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
	require.Equal(t, int32(2), sent.Load())
	batch4RequireRetryAfterLog(t, logs, "openai.websocket_upstream_failover_switching")
	require.NoError(t, conn.Close(coderws.StatusNormalClosure, "done"))
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not finish")
	}
}

func batch4RequireRetryAfterLog(t *testing.T, logs *observer.ObservedLogs, message string) {
	t.Helper()
	entries := logs.FilterMessage(message).All()
	require.Len(t, entries, 1)
	found := false
	for _, field := range entries[0].Context {
		if field.Key == "upstream_retry_after" {
			require.Equal(t, int64(315*time.Second), field.Integer)
			found = true
		}
	}
	require.True(t, found, "switch log must retain original 315s instead of clamping to retry delay")
}

type batch4HTTPRetryLogUpstream struct {
	service.HTTPUpstream
	calls []int64
	oauth bool
}

func (u *batch4HTTPRetryLogUpstream) Do(_ *http.Request, _ string, accountID int64, _ int) (*http.Response, error) {
	u.calls = append(u.calls, accountID)
	if accountID == 1 {
		status := http.StatusServiceUnavailable
		if u.oauth {
			status = http.StatusTooManyRequests
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": []string{"315"}, "Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`))}, nil
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"output":"ok","data":[{"object":"embedding","index":0,"embedding":[0.1]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`))}, nil
}
func TestBatch4HTTPEntryRetryAfterLoggingMatchesOfficialPropagation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, search := range []bool{false, true} {
		t.Run(fmt.Sprintf("search=%t", search), func(t *testing.T) {
			repo := &openAIWSFailoverHandlerAccountRepoStub{}
			for i := 1; i <= 2; i++ {
				account := newPinnedCodexAccount(int64(i), service.StatusActive, true, false)
				account.Concurrency = 0
				if search {
					account.Type = service.AccountTypeOAuth
					account.Credentials = map[string]any{"access_token": "fixture-oauth", "chatgpt_account_id": "fixture-account"}
				}
				repo.accounts = append(repo.accounts, account)
			}
			cfg := &config.Config{RunMode: config.RunModeSimple}
			upstream := &batch4HTTPRetryLogUpstream{oauth: search}
			usage := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 4)}
			billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billing.Stop)
			gateway := service.NewOpenAIGatewayService(repo, usage, nil, nil, nil, nil, nil, cfg, nil, nil, service.NewBillingService(cfg, nil), service.NewRateLimitService(repo, nil, cfg, nil, nil), billing, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(nil), billing, &service.APIKeyService{}, nil, nil, nil, nil, cfg)
			h.maxAccountSwitches = 2
			core, logs := observer.New(zap.WarnLevel)
			ctx := logger.IntoContext(context.Background(), zap.New(core))
			path, body := "/v1/embeddings", `{"model":"text-embedding-3-small","input":"hello"}`
			if search {
				path, body = "/v1/alpha/search", `{"model":"gpt-5.6-sol","commands":{"search_query":[{"q":"fixture"}]}}`
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
			group := &service.Group{ID: 42, Platform: service.PlatformOpenAI}
			c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 1, GroupID: &group.ID, Group: group, User: &service.User{ID: 2}})
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 2})
			if search {
				h.AlphaSearch(c)
			} else {
				h.Embeddings(c)
			}
			require.Equal(t, []int64{1, 2}, upstream.calls)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			if search {
				batch4RequireRetryAfterLog(t, logs, "openai_alpha_search.upstream_failover_switching")
			} else {
				entries := logs.FilterMessage("openai_embeddings.upstream_failover_switching").All()
				require.Len(t, entries, 1)
				for _, field := range entries[0].Context {
					require.NotEqual(t, "upstream_retry_after", field.Key, "official ordinary API-key failover does not populate this optional field")
				}
			}
		})
	}
}

func TestBatch4NativeBareErrorIsNotBilledPerRequest(t *testing.T) {
	repo := newWSGroupPricingAPIKeyRepoStub(1)
	repo.apiKey.User.Balance = 100
	keyService := newWSGroupPricingAPIKeyService(repo)
	bills := &compatStreamUsageBillingRepo{}
	cache := &wsLogicalTurnReservationProbe{preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)}}
	price := 0.5
	got := runOpenAIResponsesWebSocketUsageLogCase(t, openAIResponsesWSUsageLogCase{
		firstPayload: wsGroupPricingFirst, secondPayload: wsGroupPricingSecond, ingressMode: service.OpenAIWSIngressModeCtxPool,
		nativeFirstBareError: true, perRequestPrice: &price,
		standardMode: true, standardInflight: true, apiKeyService: keyService, apiKeyCredential: wsGroupPricingKey,
		standardBillingCache: cache, standardBillingRepo: bills,
	})
	require.Len(t, got.upstreamPayloads, 2, "full input retry reaches the same upstream connection")
	require.Len(t, got.clientEvents, 2)
	require.Equal(t, "error", gjson.GetBytes(got.clientEvents[0], "type").String())
	require.Equal(t, "response.completed", gjson.GetBytes(got.clientEvents[1], "type").String())
	require.Len(t, got.logs, 1, "the failed generation must not be recorded as a billable success")
	require.Equal(t, "resp_usage_e2e_2", got.logs[0].RequestID)
	bills.mu.Lock()
	commands := append([]*service.UsageBillingCommand(nil), bills.commands...)
	bills.mu.Unlock()
	require.Len(t, commands, 1, "only the successful retry may be charged")
	require.InDelta(t, price, commands[0].BalanceCost, 1e-10, "the successful request uses configured per-request pricing")
	require.Eventually(t, func() bool { return cache.count() == 0 }, time.Second, 10*time.Millisecond)
}
