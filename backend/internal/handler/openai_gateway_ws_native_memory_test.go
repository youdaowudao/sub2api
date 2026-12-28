//go:build unit

package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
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
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type nativeMemoryObserved struct {
	transport string
	bytes     int64
	digest    [32]byte
	images    [][32]byte
	body      []byte // Only captured by the small moderation test.
	id        string
	complete  chan int
}

const (
	nativeMemoryReply = iota
	nativeMemoryInterrupt
	nativeMemoryReplyThenClose
	nativeMemoryCyberPolicy
	nativeMemorySafetyPolicy
	nativeMemoryPartial
	nativeMemoryRateLimit
	nativeMemoryEscapedRateLimit
)

type nativeMemoryUpstream struct {
	ctx          context.Context
	observed     chan nativeMemoryObserved
	turns        atomic.Int64
	captureSmall bool
}

func (u *nativeMemoryUpstream) observe(r io.Reader, transport string, images [][32]byte) (nativeMemoryObserved, error) {
	var body []byte
	if u.captureSmall {
		var err error
		body, err = io.ReadAll(io.LimitReader(r, (64<<10)+1))
		if err != nil {
			return nativeMemoryObserved{}, err
		}
		if len(body) > 64<<10 {
			return nativeMemoryObserved{}, fmt.Errorf("oversized small moderation fixture")
		}
		r = bytes.NewReader(body)
	}
	hash := sha256.New()
	n, err := io.Copy(hash, r)
	if err != nil {
		return nativeMemoryObserved{}, err
	}
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	obs := nativeMemoryObserved{transport: transport, bytes: n, digest: digest, images: images, body: body, id: fmt.Sprintf("resp_native_mem_%d", u.turns.Add(1)), complete: make(chan int, 1)}
	select {
	case u.observed <- obs:
		return obs, nil
	case <-u.ctx.Done():
		return nativeMemoryObserved{}, u.ctx.Err()
	}
}

func nativeMemoryCompleted(id string) string {
	return fmt.Sprintf(`{"type":"response.completed","response":{"id":%q,"model":"gpt-5.1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"done","annotations":[]}]}],"usage":{"input_tokens":2,"output_tokens":1}}}`, id)
}

func nativeMemoryCyberFailed(id string) string {
	return fmt.Sprintf(`{"type":"response.failed","response":{"id":%q,"model":"gpt-5.1","error":{"code":"cyber_policy","message":"synthetic upstream policy"},"usage":{"input_tokens":2,"output_tokens":1}}}`, id)
}

func nativeMemorySafetyFailed(id string) string {
	return fmt.Sprintf(`{"type":"response.failed","response":{"id":%q,"model":"gpt-5.1","error":{"type":"invalid_request_error","code":"invalid_prompt","message":"Your prompt was flagged as potentially violating our usage policy."},"usage":{"input_tokens":2,"output_tokens":1}}}`, id)
}

func (u *nativeMemoryUpstream) serveWS(w http.ResponseWriter, r *http.Request) {
	conn, err := coderws.Accept(w, r, &coderws.AcceptOptions{CompressionMode: coderws.CompressionDisabled})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(256 << 20)
	for {
		_, reader, err := conn.Reader(u.ctx)
		if err != nil {
			return
		}
		obs, err := u.observe(reader, "ws", nil)
		if err != nil {
			return
		}
		var action int
		select {
		case action = <-obs.complete:
			if action == nativeMemoryInterrupt {
				_ = conn.Close(coderws.StatusInternalError, "synthetic upstream interruption")
				return
			}
		case <-u.ctx.Done():
			return
		}
		if action == nativeMemoryPartial {
			if err := conn.Write(u.ctx, coderws.MessageText, []byte(`{"type":"response.output_text.delta","delta":"partial"}`)); err != nil {
				return
			}
			select {
			case action = <-obs.complete:
			case <-u.ctx.Done():
				return
			}
		}
		event := nativeMemoryCompleted(obs.id)
		if action == nativeMemoryCyberPolicy {
			event = nativeMemoryCyberFailed(obs.id)
		} else if action == nativeMemorySafetyPolicy {
			event = nativeMemorySafetyFailed(obs.id)
		} else if action == nativeMemoryRateLimit || action == nativeMemoryEscapedRateLimit {
			message := strings.Repeat("a", 1024)
			if action == nativeMemoryEscapedRateLimit {
				message = strings.Repeat(`\u0061`, 1024)
			}
			event = fmt.Sprintf(`{"type":"response.failed","response":{"id":%q,"model":"gpt-5.1","status":"failed","error":{"code":"rate_limit_exceeded","message":"%s"},"usage":{"input_tokens":7,"output_tokens":3}}}`, obs.id, message)
		}
		if err := conn.Write(u.ctx, coderws.MessageText, []byte(event)); err != nil {
			return
		}
		if action == nativeMemoryReplyThenClose {
			_ = conn.Close(coderws.StatusNormalClosure, "synthetic idle upstream close")
			return
		}
	}
}

func (u *nativeMemoryUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	defer req.Body.Close()
	// The first-frame bridge case uses the small fixture. Verify that its
	// transformed JSON still contains every image, without retaining large
	// native frames in the upstream test double.
	body, err := io.ReadAll(io.LimitReader(req.Body, (8<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(body) > 8<<20 || !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("invalid or oversized HTTP diagnostic fixture")
	}
	obs, err := u.observe(bytes.NewReader(body), "http", nativeMemoryImages(body))
	if err != nil {
		return nil, err
	}
	event := nativeMemoryCompleted(obs.id)
	select {
	case action := <-obs.complete:
		if action == nativeMemoryInterrupt {
			return nil, io.ErrUnexpectedEOF
		}
		if action == nativeMemoryCyberPolicy {
			event = nativeMemoryCyberFailed(obs.id)
		}
	case <-u.ctx.Done():
		return nil, u.ctx.Err()
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + event + "\n\n"))}, nil
}

func nativeMemoryImages(body []byte) [][32]byte {
	var hashes [][32]byte
	gjson.GetBytes(body, "input").ForEach(func(_, item gjson.Result) bool {
		item.Get("content").ForEach(func(_, content gjson.Result) bool {
			if content.Get("type").String() == "input_image" {
				hashes = append(hashes, sha256.Sum256([]byte(content.Get("image_url").String())))
			}
			return true
		})
		return true
	})
	return hashes
}

func (u *nativeMemoryUpstream) DoWithTLS(req *http.Request, p string, a int64, c int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, p, a, c)
}

// Use the real handler, its existing middleware and the same account/usage
// stubs as the HTTP bridge measurement. All sockets stay on loopback.
type nativeMemoryHarness struct {
	ctx            context.Context
	budget         *pkghttputil.BodyMemoryBudget
	sampler        *wsMeasureSampler
	upstream       *nativeMemoryUpstream
	server         *httptest.Server
	done           chan struct{}
	usage          *openAIWSUsageHandlerUsageLogRepoStub
	slots          *concurrencyCacheMock
	moderationRepo *contentModerationHandlerTestRepo
}

type nativeMemoryHarnessOptions struct {
	rateLimits     *openAIWSFailoverHandlerAccountRepoStub
	ingressMode    string
	moderation     bool
	moderationGate *nativeMemoryModerationGate
	settingsGate   *nativeMemoryModerationSettingsGate
}

type nativeMemoryModerationGate struct {
	started chan struct{}
	release chan struct{}
}

type nativeMemoryModerationSettingsGate struct {
	armed   chan struct{}
	release chan struct{}
}

type nativeMemoryModerationSettingRepo struct {
	*contentModerationHandlerSettingRepo
	gate *nativeMemoryModerationSettingsGate
}

func (r *nativeMemoryModerationSettingRepo) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	// Keep the moderation runtime snapshot empty before the refusal. Its
	// existing pre-request check fails open when configuration is unavailable.
	select {
	case <-r.gate.armed:
	default:
		return nil, fmt.Errorf("synthetic moderation settings unavailable before refusal")
	}
	select {
	case <-r.gate.release:
		return r.contentModerationHandlerSettingRepo.GetMultiple(ctx, keys)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type nativeMemoryModerationRepo struct {
	*contentModerationHandlerTestRepo
	gate *nativeMemoryModerationGate
}

func (r *nativeMemoryModerationRepo) CreateLog(ctx context.Context, log *service.ContentModerationLog) error {
	if r.gate != nil {
		select {
		case r.gate.started <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-r.gate.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return r.contentModerationHandlerTestRepo.CreateLog(ctx, log)
}

func newNativeMemoryHarness(t *testing.T, total, ws, connection, user, readLimit, bridgeAt int64, options ...nativeMemoryHarnessOptions) *nativeMemoryHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	budget := pkghttputil.NewBodyMemoryBudgetWithLimits(total, ws, connection, user)
	upstream := &nativeMemoryUpstream{ctx: ctx, observed: make(chan nativeMemoryObserved, 16)}
	var moderationRepo *contentModerationHandlerTestRepo
	var moderationService *service.ContentModerationService
	var settingService *service.SettingService
	mode := service.OpenAIWSIngressModePassthrough
	if len(options) > 0 && options[0].ingressMode != "" {
		mode = options[0].ingressMode
	}
	if len(options) > 0 && options[0].moderation {
		upstream.captureSmall = true
		settings := &contentModerationHandlerSettingRepo{values: map[string]string{service.SettingKeyRiskControlEnabled: "true"}}
		moderationRepo = &contentModerationHandlerTestRepo{}
		var moderationSettings service.SettingRepository = settings
		if options[0].settingsGate != nil {
			moderationSettings = &nativeMemoryModerationSettingRepo{contentModerationHandlerSettingRepo: settings, gate: options[0].settingsGate}
		}
		moderationService = service.NewContentModerationService(moderationSettings, &nativeMemoryModerationRepo{contentModerationHandlerTestRepo: moderationRepo, gate: options[0].moderationGate}, nil, nil, nil, nil, nil, nil)
		settingService = service.NewSettingService(settings, nil)
	}
	upstreamServer := httptest.NewServer(http.HandlerFunc(upstream.serveWS))
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.RequestBodyMemoryBudgetBytes = total
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = readLimit
	cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 60
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 30
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 90
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 90
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 90
	cfg.Gateway.OpenAIWS.HTTPBridgeEnabled = bridgeAt > 0
	cfg.Gateway.OpenAIWS.HTTPBridgeThresholdBytes = bridgeAt
	groupID := int64(4201)
	account := service.Account{ID: 9901, Name: "native-memory-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 8, Credentials: map[string]any{"api_key": "fixture-only", "base_url": upstreamServer.URL}, Extra: map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": mode}}
	var accountRepo service.AccountRepository = &openAIWSUsageHandlerAccountRepoStub{account: account}
	var rateLimits *service.RateLimitService
	if len(options) > 0 && options[0].rateLimits != nil {
		options[0].rateLimits.accounts = []service.Account{account}
		accountRepo = options[0].rateLimits
		rateLimits = service.NewRateLimitService(accountRepo, nil, cfg, nil, nil)
	}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	cache := &concurrencyCacheMock{acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }, acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }}
	concurrency := service.NewConcurrencyService(cache)
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 64)}
	gateway := service.NewOpenAIGatewayService(accountRepo, usageRepo, nil, nil, nil, nil, nil, cfg, nil, concurrency, service.NewBillingService(cfg, nil), rateLimits, billingCache, upstream, &service.DeferredService{}, nil, nil, nil, nil, nil, settingService, nil)
	handler := &OpenAIGatewayHandler{cfg: cfg, contentModerationService: moderationService, gatewayService: gateway, billingCacheService: billingCache, apiKeyService: &service.APIKeyService{}, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second)}
	done := make(chan struct{}, 64)
	router := gin.New()
	router.Use(middleware.RequestBodyLimit(readLimit, budget))
	router.GET("/v1/responses", func(c *gin.Context) {
		userID, _ := strconv.ParseInt(c.GetHeader("X-Fixture-User"), 10, 64)
		apiKey := &service.APIKey{ID: userID + 10000, UserID: userID, GroupID: &groupID, User: &service.User{ID: userID, Status: service.StatusActive}}
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 8})
		handler.ResponsesWebSocket(c)
	})
	router.POST("/http-body", func(c *gin.Context) {
		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.String(http.StatusOK, "%d:%x", len(body), sha256.Sum256(body))
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		router.ServeHTTP(w, r)
		if r.Method == http.MethodGet {
			done <- struct{}{}
		}
	}))
	sampler := &wsMeasureSampler{budget: budget}
	var sampleWG sync.WaitGroup
	sampleWG.Add(1)
	go func() {
		defer sampleWG.Done()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sampler.sample()
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		server.Close()
		upstreamServer.Close()
		sampleWG.Wait()
		gateway.CloseOpenAIWSPool()
		billingCache.Stop()
		if moderationService != nil {
			moderationService.Stop()
		}
	})
	return &nativeMemoryHarness{ctx: ctx, budget: budget, sampler: sampler, upstream: upstream, server: server, done: done, usage: usageRepo, slots: cache, moderationRepo: moderationRepo}
}

func (h *nativeMemoryHarness) dial(t *testing.T, user int, thread string, expectedStatus int) *coderws.Conn {
	t.Helper()
	conn, resp, err := coderws.Dial(h.ctx, "ws"+strings.TrimPrefix(h.server.URL, "http")+"/v1/responses", &coderws.DialOptions{CompressionMode: coderws.CompressionDisabled, HTTPHeader: http.Header{"Thread-Id": {thread}, "X-Fixture-User": {strconv.Itoa(user)}}})
	if conn != nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
	}
	require.NotNil(t, resp)
	require.Equal(t, expectedStatus, resp.StatusCode)
	if expectedStatus != http.StatusSwitchingProtocols {
		require.Error(t, err)
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
		return nil
	}
	require.NoError(t, err)
	return conn
}

func (h *nativeMemoryHarness) waitDone(t *testing.T) {
	t.Helper()
	select {
	case <-h.done:
	case <-time.After(30 * time.Second):
		t.Fatal("gateway handler did not exit")
	case <-h.ctx.Done():
		t.Fatal(h.ctx.Err())
	}
}

func (h *nativeMemoryHarness) close(t *testing.T, conn *coderws.Conn) {
	t.Helper()
	_ = conn.CloseNow()
	h.waitDone(t)
}

func (h *nativeMemoryHarness) readClose(t *testing.T, conn *coderws.Conn) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	_, _, err := conn.Read(ctx)
	require.Error(t, err)
	require.NotErrorIs(t, err, context.DeadlineExceeded)
	return err
}

func (h *nativeMemoryHarness) observe(t *testing.T) nativeMemoryObserved {
	t.Helper()
	select {
	case obs := <-h.upstream.observed:
		return obs
	case <-h.done:
		t.Fatalf("gateway exited before the upstream received the frame: %+v", h.budget.Snapshot())
	case <-time.After(90 * time.Second):
		t.Fatalf("upstream did not receive frame: %+v", h.budget.Snapshot())
	case <-h.ctx.Done():
		t.Fatal(h.ctx.Err())
	}
	return nativeMemoryObserved{}
}

func (h *nativeMemoryHarness) complete(t *testing.T, conn *coderws.Conn, obs nativeMemoryObserved) {
	t.Helper()
	h.readCompleted(t, conn, obs, nativeMemoryReply)
}

func (h *nativeMemoryHarness) readCompleted(t *testing.T, conn *coderws.Conn, obs nativeMemoryObserved, action int) {
	t.Helper()
	obs.complete <- action
	ctx, cancel := context.WithTimeout(h.ctx, 90*time.Second)
	defer cancel()
	for {
		_, event, err := conn.Read(ctx)
		require.NoError(t, err)
		if gjson.GetBytes(event, "type").String() == "response.completed" {
			require.Equal(t, obs.id, gjson.GetBytes(event, "response.id").String())
			return
		}
	}
}

func (h *nativeMemoryHarness) failCyber(t *testing.T, conn *coderws.Conn, obs nativeMemoryObserved) {
	t.Helper()
	h.readFailed(t, conn, obs, nativeMemoryCyberPolicy)
}

func (h *nativeMemoryHarness) readFailed(t *testing.T, conn *coderws.Conn, obs nativeMemoryObserved, action int) {
	t.Helper()
	obs.complete <- action
	ctx, cancel := context.WithTimeout(h.ctx, 30*time.Second)
	defer cancel()
	for {
		_, event, err := conn.Read(ctx)
		require.NoError(t, err)
		switch gjson.GetBytes(event, "type").String() {
		case "response.failed":
			require.Equal(t, obs.id, gjson.GetBytes(event, "response.id").String())
			return
		case "response.completed", "response.done":
			t.Fatal("the synthetic blocked generation completed")
		}
	}
}

func (h *nativeMemoryHarness) httpProbe(t *testing.T, large bool) {
	t.Helper()
	size := 256 << 10
	if large {
		size = 64 << 20
	}
	body := bytes.Repeat([]byte{'H'}, size)
	req, err := http.NewRequestWithContext(h.ctx, http.MethodPost, h.server.URL+"/http-body", bytes.NewReader(body))
	require.NoError(t, err)
	resp, err := h.server.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	output, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, fmt.Sprintf("%d:%x", len(body), sha256.Sum256(body)), string(output))
}

func nativeMemoryFrame(previous string, images, imageBytes int, literal bool) []byte {
	out := make([]byte, 0, images*(imageBytes+128)+2048)
	out = append(out, `{"type":"response.create","model":"gpt-5.1","store":false,"stream":true,"instructions":"`...)
	out = append(out, strings.Repeat("a", 1200)...)
	out = append(out, `"`...)
	if previous != "" {
		out = fmt.Appendf(out, `,"previous_response_id":%q`, previous)
	} else if images == 0 {
		out = append(out, `,"generate":false`...)
	}
	out = append(out, `,"input":[`...)
	if literal {
		out = append(out, `{"type":"message","role":"user","content":"ordinary documentation: compaction_trigger and compaction_trigger"}`...)
	}
	for i := 0; i < images; i++ {
		if i > 0 || literal {
			out = append(out, ',')
		}
		out = wsMeasureAppendItem(out, wsMeasureItem{image: true, text: wsMeasureText{letter: byte('A' + i), size: imageBytes}})
	}
	return append(out, ']', '}')
}

func (h *nativeMemoryHarness) send(t *testing.T, conn *coderws.Conn, body []byte, expectedTransport string) nativeMemoryObserved {
	t.Helper()
	wantBytes, wantHash := int64(len(body)), sha256.Sum256(body)
	require.NoError(t, conn.Write(h.ctx, coderws.MessageText, body))
	obs := h.observe(t)
	require.Equal(t, expectedTransport, obs.transport)
	if expectedTransport == "ws" {
		require.Equal(t, wantBytes, obs.bytes)
		require.Equal(t, wantHash, obs.digest)
	} else {
		wantImages := nativeMemoryImages(body)
		require.NotEmpty(t, wantImages)
		require.Equal(t, wantImages, obs.images)
	}
	h.sampler.sample()
	t.Logf("WS_NATIVE_MEMORY forward transport=%s client_bytes=%d upstream_bytes=%d sha256=%x ledger=%+v", obs.transport, wantBytes, obs.bytes, obs.digest, h.budget.Snapshot())
	return obs
}

func (h *nativeMemoryHarness) prewarm(t *testing.T, conn *coderws.Conn) string {
	t.Helper()
	obs := h.send(t, conn, nativeMemoryFrame("", 0, 0, false), "ws")
	h.complete(t, conn, obs)
	return obs.id
}

func (h *nativeMemoryHarness) logPeaks(t *testing.T, name string, large bool) int64 {
	t.Helper()
	heap, rss, ledger := h.sampler.peak()
	inuse, total, gc := h.sampler.extraPeaks()
	t.Logf("WS_NATIVE_MEMORY case=%s large=%t mixed_process_heap_peak=%d mixed_process_heap_inuse_peak=%d mixed_process_rss_peak=%d ws_ledger_peak=%d total_ledger_peak=%d last_gc_count=%d", name, large, heap, inuse, rss, ledger, total, gc)
	return ledger
}

// This small real-handler RED is independent of the opt-in measurement.
// Its 4 MiB message can be read under an 11 MiB connection budget (including
// chunk rounding and the prewarm), but the old third full body copy and the
// literal-trigger full decode exceed that budget before the upstream write.
func TestWSNativeMemoryPassthroughWithinBudget(t *testing.T) {
	for _, literal := range []bool{false, true} {
		t.Run(fmt.Sprintf("literal_%t", literal), func(t *testing.T) {
			h := newNativeMemoryHarness(t, 64<<20, 48<<20, 11<<20, 32<<20, 8<<20, 15<<20)
			conn := h.dial(t, 1701, "budget-regression", 101)
			previous := h.prewarm(t, conn)
			body := nativeMemoryFrame(previous, 16, 256<<10, literal)
			require.Greater(t, len(body)*3, 11<<20)
			denied := h.budget.Snapshot().WSDenied
			obs := h.send(t, conn, body, "ws")
			h.complete(t, conn, obs)
			h.close(t, conn)
			require.Zero(t, h.budget.Snapshot().Used)
			require.Equal(t, denied, h.budget.Snapshot().WSDenied)
		})
	}
	t.Run("real_compaction", func(t *testing.T) {
		h := newNativeMemoryHarness(t, 64<<20, 48<<20, 11<<20, 32<<20, 8<<20, 15<<20)
		conn := h.dial(t, 1701, "compaction-budget-regression", 101)
		previous := h.prewarm(t, conn)
		base := nativeMemoryFrame(previous, 16, 256<<10, false)
		body := bytes.Replace(base, []byte(`"input":[`), []byte(`"input":[{"type":"compaction_trigger"},`), 1)
		// The independent expected wire only moves the trigger after the last
		// immutable item. This exercises the materialized owner at BeforeRequest,
		// with no room for another complete body copy.
		want := append(bytes.TrimSuffix(base, []byte("]}")), []byte(`,{"type":"compaction_trigger"}]}`)...)
		denied := h.budget.Snapshot().WSDenied
		require.NoError(t, conn.Write(h.ctx, coderws.MessageText, body))
		obs := h.observe(t)
		require.Equal(t, "ws", obs.transport)
		require.Equal(t, int64(len(want)), obs.bytes)
		require.Equal(t, sha256.Sum256(want), obs.digest)
		h.complete(t, conn, obs)
		h.close(t, conn)
		require.Zero(t, h.budget.Snapshot().Used)
		require.Equal(t, denied, h.budget.Snapshot().WSDenied)
	})
}

func TestWSNativeMemoryRejectsActualBudgetOverflow(t *testing.T) {
	h := newNativeMemoryHarness(t, 64<<20, 48<<20, 11<<20, 32<<20, 8<<20, 15<<20)
	conn := h.dial(t, 1701, "true-budget-overflow", 101)
	previous := h.prewarm(t, conn)
	body := nativeMemoryFrame(previous, 16, 448<<10, false)
	require.Less(t, len(body), 8<<20)
	require.Greater(t, len(body)*2, 11<<20)
	before := h.upstream.turns.Load()
	denied := h.budget.Snapshot().WSDenied
	err := conn.Write(h.ctx, coderws.MessageText, body)
	if err == nil {
		err = h.readClose(t, conn)
	}
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err), "expected an actual resource-limit close: %v", err)
	h.close(t, conn)
	require.Equal(t, before, h.upstream.turns.Load(), "true over-budget generation reached the upstream")
	require.Greater(t, h.budget.Snapshot().WSDenied, denied)
	require.Zero(t, h.budget.Snapshot().Used)
	h.dial(t, 1701, "true-budget-overflow", 426)
	h.waitDone(t)
	require.Zero(t, h.budget.Snapshot().Used)
}

// Sharing source owners must not skip the existing aggregate WS and per-user
// accounting. Each message fits alone, but while one turn awaits its terminal
// event the second read exceeds the selected aggregate limit.
func TestWSNativeMemoryRetainedTurnStillCountsAgainstAggregateLimits(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ws, user   int64
		secondUser int
	}{
		{"ws_total", 12 << 20, 32 << 20, 1702},
		{"same_user", 48 << 20, 12 << 20, 1701},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newNativeMemoryHarness(t, 64<<20, tc.ws, 11<<20, tc.user, 8<<20, 15<<20)
			first := h.dial(t, 1701, "aggregate-first", 101)
			prevFirst := h.prewarm(t, first)
			second := h.dial(t, tc.secondUser, "aggregate-second", 101)
			prevSecond := h.prewarm(t, second)
			active := h.send(t, first, nativeMemoryFrame(prevFirst, 16, 256<<10, false), "ws")
			before := h.upstream.turns.Load()
			denied := h.budget.Snapshot().WSDenied
			err := second.Write(h.ctx, coderws.MessageText, nativeMemoryFrame(prevSecond, 16, 256<<10, false))
			if err == nil {
				err = h.readClose(t, second)
			}
			require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err), "selected aggregate budget must reject the second frame: %v", err)
			rejected := h.budget.Snapshot().WSDenied
			require.Greater(t, rejected, denied)
			// A client may reconnect as soon as it sees the close frame, before
			// the rejected handler returns. The hint must already answer; a
			// refused handshake reservation would add another denial.
			h.dial(t, tc.secondUser, "aggregate-second", http.StatusUpgradeRequired)
			require.Equal(t, rejected, h.budget.Snapshot().WSDenied)
			h.close(t, second)
			h.waitDone(t) // both the rejected and the hinted handler returned
			require.Equal(t, before, h.upstream.turns.Load())
			h.complete(t, first, active)
			h.close(t, first)
			require.Zero(t, h.budget.Snapshot().Used)
			h.close(t, h.dial(t, tc.secondUser, "aggregate-second", 101))
			require.Zero(t, h.budget.Snapshot().Used)
		})
	}
}

// Only the pool shared with HTTP is exhausted: every WS limit still has room.
func TestWSNativeMemorySharedTotalRejectionHintsHTTPOnce(t *testing.T) {
	h := newNativeMemoryHarness(t, 16<<20, 16<<20, 16<<20, 16<<20, 8<<20, 15<<20)
	conn := h.dial(t, 1701, "shared-total", 101)
	httpCtx, releaseHTTP := pkghttputil.WithRequestBodyMemoryBudget(h.ctx, h.budget)
	defer releaseHTTP()
	before := h.budget.Snapshot()
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(httpCtx, before.Limit-before.Used-(64<<10)))
	err := conn.Write(h.ctx, coderws.MessageText, nativeMemoryFrame("", 8, 256<<10, false))
	if err == nil {
		err = h.readClose(t, conn)
	}
	require.Equal(t, coderws.StatusTryAgainLater, coderws.CloseStatus(err), "the shared total must reject the first frame: %v", err)
	h.close(t, conn)
	denied := h.budget.Snapshot().WSDenied
	require.Greater(t, denied, before.WSDenied)
	require.Zero(t, h.upstream.turns.Load())
	releaseHTTP()
	require.Zero(t, h.budget.Snapshot().Used)

	h.close(t, h.dial(t, 1701, "other-thread", 101))
	h.dial(t, 1701, "shared-total", http.StatusUpgradeRequired)
	h.waitDone(t)
	require.Equal(t, denied, h.budget.Snapshot().WSDenied, "the hint is not another memory rejection")
	h.close(t, h.dial(t, 1701, "shared-total", 101))
	require.Zero(t, h.budget.Snapshot().Used)
}

func TestWSNativeMemoryRetainedTurnStillCountsAgainstSharedHTTPBudget(t *testing.T) {
	h := newNativeMemoryHarness(t, 10<<20, 10<<20, 11<<20, 16<<20, 8<<20, 15<<20)
	conn := h.dial(t, 1701, "shared-budget", 101)
	previous := h.prewarm(t, conn)
	active := h.send(t, conn, nativeMemoryFrame(previous, 16, 256<<10, false), "ws")
	// The HTTP body is below its read limit, but together with the held
	// active WS turn it exceeds the common body memory budget.
	httpBody := bytes.Repeat([]byte{'H'}, 4<<20)
	req, err := http.NewRequestWithContext(h.ctx, http.MethodPost, h.server.URL+"/http-body", bytes.NewReader(httpBody))
	require.NoError(t, err)
	resp, err := h.server.Client().Do(req)
	require.NoError(t, err)
	defer func(response *http.Response) { _ = response.Body.Close() }(resp)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	h.complete(t, conn, active)
	h.close(t, conn)
	require.Eventually(t, func() bool { return h.budget.Snapshot().Used == 0 }, time.Second, 10*time.Millisecond)
	// After the real resource contention ends the same ordinary HTTP request
	// must pass and deliver every byte to the independent reader.
	req, err = http.NewRequestWithContext(h.ctx, http.MethodPost, h.server.URL+"/http-body", bytes.NewReader(httpBody))
	require.NoError(t, err)
	resp, err = h.server.Client().Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	output, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, fmt.Sprintf("%d:%x", len(httpBody), sha256.Sum256(httpBody)), string(output))
	require.Eventually(t, func() bool { return h.budget.Snapshot().Used == 0 }, time.Second, 10*time.Millisecond)
}

// The upstream has already produced output. Exhausting the optional lineage
// decoder must not replace the metered terminal frame or replay the turn.
func TestWSNativeFailedUsageSurvivesDiagnosticBudget(t *testing.T) {
	const tight = 24 << 10
	for _, tc := range []struct {
		name       string
		action     int
		connection int64
		denials    uint64
	}{
		{"escaped_budget_exhausted", nativeMemoryEscapedRateLimit, tight, 1},
		{"escaped_with_room", nativeMemoryEscapedRateLimit, 48 << 10, 0},
		{"plain_same_budget", nativeMemoryRateLimit, tight, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			accounts := &openAIWSFailoverHandlerAccountRepoStub{}
			h := newNativeMemoryHarness(t, 32<<20, 24<<20, 8<<20, 16<<20, 4<<20, 0,
				nativeMemoryHarnessOptions{ingressMode: service.OpenAIWSIngressModeCtxPool, rateLimits: accounts})
			baseline := h.budget.Snapshot()
			require.Zero(t, baseline.Used)
			conn := h.dial(t, 1701, "failed-usage", http.StatusSwitchingProtocols)
			body := []byte(`{"type":"response.create","model":"gpt-5.1","store":false,"stream":true,"input":[{"type":"message","role":"user","content":"hello"}]}`)
			require.NoError(t, conn.Write(h.ctx, coderws.MessageText, body))
			obs := h.observe(t)
			require.Equal(t, "ws", obs.transport)
			// Reading the delta proves the upstream writer has dropped its scratch.
			// Hold response.failed until the connection limit is fixed.
			obs.complete <- nativeMemoryPartial
			ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
			defer cancel()
			_, delta, err := conn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, "partial", gjson.GetBytes(delta, "delta").String())
			// The delta and failure add no replay items. With <=3 KiB held
			// and a <=256 B turn, strict-state peak <= 3072 + (512+1536+256)
			// + (16384+3*257+3*256+257) = 23556 B. The escaped error message
			// alone needs 4*(6*1024+2)+8192 = 32776 B in recordFailed.
			before := h.budget.Snapshot()
			require.Equal(t, baseline.WSDenied, before.WSDenied)
			require.LessOrEqual(t, before.WSUsed, int64(3<<10))
			require.LessOrEqual(t, obs.bytes, int64(256))
			require.True(t, h.budget.SetLimits(before.Limit, before.WSLimit, tc.connection, before.UserWSLimit))
			obs.complete <- tc.action
			_, terminal, err := conn.Read(ctx)
			require.NoError(t, err)
			require.Equal(t, "response.failed", gjson.GetBytes(terminal, "type").String())
			require.Equal(t, obs.id, gjson.GetBytes(terminal, "response.id").String())
			require.Equal(t, "rate_limit_exceeded", gjson.GetBytes(terminal, "response.error.code").String())
			require.Equal(t, strings.Repeat("a", 1024), gjson.GetBytes(terminal, "response.error.message").String())
			require.Equal(t, int64(7), gjson.GetBytes(terminal, "response.usage.input_tokens").Int())
			require.Equal(t, int64(3), gjson.GetBytes(terminal, "response.usage.output_tokens").Int())
			require.Equal(t, before.WSDenied+tc.denials, h.budget.Snapshot().WSDenied)
			h.close(t, conn)

			require.Equal(t, int64(1), h.upstream.turns.Load())
			require.Equal(t, []int64{9901}, accounts.rateLimitedIDs)
			require.Len(t, h.usage.created, 1)
			log := <-h.usage.created
			require.Equal(t, int64(9901), log.AccountID)
			require.Equal(t, obs.id, log.RequestID)
			require.Equal(t, 7, log.InputTokens)
			require.Equal(t, 3, log.OutputTokens)
			require.Equal(t, int32(1), atomic.LoadInt32(&h.slots.releaseAccountCalled))
			require.Equal(t, int32(1), atomic.LoadInt32(&h.slots.releaseUserCalled))
			after := h.budget.Snapshot()
			require.Equal(t, before.WSDenied+tc.denials, after.WSDenied)
			require.Equal(t, baseline.WSUsed, after.WSUsed)
			require.Equal(t, baseline.Used, after.Used)
		})
	}
}

func TestWSNativeMemoryModelAndModerationBody(t *testing.T) {
	h := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 15<<20, nativeMemoryHarnessOptions{moderation: true})
	conn := h.dial(t, 1701, "moderation-fixture", 101)
	// The budgeted setter historically encodes the mapped model using the
	// normal JSON encoder. The first frame's escaped token must still be
	// rewritten even when its decoded string equals the target model.
	first := bytes.Replace(nativeMemoryFrame("", 0, 0, false), []byte(`"model":"gpt-5.1"`), []byte(`"model":"gpt-\u0035.1"`), 1)
	require.NoError(t, conn.Write(h.ctx, coderws.MessageText, first))
	obs := h.observe(t)
	require.Equal(t, `"gpt-5.1"`, gjson.GetBytes(obs.body, "model").Raw)
	h.complete(t, conn, obs)
	// A follow-up without model still needs the existing mapping callback
	// and the upstream model field that callback supplies.
	second := fmt.Appendf(nil, `{"type":"response.create","previous_response_id":%q,"store":false,"input":[{"type":"message","role":"user","content":"earlier fixture prompt"}]}`, obs.id)
	require.NoError(t, conn.Write(h.ctx, coderws.MessageText, second))
	obs = h.observe(t)
	require.Equal(t, `"gpt-5.1"`, gjson.GetBytes(obs.body, "model").Raw)
	h.complete(t, conn, obs)
	// Field order is unrestricted. Reuse the already-read model token even
	// when the model follows input, and preserve the complete wire bytes.
	lateModel := fmt.Appendf(nil, `{"type":"response.create","previous_response_id":%q,"store":false,"input":[{"type":"message","role":"user","content":"model after input"}],"model":"gpt-5.1"}`, obs.id)
	obs = h.send(t, conn, lateModel, "ws")
	h.complete(t, conn, obs)
	// The compatibility rewrite materializes a different body before the
	// BeforeRequest hook. Confirm the real moderation consumer later reads
	// this turn's latest user content, and that the upstream gets the trigger
	// at the end and keeps that content intact.
	third := fmt.Appendf(nil, `{"type":"response.create","model":"gpt-5.1","previous_response_id":%q,"store":false,"input":[{"type":"compaction_trigger"},{"type":"message","role":"user","content":"latest fixture prompt"}]}`, obs.id)
	require.NoError(t, conn.Write(h.ctx, coderws.MessageText, third))
	obs = h.observe(t)
	require.Equal(t, "latest fixture prompt", gjson.GetBytes(obs.body, "input.0.content").String())
	require.Equal(t, "compaction_trigger", gjson.GetBytes(obs.body, "input.1.type").String())
	h.failCyber(t, conn, obs)
	require.Eventually(t, func() bool {
		logs := h.moderationRepo.logSnapshot()
		return len(logs) == 1 && logs[0].Action == service.ContentModerationActionCyberPolicy && strings.Contains(logs[0].InputExcerpt, "latest fixture prompt") && !strings.Contains(logs[0].InputExcerpt, "earlier fixture prompt")
	}, 3*time.Second, 10*time.Millisecond)
	h.close(t, conn)
	require.Eventually(t, func() bool { return h.budget.Snapshot().Used == 0 }, 3*time.Second, 10*time.Millisecond)
}

func TestWSNativeMemoryRetainsActualTransformedBody(t *testing.T) {
	h := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 15<<20, nativeMemoryHarnessOptions{moderation: true})
	conn := h.dial(t, 1701, "transformed-source-fixture", 101)
	previous := h.prewarm(t, conn)
	// The local upstream is a custom endpoint. Keep its visible reasoning,
	// but drop a large placeholder tool before the moderation hook. The
	// retained owner must charge only the transformed upstream frame.
	encrypted := strings.Repeat("A", 32<<10)
	const content = "visible reasoning on a compatible upstream"
	placeholder := strings.Repeat("x", 256<<10)
	body := fmt.Appendf(nil, `{"type":"response.create","model":"gpt-5.1","store":false,"previous_response_id":%q,"tools":[{"type":"none","description":%q}],"input":[{"type":"reasoning","encrypted_content":%q,"summary":[],"content":[{"type":"reasoning_text","text":%q}]},{"type":"message","role":"user","content":"latest transformed fixture prompt"}]}`, previous, placeholder, encrypted, content)
	require.NoError(t, conn.Write(h.ctx, coderws.MessageText, body))
	obs := h.observe(t)
	require.Equal(t, "[]", gjson.GetBytes(obs.body, "tools").Raw)
	require.Equal(t, content, gjson.GetBytes(obs.body, "input.0.content.0.text").String())
	require.Equal(t, encrypted, gjson.GetBytes(obs.body, "input.0.encrypted_content").String())
	require.Equal(t, "latest transformed fixture prompt", gjson.GetBytes(obs.body, "input.1.content").String())
	require.Greater(t, int64(len(body)), obs.bytes*4)
	// The relay releases its frame owners after writing upstream, before the
	// test double permits the terminal event. There is only this held turn,
	// the small prewarm source, and the next read's small initial credit.
	require.Eventually(t, func() bool {
		used := h.budget.Snapshot().WSUsed
		return used >= obs.bytes && used < obs.bytes+(8<<10)
	}, 3*time.Second, 10*time.Millisecond, "the retained source must match the actual transformed allocation")
	h.failCyber(t, conn, obs)
	require.Eventually(t, func() bool {
		logs := h.moderationRepo.logSnapshot()
		return len(logs) == 1 && strings.Contains(logs[0].InputExcerpt, "latest transformed fixture prompt")
	}, 3*time.Second, 10*time.Millisecond)
	h.close(t, conn)
	require.Eventually(t, func() bool { return h.budget.Snapshot().Used == 0 }, 3*time.Second, 10*time.Millisecond)
}

// A terminal refusal may leave an asynchronous audit consumer using a short
// string borrowed out of a large image frame. Closing the connection must
// retain the source until excerpt consumption, then release it before storage.
func TestWSNativeMemoryKeepsAuditOwnerUntilConsumed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		action   int
		category string
	}{
		{"cyber", nativeMemoryCyberPolicy, service.ContentModerationActionCyberPolicy},
		{"safety", nativeMemorySafetyPolicy, "openai_safety"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &nativeMemoryModerationGate{started: make(chan struct{}, 1), release: make(chan struct{})}
			settingsGate := &nativeMemoryModerationSettingsGate{armed: make(chan struct{}), release: make(chan struct{})}
			var releaseOnce sync.Once
			releaseAudit := func() { releaseOnce.Do(func() { close(gate.release) }) }
			var releaseSettingsOnce sync.Once
			releaseSettings := func() { releaseSettingsOnce.Do(func() { close(settingsGate.release) }) }
			h := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 15<<20, nativeMemoryHarnessOptions{moderation: true, moderationGate: gate, settingsGate: settingsGate})
			defer releaseAudit()
			defer releaseSettings()
			conn := h.dial(t, 1701, "audit-ownership", 101)
			previous := h.prewarm(t, conn)
			body := fmt.Appendf(nil, `{"type":"response.create","model":"gpt-5.1","store":false,"previous_response_id":%q,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"latest fixture prompt"},{"type":"input_image","image_url":"data:image/png;base64,%s"}]}]}`, previous, strings.Repeat("A", 32<<10))
			obs := h.send(t, conn, body, "ws")
			// The refusal starts an asynchronous consumer with a cold runtime
			// snapshot. It cannot prepare the excerpt until this gate opens.
			close(settingsGate.armed)
			h.readFailed(t, conn, obs, tc.action)
			h.close(t, conn)
			require.Equal(t, int64(len(body)), h.budget.Snapshot().WSUsed, "the unread audit prompt must remain charged after socket close")
			releaseSettings()
			select {
			case <-gate.started:
			case <-time.After(3 * time.Second):
				t.Fatal("asynchronous moderation did not reach its repository")
			}
			require.Zero(t, h.budget.Snapshot().Used, "storage of the detached excerpt must not keep the original frame charged")
			releaseAudit()
			require.Eventually(t, func() bool {
				logs := h.moderationRepo.logSnapshot()
				return len(logs) == 1 && logs[0].Action == tc.category && logs[0].InputExcerpt == "latest fixture prompt" && h.budget.Snapshot().Used == 0
			}, 3*time.Second, 10*time.Millisecond)
		})
	}
}

func TestWSNativeMemoryClientCancellationReleasesHeldTurn(t *testing.T) {
	h := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 15<<20)
	conn := h.dial(t, 1701, "active-client-cancellation", 101)
	previous := h.prewarm(t, conn)
	obs := h.send(t, conn, nativeMemoryFrame(previous, 4, 128<<10, false), "ws")
	before := h.upstream.turns.Load()
	require.GreaterOrEqual(t, h.budget.Snapshot().WSUsed, obs.bytes)
	// Do not release the upstream response gate until the disconnected client
	// has caused the actual gateway handler to finish its cancellation/drain.
	h.close(t, conn)
	obs.complete <- nativeMemoryInterrupt
	require.Equal(t, before, h.upstream.turns.Load())
	require.Zero(t, h.budget.Snapshot().Used)
}

// The owner hook also serves the context pool and the HTTP bridge. Verify
// actual subsequent turns through both existing modes with accounting enabled,
// including their trimmed raw source views and the final moderation consumer.
func TestWSNativeMemoryOtherModesKeepModerationBody(t *testing.T) {
	for _, tc := range []struct{ mode, transport string }{
		{service.OpenAIWSIngressModeCtxPool, "ws"},
		{service.OpenAIWSIngressModeHTTPBridge, "http"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			h := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 15<<20, nativeMemoryHarnessOptions{ingressMode: tc.mode, moderation: true})
			conn := h.dial(t, 1701, "mode-fixture", 101)
			first := []byte(`{"type":"response.create","model":"gpt-5.1","store":false,"stream":true,"input":[{"type":"message","role":"user","content":"earlier fixture prompt"}]}`)
			require.NoError(t, conn.Write(h.ctx, coderws.MessageText, first))
			obs := h.observe(t)
			require.Equal(t, tc.transport, obs.transport)
			require.Contains(t, string(obs.body), "earlier fixture prompt")
			h.complete(t, conn, obs)
			second := []byte(" \n " + `{"type":"response.create","model":"gpt-5.1","store":false,"stream":true,"input":[{"type":"message","role":"user","content":"latest fixture prompt"}]}` + " \n ")
			require.NoError(t, conn.Write(h.ctx, coderws.MessageText, second))
			obs = h.observe(t)
			require.Equal(t, tc.transport, obs.transport)
			require.Equal(t, "gpt-5.1", gjson.GetBytes(obs.body, "model").String())
			require.Contains(t, string(obs.body), "latest fixture prompt")
			h.failCyber(t, conn, obs)
			require.Eventually(t, func() bool {
				logs := h.moderationRepo.logSnapshot()
				return len(logs) == 1 && logs[0].Action == service.ContentModerationActionCyberPolicy && strings.Contains(logs[0].InputExcerpt, "latest fixture prompt") && !strings.Contains(logs[0].InputExcerpt, "earlier fixture prompt")
			}, 3*time.Second, 10*time.Millisecond)
			h.close(t, conn)
			require.Eventually(t, func() bool { return h.budget.Snapshot().Used == 0 }, 3*time.Second, 10*time.Millisecond)
		})
	}
}

func TestWSNativeMemoryHandler(t *testing.T) {
	// Small cases execute in regular CI. The full-size cases are opt-in and
	// run only with the same hard limit as the prior bridge measurements.
	large := os.Getenv("SUB2API_WS_NATIVE_MEMORY_LARGE") == "1"
	if large {
		root := wsMeasureCgroup(t)
		require.Equal(t, strconv.FormatInt(4<<30, 10), wsMeasureCgroupValue(t, root, "memory.max"))
		require.Equal(t, "0", wsMeasureCgroupValue(t, root, "memory.swap.max"))
		cpu := strings.Fields(wsMeasureCgroupValue(t, root, "cpu.max"))
		require.Len(t, cpu, 2)
		require.Equal(t, cpu[1], cpu[0])
		require.Equal(t, 1, runtime.GOMAXPROCS(0))
		t.Cleanup(func() {
			// Keep the cgroup evidence even if a test assertion terminates the
			// scenario early. A kernel kill is reported by systemd-run instead.
			peak, err := strconv.ParseInt(wsMeasureCgroupValue(t, root, "memory.peak"), 10, 64)
			require.NoError(t, err)
			events := wsMeasureCgroupValue(t, root, "memory.events")
			t.Logf("WS_NATIVE_MEMORY cgroup_peak_bytes=%d cgroup_events=%q", peak, events)
			require.Less(t, peak, int64(4<<30))
			require.Contains(t, "\n"+events+"\n", "\noom 0\n")
			require.Contains(t, "\n"+events+"\n", "\noom_kill 0\n")
		})
	}
	connection, limit, imageBytes := int64(24<<20), int64(8<<20), 128<<10
	if large {
		connection, limit, imageBytes = 768<<20, 256<<20, 10822360
	}
	h := newNativeMemoryHarness(t, 4<<30, 2<<30, connection, 1<<30, limit, 15<<20)
	var start runtime.MemStats
	runtime.ReadMemStats(&start)
	t.Logf("WS_NATIVE_MEMORY baseline large=%t heap=%d heap_inuse=%d rss=%d gc=%d", large, start.HeapAlloc, start.HeapInuse, wsMeasureRSS(), start.NumGC)
	// Normal increments, then a new connection with the complete history.
	conn := h.dial(t, 1701, "plain", 101)
	previous := h.prewarm(t, conn)
	h.sampler.reset()
	for i := 0; i < 4; i++ {
		obs := h.send(t, conn, nativeMemoryFrame(previous, 4, imageBytes, false), "ws")
		h.complete(t, conn, obs)
		previous = obs.id
	}
	h.close(t, conn)
	require.Zero(t, h.budget.Snapshot().Used)
	h.logPeaks(t, "plain_incremental", large)
	conn = h.dial(t, 1701, "plain", 101)
	previous = h.prewarm(t, conn)
	h.sampler.reset()
	obs := h.send(t, conn, nativeMemoryFrame(previous, 16, imageBytes, false), "ws")
	h.complete(t, conn, obs)
	require.Eventually(t, func() bool { return h.budget.Snapshot().WSUsed < 1<<20 }, 3*time.Second, 10*time.Millisecond)
	t.Logf("WS_NATIVE_MEMORY case=plain_full_reconnect after_completion_ledger=%+v", h.budget.Snapshot())
	h.close(t, conn)
	require.Zero(t, h.budget.Snapshot().Used)
	ledger := h.logPeaks(t, "plain_full_reconnect", large)
	if large {
		require.LessOrEqual(t, ledger, 2*obs.bytes+(4<<20), "ordinary full frame must not require a third full body allocation")
	}
	// A normal text containing the trigger word must pass the same real
	// handler and produce byte-identical wire data, including at 165 MiB.
	conn = h.dial(t, 1701, "literal", 101)
	previous = h.prewarm(t, conn)
	h.sampler.reset()
	beforeDenied := h.budget.Snapshot().WSDenied
	obs = h.send(t, conn, nativeMemoryFrame(previous, 16, imageBytes, true), "ws")
	h.complete(t, conn, obs)
	require.Eventually(t, func() bool { return h.budget.Snapshot().WSUsed < 1<<20 }, 3*time.Second, 10*time.Millisecond)
	t.Logf("WS_NATIVE_MEMORY case=literal_full after_completion_ledger=%+v", h.budget.Snapshot())
	h.close(t, conn)
	require.Zero(t, h.budget.Snapshot().Used)
	require.Equal(t, beforeDenied, h.budget.Snapshot().WSDenied)
	ledger = h.logPeaks(t, "literal_full", large)
	if large {
		require.LessOrEqual(t, ledger, 2*obs.bytes+(4<<20), "ordinary literal trigger text must not cause whole-body decode")
	}
	// Simultaneous active WS turns show the shared ledger separately
	// from the single-session measurement. Use distinct users and hold all
	// upstream responses until the active memory observation has been taken.
	for _, count := range []int{1, 2, 4} {
		var conns []*coderws.Conn
		var bodies [][]byte
		var bodySizes []int
		byHash := make(map[[32]byte]int, count)
		observed := make([]nativeMemoryObserved, count)
		for i := 0; i < count; i++ {
			c := h.dial(t, 1800+i, fmt.Sprintf("parallel-%d-%d", count, i), 101)
			prev := h.prewarm(t, c)
			images := 4
			if large {
				images = 16
			}
			body := nativeMemoryFrame(prev, images, imageBytes, true)
			byHash[sha256.Sum256(body)] = i
			bodies = append(bodies, body)
			bodySizes = append(bodySizes, len(body))
			conns = append(conns, c)
		}
		h.sampler.reset()
		startWrites := make(chan struct{})
		writeResults := make(chan error, count)
		for i, c := range conns {
			go func() { <-startWrites; writeResults <- c.Write(h.ctx, coderws.MessageText, bodies[i]) }()
		}
		close(startWrites)
		for i := 0; i < count; i++ {
			require.NoError(t, <-writeResults)
		}
		bodies = nil // the mock client no longer needs the full payloads after writing
		for i := 0; i < count; i++ {
			obs := h.observe(t)
			index, ok := byHash[obs.digest]
			require.True(t, ok, "unexpected or repeated upstream frame")
			delete(byHash, obs.digest)
			require.Equal(t, "ws", obs.transport)
			require.Equal(t, int64(bodySizes[index]), obs.bytes)
			observed[index] = obs
		}
		require.Empty(t, byHash)
		h.sampler.sample()
		t.Logf("WS_NATIVE_MEMORY case=parallel users=%d active_ledger=%+v", count, h.budget.Snapshot())
		h.httpProbe(t, large)
		for i, c := range conns {
			h.complete(t, c, observed[i])
			h.close(t, c)
		}
		require.Zero(t, h.budget.Snapshot().Used)
		h.logPeaks(t, fmt.Sprintf("parallel_%d_users", count), large)
	}
	if large {
		return
	}
	conn = h.dial(t, 1701, "upstream-interruption", 101)
	previous = h.prewarm(t, conn)
	obs = h.send(t, conn, nativeMemoryFrame(previous, 4, imageBytes, false), "ws")
	before := h.upstream.turns.Load()
	obs.complete <- nativeMemoryInterrupt
	err := h.readClose(t, conn)
	t.Logf("WS_NATIVE_MEMORY case=upstream_interruption close=%d err=%v", coderws.CloseStatus(err), err)
	h.close(t, conn)
	require.Equal(t, before, h.upstream.turns.Load())
	require.Zero(t, h.budget.Snapshot().Used)
	conn = h.dial(t, 1701, "upstream-interruption", 101)
	previous = h.prewarm(t, conn)
	obs = h.send(t, conn, nativeMemoryFrame(previous, 4, imageBytes, false), "ws")
	h.complete(t, conn, obs)
	h.close(t, conn)
	require.Zero(t, h.budget.Snapshot().Used)
	conn = h.dial(t, 1701, "idle-upstream-interruption", 101)
	previous = h.prewarm(t, conn)
	obs = h.send(t, conn, nativeMemoryFrame(previous, 4, imageBytes, false), "ws")
	before = h.upstream.turns.Load()
	h.readCompleted(t, conn, obs, nativeMemoryReplyThenClose)
	err = h.readClose(t, conn)
	t.Logf("WS_NATIVE_MEMORY case=idle_upstream_interruption close=%d err=%v", coderws.CloseStatus(err), err)
	h.close(t, conn)
	require.Equal(t, before, h.upstream.turns.Load())
	require.Zero(t, h.budget.Snapshot().Used)
	// Test the existing first-frame size bridge independently of prewarm.
	bridge := newNativeMemoryHarness(t, 64<<20, 48<<20, 24<<20, 32<<20, 8<<20, 64<<10)
	conn = bridge.dial(t, 1701, "first-frame-bridge", 101)
	obs = bridge.send(t, conn, nativeMemoryFrame("", 4, imageBytes, false), "http")
	bridge.complete(t, conn, obs)
	bridge.close(t, conn)
	require.Zero(t, bridge.budget.Snapshot().Used)
}
