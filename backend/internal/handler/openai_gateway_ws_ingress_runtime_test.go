//go:build unit

package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type wsIdleFixture struct {
	server   *httptest.Server
	gateway  *service.OpenAIGatewayService
	cfg      *config.Config
	budget   *pkghttputil.BodyMemoryBudget
	done     chan struct{}
	acquired atomic.Int32
	leaseMax atomic.Int32
	cache    *concurrencyCacheMock
}

func newWSIdleFixture(t *testing.T, b int64) *wsIdleFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &wsIdleFixture{done: make(chan struct{}, 32)}
	f.cfg = &config.Config{RunMode: config.RunModeSimple}
	f.cfg.Gateway.RequestBodyMemoryBudgetBytes = b
	f.cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 64 << 20
	f.cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 30
	f.cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey = 64
	f.cache = &concurrencyCacheMock{acquireIngressLeaseFn: func(_ context.Context, _ int64, max int, _ string) (bool, error) {
		f.acquired.Add(1)
		f.leaseMax.Store(int32(max))
		return true, nil
	}}
	concurrency := service.NewConcurrencyService(f.cache)
	f.gateway = service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, f.cfg, nil, concurrency, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	f.budget = f.gateway.RequestBodyMemoryBudget()
	t.Cleanup(f.gateway.CloseOpenAIWSPool)
	h := &OpenAIGatewayHandler{cfg: f.cfg, gatewayService: f.gateway, billingCacheService: &service.BillingCacheService{}, apiKeyService: &service.APIKeyService{}, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second)}
	router := gin.New()
	router.Use(middleware.RequestBodyLimit(64<<20, f.budget))
	apiKey := &service.APIKey{ID: 101, User: &service.User{ID: 201, Status: service.StatusActive}}
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		router.GET(path, func(c *gin.Context) {
			c.Set(string(middleware.ContextKeyAPIKey), apiKey)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 201, Concurrency: 1})
			h.ResponsesWebSocket(c)
		})
	}
	router.POST("/http-body", func(c *gin.Context) {
		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.String(http.StatusOK, "%d", len(body))
	})
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(w, r)
		f.done <- struct{}{}
	}))
	t.Cleanup(f.server.Close)
	return f
}

func (f *wsIdleFixture) dial(path string, opts ...*coderws.DialOptions) (*coderws.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var opt *coderws.DialOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	return coderws.Dial(ctx, "ws"+strings.TrimPrefix(f.server.URL, "http")+path, opt)
}

func (f *wsIdleFixture) httpProgress(t *testing.T) {
	t.Helper()
	const body = "synthetic HTTP body"
	resp, err := f.server.Client().Post(f.server.URL+"/http-body", "text/plain", strings.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	wsBodyBudgetWaitDone(t, f.done)
}

// The actual authenticated handler must admit twelve simultaneous idle sockets
// and still allow ordinary HTTP to progress using the same budget.
func runWSIdleConnections(t *testing.T, b int64, sample ...func()) {
	t.Helper()
	f := newWSIdleFixture(t, b)
	var conns []*coderws.Conn
	defer func() {
		for _, conn := range conns {
			_ = conn.CloseNow()
		}
	}()
	for i := 0; i < 12; i++ {
		conn, resp, err := f.dial("/v1/responses")
		require.NoError(t, err, "connection %d", i+1)
		conns = append(conns, conn)
		require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
		require.Equal(t, strconv.FormatInt(64<<20, 10), resp.Header.Get("x-codex-websocket-max-message-bytes"))
	}
	require.Eventually(t, func() bool {
		v, err := f.gateway.WSIngressRuntimeStatus()
		return err == nil && v.OpenConnections == 12 && v.WaitingFirstMessage == 12
	}, time.Second, time.Millisecond)
	require.Equal(t, int32(12), f.acquired.Load())
	require.Equal(t, int64(12<<20), f.budget.Snapshot().WSUsed)
	f.httpProgress(t)
	for _, record := range sample {
		record()
	}
	for _, conn := range conns {
		_ = conn.CloseNow()
	}
	for range conns {
		wsBodyBudgetWaitDone(t, f.done)
	}
	require.Equal(t, int32(12), atomic.LoadInt32(&f.cache.releaseIngressCalled))
	status, err := f.gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Zero(t, status.OpenConnections)
	require.Zero(t, status.WaitingFirstMessage)
	require.Zero(t, status.BudgetUsedBytes)
	require.Zero(t, status.WSBudgetUsedBytes)
}

func TestOpenAIResponsesWebSocketTwelveIdleConnections(t *testing.T) {
	runWSIdleConnections(t, 3<<30)
}

func TestOpenAIWSIdleConnectionsLocalMeasure(t *testing.T) {
	if os.Getenv("SUB2API_WS_BODY_MEMORY_MEASURE") != "1" {
		t.Skip("explicit bounded CI measurement only")
	}
	root := wsMeasureCgroup(t)
	require.Equal(t, strconv.FormatInt(wsMeasureLimit, 10), wsMeasureCgroupValue(t, root, "memory.max"))
	require.Equal(t, "0", wsMeasureCgroupValue(t, root, "memory.swap.max"))
	cpu := strings.Fields(wsMeasureCgroupValue(t, root, "cpu.max"))
	require.Len(t, cpu, 2)
	require.Equal(t, cpu[1], cpu[0])
	require.Equal(t, 1, runtime.GOMAXPROCS(0))
	sampler := &wsMeasureSampler{}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				sampler.sample()
			case <-stop:
				return
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()
	sampler.sample()
	runWSIdleConnections(t, wsMeasureB, sampler.sample)
	sampler.sample()
	peak, err := strconv.ParseInt(wsMeasureCgroupValue(t, root, "memory.peak"), 10, 64)
	require.NoError(t, err)
	require.Less(t, peak, wsMeasureLimit)
	events := wsMeasureCgroupValue(t, root, "memory.events")
	require.Contains(t, "\n"+events+"\n", "\noom 0\n")
	require.Contains(t, "\n"+events+"\n", "\noom_kill 0\n")
	heap, rss, _ := sampler.peak()
	t.Logf("WS_IDLE cgroup_peak_bytes=%d heap_peak_bytes=%d rss_peak_bytes=%d events=%q", peak, heap, rss, events)
}

type wsIngressHandlerSettingsRepo struct {
	service.SettingRepository
	raw string
}

func (r *wsIngressHandlerSettingsRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	if r.raw == "" {
		return map[string]string{}, nil
	}
	return map[string]string{service.SettingKeyWSIngressSettings: r.raw}, nil
}
func (r *wsIngressHandlerSettingsRepo) GetValue(context.Context, string) (string, error) {
	return "", errors.New("fixture does not configure logging")
}
func (r *wsIngressHandlerSettingsRepo) Set(_ context.Context, key, value string) error {
	if key != service.SettingKeyWSIngressSettings {
		return errors.New("unexpected setting")
	}
	r.raw = value
	return nil
}

func TestOpenAIResponsesWebSocketIngressPauseBeforeLease(t *testing.T) {
	f := newWSIdleFixture(t, 3<<30)
	repo := &wsIngressHandlerSettingsRepo{}
	ops := service.NewOpsService(nil, repo, f.cfg, nil, nil, nil, nil, f.gateway, nil, nil, nil)
	conn, resp, err := f.dial("/v1/responses")
	require.NoError(t, err)
	defer conn.CloseNow()
	require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
	require.Eventually(t, func() bool { v, e := f.gateway.WSIngressRuntimeStatus(); return e == nil && v.WaitingFirstMessage == 1 }, time.Second, time.Millisecond)
	paused := false
	_, err = ops.SaveWSIngressSettings(context.Background(), service.WSIngressOverrides{Enabled: &paused, BudgetMode: "inherit"})
	require.NoError(t, err)
	for _, path := range []string{"/v1/responses", "/responses", "/backend-api/codex/responses"} {
		c, r, e := f.dial(path)
		require.Error(t, e)
		require.Nil(t, c)
		require.NotNil(t, r)
		require.Equal(t, http.StatusUpgradeRequired, r.StatusCode)
		_ = r.Body.Close()
		wsBodyBudgetWaitDone(t, f.done)
	}
	require.Equal(t, int32(1), f.acquired.Load())
	current, err := f.gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.False(t, current.Enabled)
	require.Equal(t, int64(1), current.OpenConnections)
	f.httpProgress(t)
	_, err = ops.SaveWSIngressSettings(context.Background(), service.WSIngressOverrides{BudgetMode: "inherit"})
	require.NoError(t, err)
	newConn, r, err := f.dial("/v1/responses")
	require.NoError(t, err)
	defer newConn.CloseNow()
	require.Equal(t, http.StatusSwitchingProtocols, r.StatusCode)
	_ = newConn.CloseNow()
	_ = conn.CloseNow()
	wsBodyBudgetWaitDone(t, f.done)
	wsBodyBudgetWaitDone(t, f.done)
	require.Zero(t, f.budget.Snapshot().Used)
}

func TestOpenAIWSIngressFirstReadCloseSemantics(t *testing.T) {
	for _, tc := range []struct {
		name           string
		b, limit, size int64
		compression    coderws.CompressionMode
		want           coderws.StatusCode
	}{
		{"budget", 2 << 20, 64 << 20, 2 << 20, coderws.CompressionContextTakeover, coderws.StatusTryAgainLater},
		{"exact_limit", 1 << 30, 1 << 20, 1 << 20, coderws.CompressionContextTakeover, coderws.StatusPolicyViolation},
		{"compressed_over_limit", 1 << 30, 1 << 20, (1 << 20) + 1, coderws.CompressionContextTakeover, coderws.StatusMessageTooBig},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWSIdleFixture(t, tc.b)
			f.cfg.Gateway.OpenAIWS.ClientReadLimitBytes = tc.limit
			conn, resp, err := f.dial("/v1/responses", &coderws.DialOptions{CompressionMode: tc.compression})
			require.NoError(t, err)
			defer conn.CloseNow()
			require.Equal(t, http.StatusSwitchingProtocols, resp.StatusCode)
			require.Contains(t, resp.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// Intentionally invalid JSON for the exact limit: reaching JSON validation
			// proves it passed both compressed-byte and body-memory limits.
			err = conn.Write(ctx, coderws.MessageText, []byte(strings.Repeat("x", int(tc.size))))
			if coderws.CloseStatus(err) == -1 {
				_, _, err = conn.Read(ctx)
			}
			require.Equal(t, tc.want, coderws.CloseStatus(err), "%v", err)
			wsBodyBudgetWaitDone(t, f.done)
			status, err := f.gateway.WSIngressRuntimeStatus()
			require.NoError(t, err)
			require.Zero(t, status.WSBudgetUsedBytes)
			require.Zero(t, status.OpenConnections)
			if tc.want == coderws.StatusTryAgainLater {
				require.Equal(t, uint64(1), status.WSBudgetDeniedTotal)
			} else {
				require.Zero(t, status.WSBudgetDeniedTotal)
			}
		})
	}
}

func TestOpenAIWSIngressNewHandshakeSettingsFrozen(t *testing.T) {
	f := newWSIdleFixture(t, 3<<30)
	repo := &wsIngressHandlerSettingsRepo{}
	ops := service.NewOpsService(nil, repo, f.cfg, nil, nil, nil, nil, f.gateway, nil, nil, nil)
	old, resp, err := f.dial("/v1/responses", &coderws.DialOptions{CompressionMode: coderws.CompressionContextTakeover})
	require.NoError(t, err)
	defer old.CloseNow()
	require.Equal(t, strconv.FormatInt(64<<20, 10), resp.Header.Get("x-codex-websocket-max-message-bytes"))
	require.Equal(t, int32(64), f.leaseMax.Load())
	limit := int64(1 << 20)
	keyLimit := 16
	timeout := 60
	_, err = ops.SaveWSIngressSettings(context.Background(), service.WSIngressOverrides{BudgetMode: "inherit", ClientReadLimitBytes: &limit, MaxIngressConnectionsPerAPIKey: &keyLimit, FirstMessageTimeoutSeconds: &timeout})
	require.NoError(t, err)
	fresh, resp, err := f.dial("/v1/responses", &coderws.DialOptions{CompressionMode: coderws.CompressionContextTakeover})
	require.NoError(t, err)
	defer fresh.CloseNow()
	require.Equal(t, strconv.FormatInt(limit, 10), resp.Header.Get("x-codex-websocket-max-message-bytes"))
	require.Equal(t, int32(16), f.leaseMax.Load())
	body := []byte(strings.Repeat("x", int(limit)+1))
	for _, tc := range []struct {
		conn *coderws.Conn
		want coderws.StatusCode
	}{{old, coderws.StatusPolicyViolation}, {fresh, coderws.StatusMessageTooBig}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := tc.conn.Write(ctx, coderws.MessageText, body)
		if coderws.CloseStatus(err) == -1 {
			_, _, err = tc.conn.Read(ctx)
		}
		cancel()
		require.Equal(t, tc.want, coderws.CloseStatus(err), "%v", err)
		wsBodyBudgetWaitDone(t, f.done)
	}
	require.Zero(t, f.budget.Snapshot().Used)
}

func TestOpenAIWSIngressFirstTimeoutOnlyChangesNewConnection(t *testing.T) {
	f := newWSIdleFixture(t, 3<<30)
	ops := service.NewOpsService(nil, &wsIngressHandlerSettingsRepo{}, f.cfg, nil, nil, nil, nil, f.gateway, nil, nil, nil)
	old, _, err := f.dial("/v1/responses")
	require.NoError(t, err)
	defer old.CloseNow()
	require.Eventually(t, func() bool { v, e := f.gateway.WSIngressRuntimeStatus(); return e == nil && v.WaitingFirstMessage == 1 }, time.Second, time.Millisecond)
	one := 1
	_, err = ops.SaveWSIngressSettings(context.Background(), service.WSIngressOverrides{BudgetMode: "inherit", FirstMessageTimeoutSeconds: &one})
	require.NoError(t, err)
	fresh, _, err := f.dial("/v1/responses")
	require.NoError(t, err)
	defer fresh.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = fresh.Read(ctx)
	var closeErr coderws.CloseError
	require.ErrorAs(t, err, &closeErr)
	require.Equal(t, coderws.StatusPolicyViolation, closeErr.Code)
	require.Equal(t, "missing first response.create message", closeErr.Reason)
	wsBodyBudgetWaitDone(t, f.done)
	status, err := f.gateway.WSIngressRuntimeStatus()
	require.NoError(t, err)
	require.Equal(t, int64(1), status.OpenConnections)
	require.Equal(t, int64(1), status.WaitingFirstMessage)
	require.NoError(t, old.Write(ctx, coderws.MessageText, []byte("invalid JSON")))
	_, _, err = old.Read(ctx)
	require.ErrorAs(t, err, &closeErr)
	require.Equal(t, coderws.StatusPolicyViolation, closeErr.Code)
	require.Equal(t, "invalid JSON payload", closeErr.Reason)
	wsBodyBudgetWaitDone(t, f.done)
	require.Zero(t, f.budget.Snapshot().Used)
}
