//go:build unit

package handler

// WS→HTTP bridge load bench. One test binary plays two roles in two processes,
// selected by SUB2API_WS_LOAD_ROLE:
//   - gateway: the real handler, middleware, BodyMemoryBudget, repository HTTP
//     upstream and an http_bridge API-key account, plus a loopback diagnostics port.
//   - driver: the clients and the fake upstream. It generates every body from
//     seeds, streams it, and never keeps a whole history in memory.
// Everything is synthetic and stays on loopback.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	wsLoadMiB          = 1 << 20
	wsLoadReadLimit    = int64(64 * wsLoadMiB)
	wsLoadHTTPLimit    = int64(256 * wsLoadMiB)
	wsLoadFrameMax     = 64*wsLoadMiB - 512<<10 // one history frame, leaves room for later small turns
	wsLoadGrowFrame    = 60 * wsLoadMiB         // first frame when the history needs several frames
	wsLoadItemMax      = 4 * wsLoadMiB
	wsLoadRoundBytes   = 64 << 10
	wsLoadTurnTimeout  = 5 * time.Minute
	wsLoadCodexRetries = 5
	wsLoadHTTPRetries  = 4
	wsLoadBackoff      = 200 * time.Millisecond
)

type wsLoadEnv struct {
	role, mode, candidate, quota, swap  string
	users, sizeMiB, repeat, soakSeconds int
	variant                             string
	total, ws, conn, user               int64
	gatewayAddr, diagAddr, upstreamAddr string
	outFile, stateFile                  string
}

func wsLoadString(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func wsLoadInt(t *testing.T, name string, fallback int) int {
	t.Helper()
	v, err := strconv.Atoi(wsLoadString(name, strconv.Itoa(fallback)))
	require.NoError(t, err, name)
	return v
}

func TestWSBridgeLoad(t *testing.T) {
	role := os.Getenv("SUB2API_WS_LOAD_ROLE")
	if role == "" {
		t.Skip("set SUB2API_WS_LOAD_ROLE to gateway or driver to run the load bench")
	}
	env := wsLoadEnv{
		role:         role,
		variant:      os.Getenv("SUB2API_WS_LOAD_VARIANT"),
		mode:         wsLoadString("SUB2API_WS_LOAD_MODE", "scenarios"),
		candidate:    wsLoadString("SUB2API_WS_LOAD_CANDIDATE", "base"),
		quota:        wsLoadString("SUB2API_WS_LOAD_QUOTA", "prod"),
		swap:         wsLoadString("SUB2API_WS_LOAD_SWAP", "0"),
		users:        wsLoadInt(t, "SUB2API_WS_LOAD_USERS", 20),
		sizeMiB:      wsLoadInt(t, "SUB2API_WS_LOAD_SIZE_MIB", 22),
		repeat:       wsLoadInt(t, "SUB2API_WS_LOAD_REPEAT", 1),
		soakSeconds:  wsLoadInt(t, "SUB2API_WS_LOAD_SOAK_SECONDS", 600),
		total:        int64(wsLoadInt(t, "SUB2API_WS_LOAD_TOTAL_MIB", 4096)) * wsLoadMiB,
		ws:           int64(wsLoadInt(t, "SUB2API_WS_LOAD_WS_MIB", 2048)) * wsLoadMiB,
		conn:         int64(wsLoadInt(t, "SUB2API_WS_LOAD_CONN_MIB", 768)) * wsLoadMiB,
		user:         int64(wsLoadInt(t, "SUB2API_WS_LOAD_USER_MIB", 1024)) * wsLoadMiB,
		gatewayAddr:  wsLoadString("SUB2API_WS_LOAD_GATEWAY_ADDR", "127.0.0.1:18080"),
		diagAddr:     wsLoadString("SUB2API_WS_LOAD_DIAG_ADDR", "127.0.0.1:18081"),
		upstreamAddr: wsLoadString("SUB2API_WS_LOAD_UPSTREAM_ADDR", "127.0.0.1:18082"),
		outFile:      os.Getenv("SUB2API_WS_LOAD_OUT"),
		stateFile:    os.Getenv("SUB2API_WS_LOAD_STATE_FILE"),
	}
	switch role {
	case "gateway":
		wsLoadGateway(t, env)
	case "driver":
		wsLoadDrive(t, env)
	default:
		t.Fatalf("unknown SUB2API_WS_LOAD_ROLE %q", role)
	}
}

// ---------------------------------------------------------------------------
// Gateway role
// ---------------------------------------------------------------------------

type wsLoadMetrics struct {
	LedgerTotal  int64   `json:"ledger_total"`
	LedgerWS     int64   `json:"ledger_ws"`
	WSDenied     uint64  `json:"ws_denied"`
	HeapAlloc    uint64  `json:"heap_alloc"`
	HeapInuse    uint64  `json:"heap_inuse"`
	NumGC        uint64  `json:"num_gc"`
	GCCPUSeconds float64 `json:"gc_cpu_s"`
	CPUSeconds   float64 `json:"cpu_s"`
	RSS          int64   `json:"rss"`
	CgCurrent    int64   `json:"cg_current"`
	CgPeak       int64   `json:"cg_peak"`
	SwapCurrent  int64   `json:"swap_current"`
	SwapPeak     int64   `json:"swap_peak"`
	CgEvents     string  `json:"cg_events"`
	Goroutines   int     `json:"goroutines"`
	ActiveWS     int64   `json:"active_ws"`
	Panics       int64   `json:"panics"`

	// cgroup memory.stat and runtime heap detail for attribution.
	Anon         int64  `json:"anon"`
	File         int64  `json:"file"`
	Sock         int64  `json:"sock"`
	PeakAnon     int64  `json:"peak_anon"`
	PeakFile     int64  `json:"peak_file"`
	PeakSock     int64  `json:"peak_sock"`
	HeapReleased uint64 `json:"heap_released"`
	HeapFree     uint64 `json:"heap_free"`
	HeapGoal     uint64 `json:"heap_goal"`

	// Peaks since the last reset, sampled about every 20 ms.
	PeakLedgerTotal int64  `json:"peak_ledger_total"`
	PeakLedgerWS    int64  `json:"peak_ledger_ws"`
	PeakHeapAlloc   uint64 `json:"peak_heap_alloc"`
	PeakHeapInuse   uint64 `json:"peak_heap_inuse"`
	PeakRSS         int64  `json:"peak_rss"`
	PeakCg          int64  `json:"peak_cg"`
	PeakSwap        int64  `json:"peak_swap"`
}

type wsLoadBilled struct {
	User      int64  `json:"user"`
	RequestID string `json:"request_id"`
	Count     int    `json:"count"`
}

type wsLoadUsageRepo struct {
	service.UsageLogRepository
	mu    sync.Mutex
	count map[wsLoadBilled]int
}

func (r *wsLoadUsageRepo) Create(_ context.Context, log *service.UsageLog) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count[wsLoadBilled{User: log.UserID, RequestID: log.RequestID}]++
	return true, nil
}

func (r *wsLoadUsageRepo) records() []wsLoadBilled {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]wsLoadBilled, 0, len(r.count))
	for key, n := range r.count {
		key.Count = n
		out = append(out, key)
	}
	return out
}

func wsLoadCgroupRoot() string {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "0::") {
			return filepath.Join("/sys/fs/cgroup", strings.TrimPrefix(line, "0::"))
		}
	}
	return ""
}

func wsLoadCgroupText(root, name string) string {
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func wsLoadCgroupInt(root, name string) int64 {
	v, err := strconv.ParseInt(wsLoadCgroupText(root, name), 10, 64)
	if err != nil {
		return -1
	}
	return v
}

// utime+stime of this process; Linux reports them in 1/100 s.
func wsLoadCPUSeconds() float64 {
	data, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return -1
	}
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) < 13 {
		return -1
	}
	utime, _ := strconv.ParseFloat(fields[11], 64)
	stime, _ := strconv.ParseFloat(fields[12], 64)
	return (utime + stime) / 100
}

type wsLoadSampler struct {
	mu     sync.Mutex
	budget *pkghttputil.BodyMemoryBudget
	cgroup string
	active atomic.Int64
	panics atomic.Int64
	peak   wsLoadMetrics
}

// Reads runtime/metrics instead of ReadMemStats so sampling never stops the world.
func (s *wsLoadSampler) read() wsLoadMetrics {
	samples := []metrics.Sample{
		{Name: "/memory/classes/heap/objects:bytes"},
		{Name: "/memory/classes/heap/unused:bytes"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/cpu/classes/gc/total:cpu-seconds"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/memory/classes/heap/free:bytes"},
		{Name: "/gc/heap/goal:bytes"},
	}
	metrics.Read(samples)
	ledger := s.budget.Snapshot()
	var anon, fileBytes, sock int64
	for _, line := range strings.Split(wsLoadCgroupText(s.cgroup, "memory.stat"), "\n") {
		name, value, _ := strings.Cut(line, " ")
		n, _ := strconv.ParseInt(value, 10, 64)
		switch name {
		case "anon":
			anon = n
		case "file":
			fileBytes = n
		case "sock":
			sock = n
		}
	}
	return wsLoadMetrics{
		Anon: anon, File: fileBytes, Sock: sock,
		HeapReleased: samples[4].Value.Uint64(), HeapFree: samples[5].Value.Uint64(), HeapGoal: samples[6].Value.Uint64(),
		LedgerTotal: ledger.Used, LedgerWS: ledger.WSUsed, WSDenied: ledger.WSDenied,
		HeapAlloc: samples[0].Value.Uint64(), HeapInuse: samples[0].Value.Uint64() + samples[1].Value.Uint64(),
		NumGC: samples[2].Value.Uint64(), GCCPUSeconds: samples[3].Value.Float64(),
		RSS: wsMeasureRSS(), CgCurrent: wsLoadCgroupInt(s.cgroup, "memory.current"), SwapCurrent: wsLoadCgroupInt(s.cgroup, "memory.swap.current"),
		Goroutines: runtime.NumGoroutine(), ActiveWS: s.active.Load(), Panics: s.panics.Load(),
	}
}

func (s *wsLoadSampler) sample() wsLoadMetrics {
	now := s.read()
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &s.peak
	p.PeakLedgerTotal = max(p.PeakLedgerTotal, now.LedgerTotal)
	p.PeakLedgerWS = max(p.PeakLedgerWS, now.LedgerWS)
	p.PeakHeapAlloc = max(p.PeakHeapAlloc, now.HeapAlloc)
	p.PeakHeapInuse = max(p.PeakHeapInuse, now.HeapInuse)
	p.PeakRSS = max(p.PeakRSS, now.RSS)
	p.PeakCg = max(p.PeakCg, now.CgCurrent)
	p.PeakSwap = max(p.PeakSwap, now.SwapCurrent)
	p.PeakAnon = max(p.PeakAnon, now.Anon)
	p.PeakFile = max(p.PeakFile, now.File)
	p.PeakSock = max(p.PeakSock, now.Sock)
	now.PeakAnon, now.PeakFile, now.PeakSock = p.PeakAnon, p.PeakFile, p.PeakSock
	now.PeakLedgerTotal, now.PeakLedgerWS = p.PeakLedgerTotal, p.PeakLedgerWS
	now.PeakHeapAlloc, now.PeakHeapInuse = p.PeakHeapAlloc, p.PeakHeapInuse
	now.PeakRSS, now.PeakCg, now.PeakSwap = p.PeakRSS, p.PeakCg, p.PeakSwap
	return now
}

func (s *wsLoadSampler) snapshot() wsLoadMetrics {
	out := s.sample()
	out.CPUSeconds = wsLoadCPUSeconds()
	out.CgPeak = wsLoadCgroupInt(s.cgroup, "memory.peak")
	out.SwapPeak = wsLoadCgroupInt(s.cgroup, "memory.swap.peak")
	out.CgEvents = strings.ReplaceAll(wsLoadCgroupText(s.cgroup, "memory.events"), "\n", " ")
	return out
}

func (s *wsLoadSampler) reset() {
	s.mu.Lock()
	s.peak = wsLoadMetrics{}
	s.mu.Unlock()
}

// The filler stands for other WebSocket sessions holding quota: it reserves in
// the real ledger through the real API but allocates no memory.
type wsLoadFiller struct {
	mu       sync.Mutex
	budget   *pkghttputil.BodyMemoryBudget
	releases []func()
}

func (f *wsLoadFiller) fill(leave int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i < 64; i++ {
		snapshot := f.budget.Snapshot()
		need := snapshot.WSLimit - snapshot.WSUsed - leave
		if need < 4*wsLoadMiB {
			return nil
		}
		base, releaseBase := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), f.budget)
		ctx, releaseWS, err := pkghttputil.BeginWSRequestBodyMemory(base, wsLoadMiB, int64(900000+len(f.releases)))
		if err != nil {
			releaseBase()
			return err
		}
		f.releases = append(f.releases, func() { releaseWS(); releaseBase() })
		need = f.budget.Snapshot().WSLimit - f.budget.Snapshot().WSUsed - leave
		if need > 0 {
			if err := pkghttputil.ReserveRequestBodyMemory(ctx, min(need, 512*wsLoadMiB)); err != nil {
				return err
			}
		}
	}
	return errors.New("filler did not converge")
}

func (f *wsLoadFiller) unfill() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, release := range f.releases {
		release()
	}
	f.releases = nil
}

func wsLoadGateway(t *testing.T, env wsLoadEnv) {
	gin.SetMode(gin.TestMode)
	budget := pkghttputil.NewBodyMemoryBudgetWithLimits(env.total, env.ws, env.conn, env.user)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Default.RateMultiplier = 1
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.MaxBodySize = wsLoadHTTPLimit
	cfg.Gateway.RequestBodyMemoryBudgetBytes = env.total
	cfg.Gateway.OpenAIWS.Enabled = true
	cfg.Gateway.OpenAIWS.APIKeyEnabled = true
	cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
	cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = true
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = wsLoadReadLimit
	cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 300
	cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 30
	cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 600
	cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 300
	cfg.Gateway.OpenAIWS.IngressInterTurnIdleTimeoutSeconds = 900
	groupID := int64(4201)
	account := service.Account{ID: 9901, Name: "load-fixture", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 128, Credentials: map[string]any{"api_key": "fixture-only", "base_url": "http://" + env.upstreamAddr}, Extra: map[string]any{"openai_apikey_responses_websockets_v2_enabled": true, "openai_apikey_responses_websockets_v2_mode": service.OpenAIWSIngressModeHTTPBridge, "openai_responses_supported": true}}
	accountRepo := &openAIWSUsageHandlerAccountRepoStub{account: account}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	defer billingCache.Stop()
	cache := &concurrencyCacheMock{acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }, acquireAccountSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }}
	concurrency := service.NewConcurrencyService(cache)
	usageRepo := &wsLoadUsageRepo{count: map[wsLoadBilled]int{}}
	gateway := service.NewOpenAIGatewayService(accountRepo, usageRepo, nil, nil, nil, nil, nil, cfg, nil, concurrency, service.NewBillingService(cfg, nil), nil, billingCache, repository.NewHTTPUpstream(cfg), &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil)
	defer gateway.CloseOpenAIWSPool()
	handler := &OpenAIGatewayHandler{cfg: cfg, gatewayService: gateway, billingCacheService: billingCache, apiKeyService: &service.APIKeyService{}, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second)}

	sampler := &wsLoadSampler{budget: budget, cgroup: wsLoadCgroupRoot()}
	auth := func(c *gin.Context) {
		userID, err := strconv.ParseInt(c.GetHeader("X-Fixture-User"), 10, 64)
		if err != nil || userID <= 0 {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		apiKey := &service.APIKey{ID: userID + 10000, UserID: userID, GroupID: &groupID, User: &service.User{ID: userID, Status: service.StatusActive}}
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 8})
		c.Next()
	}
	router := gin.New()
	router.GET("/v1/responses", middleware.RequestBodyLimit(wsLoadReadLimit, budget), auth, handler.ResponsesWebSocket)
	router.POST("/v1/responses", middleware.RequestBodyLimit(wsLoadHTTPLimit, budget), auth, handler.Responses)

	server := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			sampler.active.Add(1)
			defer sampler.active.Add(-1)
		}
		defer func() {
			if recovered := recover(); recovered != nil {
				sampler.panics.Add(1)
				fmt.Printf("panic: gateway handler: %v\n", recovered)
			}
		}()
		router.ServeHTTP(w, r)
	})}

	filler := &wsLoadFiller{budget: budget}
	shutdown := make(chan struct{})
	var shutdownOnce sync.Once
	reply := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	diag := http.NewServeMux()
	diag.HandleFunc("/snapshot", func(w http.ResponseWriter, _ *http.Request) { reply(w, sampler.snapshot()) })
	diag.HandleFunc("/reset", func(w http.ResponseWriter, _ *http.Request) { sampler.reset() })
	diag.HandleFunc("/gc", func(w http.ResponseWriter, _ *http.Request) { runtime.GC() })
	diag.HandleFunc("/scavenge", func(w http.ResponseWriter, _ *http.Request) { debug.FreeOSMemory() })
	diag.HandleFunc("/stats", func(w http.ResponseWriter, _ *http.Request) { reply(w, service.WSBridgeExperimentStats()) })
	diag.HandleFunc("/billing", func(w http.ResponseWriter, _ *http.Request) { reply(w, usageRepo.records()) })
	diag.HandleFunc("/fill", func(w http.ResponseWriter, r *http.Request) {
		leave, err := strconv.ParseInt(r.URL.Query().Get("leave"), 10, 64)
		if err == nil {
			err = filler.fill(leave)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})
	diag.HandleFunc("/unfill", func(w http.ResponseWriter, _ *http.Request) { filler.unfill() })
	diag.HandleFunc("/shutdown", func(w http.ResponseWriter, _ *http.Request) { shutdownOnce.Do(func() { close(shutdown) }) })
	diagServer := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: diag}

	listener, err := net.Listen("tcp", env.gatewayAddr)
	require.NoError(t, err)
	diagListener, err := net.Listen("tcp", env.diagAddr)
	require.NoError(t, err)
	go func() { _ = server.Serve(listener) }()
	go func() { _ = diagServer.Serve(diagListener) }()
	defer func() { _ = server.Close(); _ = diagServer.Close() }()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for tick := 0; ; tick++ {
			select {
			case <-stop:
				return
			case <-ticker.C:
				sampler.sample()
				// Last known state survives on disk if the process is killed.
				if env.stateFile != "" && tick%25 == 0 {
					if data, err := json.Marshal(sampler.snapshot()); err == nil {
						if os.WriteFile(env.stateFile+".tmp", data, 0o644) == nil {
							_ = os.Rename(env.stateFile+".tmp", env.stateFile)
						}
					}
				}
			}
		}
	}()
	defer func() { close(stop); wg.Wait() }()

	fmt.Printf("WSLOAD_GATEWAY ready gomaxprocs=%d total=%d ws=%d conn=%d user=%d\n", runtime.GOMAXPROCS(0), env.total, env.ws, env.conn, env.user)
	select {
	case <-shutdown:
	case <-time.After(45 * time.Minute):
		t.Fatal("gateway waited 45m for the driver to request shutdown")
	}
	final := sampler.snapshot()
	data, err := json.Marshal(final)
	require.NoError(t, err)
	fmt.Printf("WSLOAD_GATEWAY final %s\n", data)
	require.Zero(t, final.Panics, "gateway handler panics")
}

// ---------------------------------------------------------------------------
// Synthetic content
// ---------------------------------------------------------------------------

const (
	wsLoadMarkerItem = iota
	wsLoadTextItem
	wsLoadAssistantItem
	wsLoadCallItem
	wsLoadOutputItem
	wsLoadCustomCallItem
	wsLoadCustomOutputItem
	wsLoadSearchCallItem
	wsLoadSearchOutputItem
	wsLoadFuncCallItem
	wsLoadFuncOutputItem
)

type wsLoadDigest struct {
	n   int64
	sum [32]byte
}

// wsLoadItem describes one input item. Its bytes are regenerated on demand from
// (user, turn, idx); JSON keys are sorted so a re-encode keeps the same bytes.
type wsLoadItem struct {
	kind, user, turn, idx, size int
	pair                        int // tool history: ties an output to its call
	mu                          sync.Mutex
	cached                      [2]*wsLoadDigest
}

var wsLoadPool = sync.OnceValue(func() []byte {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789  "
	pool := make([]byte, wsLoadMiB+32<<10)
	state := uint64(0x9e3779b97f4a7c15)
	for i := range pool {
		state = wsLoadNext(state)
		pool[i] = alphabet[state>>58]
	}
	return pool
})

func wsLoadNext(x uint64) uint64 {
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	return x
}

func wsLoadRandom(w io.Writer, seed uint64, size int) error {
	pool := wsLoadPool()
	state := seed*0x2545f4914f6cdd1d + 1
	for size > 0 {
		state = wsLoadNext(state)
		offset := int(state % wsLoadMiB)
		n := min(size, 32<<10)
		if _, err := w.Write(pool[offset : offset+n]); err != nil {
			return err
		}
		size -= n
	}
	return nil
}

func wsLoadReplyText(user, turn int) string { return fmt.Sprintf("reply u=%03d t=%05d", user, turn) }

func wsLoadAssistantJSON(user, turn int) string {
	return fmt.Sprintf(`{"content":[{"annotations":[],"text":%q,"type":"output_text"}],"id":"msg_load_u%03d_t%05d","role":"assistant","status":"completed","type":"message"}`, wsLoadReplyText(user, turn), user, turn)
}

// rewritten selects the form the existing WS bridge tool adapter produces for
// client tool history when the upstream only knows function tools.
func (it *wsLoadItem) write(w io.Writer, rewritten bool) error {
	var head, tail string
	body := 0
	callID := fmt.Sprintf("call_u%03d_t%05d", it.user, it.turn)
	if it.kind >= wsLoadCustomCallItem {
		callID = fmt.Sprintf("call_u%03d_t%05d_p%04d", it.user, it.turn, it.pair)
	}
	switch it.kind {
	case wsLoadCustomCallItem:
		head, body, tail = fmt.Sprintf(`{"call_id":%q,"input":"`, callID), it.size, `","name":"fixture","type":"custom_tool_call"}`
	case wsLoadCustomOutputItem:
		head, body, tail = fmt.Sprintf(`{"call_id":%q,"output":"`, callID), it.size, `","type":"custom_tool_call_output"}`
	case wsLoadSearchCallItem:
		head = fmt.Sprintf(`{"arguments":{"query":"run"},"call_id":%q,"execution":"client","type":"tool_search_call"}`, callID)
	case wsLoadSearchOutputItem:
		if wsLoadSearchAsOutput {
			head, body, tail = fmt.Sprintf(`{"call_id":%q,"output":"`, callID), it.size, `","type":"tool_search_output"}`
			break
		}
		head, body, tail = fmt.Sprintf(`{"call_id":%q,"tools":[{"description":"`, callID), it.size, fmt.Sprintf(`","name":"run_%04d","parameters":{"type":"object"},"type":"function"}],"type":"tool_search_output"}`, it.pair)
	case wsLoadFuncCallItem:
		head = fmt.Sprintf(`{"arguments":"{}","call_id":%q,"name":"plain","type":"function_call"}`, callID)
	case wsLoadFuncOutputItem:
		head, body, tail = fmt.Sprintf(`{"call_id":%q,"output":"`, callID), it.size, `","type":"function_call_output"}`
	case wsLoadMarkerItem:
		head = fmt.Sprintf(`{"content":"load-marker u=%03d t=%05d","role":"user","type":"message"}`, it.user, it.turn)
	case wsLoadTextItem:
		head, body, tail = `{"content":"`, it.size, `","role":"user","type":"message"}`
	case wsLoadAssistantItem:
		head = wsLoadAssistantJSON(it.user, it.turn)
	case wsLoadCallItem:
		if rewritten {
			head = fmt.Sprintf(`{"arguments":"{\"input\":\"read\"}","call_id":%q,"name":"fixture","type":"function_call"}`, callID)
		} else {
			head = fmt.Sprintf(`{"call_id":%q,"input":"read","name":"fixture","type":"custom_tool_call"}`, callID)
		}
	case wsLoadOutputItem:
		kind := "custom_tool_call_output"
		if rewritten {
			kind = "function_call_output"
		}
		head = fmt.Sprintf(`{"call_id":%q,"output":[{"text":"`, callID)
		body = it.size
		tail = fmt.Sprintf(`","type":"input_text"}],"type":%q}`, kind)
	}
	if _, err := io.WriteString(w, head); err != nil {
		return err
	}
	if body > 0 {
		if err := wsLoadRandom(w, uint64(it.user)<<40|uint64(it.turn)<<16|uint64(it.idx), body); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, tail)
	return err
}

type wsLoadCounter struct {
	w io.Writer
	n atomic.Int64
}

func (c *wsLoadCounter) Write(p []byte) (int, error) {
	if c.w == nil {
		c.n.Add(int64(len(p)))
		return len(p), nil
	}
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

func (it *wsLoadItem) digest(rewritten bool) wsLoadDigest {
	slot := 0
	if rewritten && (it.kind == wsLoadCallItem || it.kind == wsLoadOutputItem) {
		slot = 1
	}
	it.mu.Lock()
	defer it.mu.Unlock()
	if it.cached[slot] == nil {
		h := sha256.New()
		counter := &wsLoadCounter{w: h}
		_ = it.write(counter, slot == 1)
		d := &wsLoadDigest{n: counter.n.Load()}
		copy(d.sum[:], h.Sum(nil))
		it.cached[slot] = d
	}
	return *it.cached[slot]
}

// Set once by the driver in toolhist mode. The upstream then only records each
// body digest; candidates are compared against each other afterwards.
var wsLoadToolHistory bool

// toolhist variant "output": tool_search_output carries an output string. The
// "tools" variant carries tool definitions, which the adapter also promotes
// into the request's tools.
var wsLoadSearchAsOutput bool

// Bytes of the non-input envelope the fake upstream keeps. Promoted tool
// definitions make it large in toolhist mode.
var wsLoadEnvelopeLimit = 256 << 10

// addToolHistory rotates custom, tool_search and function call pairs so each
// kind carries about a third of the bytes.
func (u *wsLoadUser) addToolHistory(size int) {
	for pair := 0; size > 0; pair++ {
		n := min(size, wsLoadMiB)
		size -= n
		call, output, callSize := wsLoadFuncCallItem, wsLoadFuncOutputItem, 0
		switch pair % 3 {
		case 0:
			call, output, callSize = wsLoadCustomCallItem, wsLoadCustomOutputItem, n/4
		case 1:
			call, output = wsLoadSearchCallItem, wsLoadSearchOutputItem
		}
		u.add(call, callSize)
		u.items[len(u.items)-1].pair = pair
		u.add(output, n-callSize)
		u.items[len(u.items)-1].pair = pair
	}
}

func wsLoadHasTools(items []*wsLoadItem) bool {
	for _, it := range items {
		if it.kind == wsLoadCallItem || it.kind == wsLoadCustomCallItem {
			return true
		}
	}
	return false
}

func wsLoadWriteBody(w io.Writer, items []*wsLoadItem, previous string, ws, tools bool) error {
	head := "{"
	if ws {
		head += `"type":"response.create",`
	}
	head += `"model":"gpt-5.1","stream":true`
	if previous != "" {
		head += fmt.Sprintf(`,"previous_response_id":%q`, previous)
	}
	if tools {
		if wsLoadToolHistory {
			head += `,"tools":[{"type":"custom","name":"fixture"},{"type":"tool_search"},{"type":"function","name":"plain","parameters":{"type":"object"}}]`
		} else {
			head += `,"tools":[{"type":"custom","name":"fixture"}]`
		}
	}
	if _, err := io.WriteString(w, head+`,"input":[`); err != nil {
		return err
	}
	for i, it := range items {
		if i > 0 {
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
		}
		if err := it.write(w, false); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "]}")
	return err
}

func wsLoadBodyLength(items []*wsLoadItem, previous string, ws, tools bool) int64 {
	envelope := &wsLoadCounter{}
	_ = wsLoadWriteBody(envelope, nil, previous, ws, tools)
	n := envelope.n.Load()
	for i, it := range items {
		if i > 0 {
			n++
		}
		n += it.digest(false).n
	}
	return n
}

// ---------------------------------------------------------------------------
// Fake upstream
// ---------------------------------------------------------------------------

// wsLoadScanner splits a request body into its input items while it streams,
// keeping only digests, a short head of each item and the non-input envelope.
type wsLoadScanner struct {
	total           int64
	depth           int
	inString, esc   bool
	inInput, inItem bool
	key             []byte
	envelope        []byte
	items           []wsLoadDigest
	itemHash        interface {
		io.Writer
		Sum([]byte) []byte
		Reset()
	}
	itemN      int64
	head       []byte
	user, turn int
}

func (s *wsLoadScanner) emit(p []byte) {
	switch {
	case s.inItem:
		_, _ = s.itemHash.Write(p)
		s.itemN += int64(len(p))
		if room := 96 - len(s.head); room > 0 {
			s.head = append(s.head, p[:min(room, len(p))]...)
		}
	case s.inInput && s.depth == 2:
	default:
		if len(s.envelope) < wsLoadEnvelopeLimit {
			s.envelope = append(s.envelope, p...)
		}
	}
}

func (s *wsLoadScanner) captureKey(p []byte) {
	if s.depth == 1 && len(s.key) < 16 {
		s.key = append(s.key, p[:min(16-len(s.key), len(p))]...)
	}
}

func (s *wsLoadScanner) Write(p []byte) (int, error) {
	n := len(p)
	s.total += int64(n)
	for len(p) > 0 {
		if s.inString {
			if s.esc {
				s.esc = false
				s.emit(p[:1])
				p = p[1:]
				continue
			}
			quote := bytes.IndexByte(p, '"')
			limit := quote
			if limit < 0 {
				limit = len(p)
			}
			if slash := bytes.IndexByte(p[:limit], '\\'); slash >= 0 {
				s.esc = true
				s.captureKey(p[:slash+1])
				s.emit(p[:slash+1])
				p = p[slash+1:]
				continue
			}
			s.captureKey(p[:limit])
			if quote < 0 {
				s.emit(p)
				break
			}
			s.inString = false
			s.emit(p[:quote+1])
			p = p[quote+1:]
			continue
		}
		c := p[0]
		switch c {
		case '"':
			s.inString = true
			if s.depth == 1 {
				s.key = s.key[:0]
			}
			s.emit(p[:1])
		case '{', '[':
			if s.inInput && s.depth == 2 && !s.inItem {
				s.inItem = true
				s.itemHash.Reset()
				s.itemN = 0
				s.head = s.head[:0]
			}
			s.emit(p[:1])
			if c == '[' && s.depth == 1 && string(s.key) == "input" {
				s.inInput = true
			}
			s.depth++
		case '}', ']':
			s.depth--
			if s.inInput && s.depth == 1 {
				s.inInput = false
			}
			s.emit(p[:1])
			if s.inItem && s.depth == 2 {
				d := wsLoadDigest{n: s.itemN}
				copy(d.sum[:], s.itemHash.Sum(nil))
				s.items = append(s.items, d)
				s.inItem = false
				var user, turn int
				if _, err := fmt.Sscanf(string(s.head), `{"content":"load-marker u=%d t=%d`, &user, &turn); err == nil {
					s.user, s.turn = user, turn
				}
			}
		default:
			s.emit(p[:1])
		}
		p = p[1:]
	}
	return n, nil
}

type wsLoadKey struct{ user, turn int }

type wsLoadObservation struct {
	id       string
	key      wsLoadKey
	bytes    int64
	sha      string
	items    int
	ws, http bool // which registered expectation the body matched
}

type wsLoadExpect struct {
	ws, http []wsLoadDigest
	wsTools  bool // the WS form went through the function-tool adapter
}

type wsLoadUpstream struct {
	mu       sync.Mutex
	ctx      context.Context
	expect   map[wsLoadKey]*wsLoadExpect
	attempts map[wsLoadKey]int
	seen     map[string]*wsLoadObservation
	arrived  map[wsLoadKey]int
	gate     chan struct{}
	delay    time.Duration
	failures func(string, ...any)
}

func (u *wsLoadUpstream) register(key wsLoadKey, transport string, items []*wsLoadItem) {
	rewritten := transport == "ws" && wsLoadHasTools(items)
	digests := make([]wsLoadDigest, len(items))
	for i, it := range items {
		digests[i] = it.digest(rewritten)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	e := u.expect[key]
	if e == nil {
		e = &wsLoadExpect{}
		u.expect[key] = e
	}
	if transport == "ws" {
		e.ws, e.wsTools = digests, rewritten
	} else {
		e.http = digests
	}
}

func wsLoadSame(a, b []wsLoadDigest) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func wsLoadDiff(want, got []wsLoadDigest) string {
	for i := 0; i < len(want) && i < len(got); i++ {
		if want[i] != got[i] {
			return fmt.Sprintf("item %d: want %d bytes, got %d bytes (counts want=%d got=%d)", i, want[i].n, got[i].n, len(want), len(got))
		}
	}
	return fmt.Sprintf("item count want=%d got=%d", len(want), len(got))
}

func (u *wsLoadUpstream) hold() (release func()) {
	gate := make(chan struct{})
	u.mu.Lock()
	u.gate = gate
	u.mu.Unlock()
	return func() {
		u.mu.Lock()
		if u.gate == gate {
			u.gate = nil
		}
		u.mu.Unlock()
		close(gate)
	}
}

func (u *wsLoadUpstream) setDelay(d time.Duration) {
	u.mu.Lock()
	u.delay = d
	u.mu.Unlock()
}

func (u *wsLoadUpstream) arrivals(key wsLoadKey) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.arrived[key]
}

func (u *wsLoadUpstream) observation(id string) *wsLoadObservation {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.seen[id]
}

func (u *wsLoadUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if encoding := r.Header.Get("Content-Encoding"); encoding != "" {
		u.failures("upstream received Content-Encoding %q, the bench only reads identity bodies", encoding)
		http.Error(w, "unsupported", http.StatusBadRequest)
		return
	}
	scanner := &wsLoadScanner{itemHash: sha256.New()}
	total := sha256.New()
	if _, err := io.CopyBuffer(io.MultiWriter(total, scanner), struct{ io.Reader }{r.Body}, make([]byte, 64<<10)); err != nil {
		u.failures("upstream body read after %d bytes: %v", scanner.total, err)
		return
	}
	if r.ContentLength >= 0 && r.ContentLength != scanner.total {
		u.failures("upstream Content-Length %d but body has %d bytes", r.ContentLength, scanner.total)
	}
	key := wsLoadKey{scanner.user, scanner.turn}
	u.mu.Lock()
	u.attempts[key]++
	id := fmt.Sprintf("resp_load_u%03d_t%05d_a%02d", key.user, key.turn, u.attempts[key])
	obs := &wsLoadObservation{id: id, key: key, bytes: scanner.total, sha: hex.EncodeToString(total.Sum(nil)), items: len(scanner.items)}
	expect := u.expect[key]
	wantFunctionTools := false
	if expect != nil {
		obs.ws = wsLoadSame(expect.ws, scanner.items)
		obs.http = wsLoadSame(expect.http, scanner.items)
		wantFunctionTools = expect.wsTools && obs.ws && !obs.http
	}
	u.seen[id] = obs
	u.arrived[key]++
	gate, delay := u.gate, u.delay
	u.mu.Unlock()

	switch {
	case expect == nil:
		u.failures("upstream got a body with no registered expectation (marker u=%d t=%d, %d items)", key.user, key.turn, len(scanner.items))
	case wsLoadToolHistory:
		obs.ws, obs.http = true, true
		wantFunctionTools = false
	case !obs.ws && !obs.http:
		want := expect.ws
		if want == nil {
			want = expect.http
		}
		u.failures("upstream content mismatch u=%d t=%d: %s", key.user, key.turn, wsLoadDiff(want, scanner.items))
	}
	if !json.Valid(scanner.envelope) || !gjson.GetBytes(scanner.envelope, "stream").Bool() || gjson.GetBytes(scanner.envelope, "model").String() != "gpt-5.1" {
		u.failures("upstream envelope invalid u=%d t=%d: %.200s", key.user, key.turn, scanner.envelope)
	}
	if wantFunctionTools && gjson.GetBytes(scanner.envelope, "tools.0.type").String() != "function" {
		u.failures("upstream tools were not rewritten u=%d t=%d: %.200s", key.user, key.turn, scanner.envelope)
	}

	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		case <-u.ctx.Done():
			return
		}
	}
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-u.ctx.Done():
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("x-request-id", id)
	w.WriteHeader(http.StatusOK)
	text := wsLoadReplyText(key.user, key.turn)
	item := wsLoadAssistantJSON(key.user, key.turn)
	event := func(name, data string) {
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	event("response.created", fmt.Sprintf(`{"type":"response.created","response":{"id":%q,"model":"gpt-5.1","status":"in_progress","output":[]}}`, id))
	event("response.output_item.added", fmt.Sprintf(`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_load_u%03d_t%05d","type":"message","role":"assistant","status":"in_progress","content":[]}}`, key.user, key.turn))
	for start := 0; start < len(text); start += 5 {
		event("response.output_text.delta", fmt.Sprintf(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_load_u%03d_t%05d","delta":%q}`, key.user, key.turn, text[start:min(start+5, len(text))]))
	}
	event("response.output_item.done", fmt.Sprintf(`{"type":"response.output_item.done","output_index":0,"item":%s}`, item))
	event("response.completed", fmt.Sprintf(`{"type":"response.completed","response":{"id":%q,"model":"gpt-5.1","status":"completed","output":[%s],"usage":{"input_tokens":2,"output_tokens":1,"total_tokens":3}}}`, id, item))
}

// ---------------------------------------------------------------------------
// Driver: clients
// ---------------------------------------------------------------------------

type wsLoadConn struct {
	conn   *coderws.Conn
	cancel context.CancelFunc
	events chan []byte
	err    error // valid after events is closed
}

func (c *wsLoadConn) close() {
	_ = c.conn.CloseNow()
	c.cancel()
}

type wsLoadUser struct {
	id, turn, generation int
	items                []*wsLoadItem
	conn                 *wsLoadConn
	prevID               string
	httpOnly, dead       bool
}

func (u *wsLoadUser) thread() string { return fmt.Sprintf("load-thread-%03d-%04d", u.id, u.generation) }

func (u *wsLoadUser) add(kind, size int) {
	u.items = append(u.items, &wsLoadItem{kind: kind, user: u.id, turn: u.turn, idx: len(u.items), size: size})
}

func (u *wsLoadUser) addText(size int) {
	for size > 0 {
		n := min(size, wsLoadItemMax)
		u.add(wsLoadTextItem, n)
		size -= n
	}
}

// newTurn appends one logical turn's input to the client-side history. Like
// Codex, the client keeps that input even when the turn later fails.
func (u *wsLoadUser) newTurn(size int, tool bool) int {
	u.turn++
	from := len(u.items)
	u.add(wsLoadMarkerItem, 0)
	if tool {
		u.add(wsLoadCallItem, 0)
		u.add(wsLoadOutputItem, size)
		u.addText(1 << 10)
	} else if wsLoadToolHistory && size >= wsLoadMiB {
		u.addToolHistory(size)
	} else {
		u.addText(size)
	}
	return from
}

type wsLoadAttempt struct {
	ok, gotContent bool
	status, code   int // handshake/HTTP status, WebSocket close code
	id, reason     string
	sent           int64
	retryAfter     time.Duration
}

type wsLoadResult struct {
	ok                       bool
	transport, id            string
	codes                    []int
	n426, n503               int
	wsAttempts, httpAttempts int
	wasted                   int64
}

type wsLoadDriver struct {
	env      wsLoadEnv
	ctx      context.Context
	cancel   context.CancelFunc
	upstream *wsLoadUpstream
	client   *http.Client

	mu        sync.Mutex
	failed    []string
	failures  int
	delivered map[string]wsLoadKey
	max       wsLoadMetrics
	started   time.Time
}

func (d *wsLoadDriver) fail(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failures++
	message := fmt.Sprintf(format, args...)
	if len(d.failed) < 50 {
		d.failed = append(d.failed, message)
	}
	fmt.Printf("WSLOAD_FAILURE %s\n", message)
}

func (d *wsLoadDriver) emit(line map[string]any) {
	line["candidate"], line["size_mib"], line["quota"] = d.env.candidate, d.env.sizeMiB, d.env.quota
	line["repeat"], line["users"], line["mode"], line["swap"] = d.env.repeat, d.env.users, d.env.mode, d.env.swap
	data, err := json.Marshal(line)
	if err != nil {
		d.fail("encode result line: %v", err)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	fmt.Printf("WSLOAD %s\n", data)
	if d.env.outFile != "" {
		f, err := os.OpenFile(d.env.outFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = f.Write(append(data, '\n'))
			_ = f.Close()
		}
	}
}

func (d *wsLoadDriver) diag(path string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.env.diagAddr+path, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("diag %s: status %d %s", path, resp.StatusCode, text)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// A dead gateway (OOM kill, crash) ends the run; the workflow keeps its files.
func (d *wsLoadDriver) must(path string, out any) {
	if err := d.diag(path, out); err != nil {
		d.fail("gateway diagnostics unreachable: %v", err)
		d.cancel()
	}
}

func (d *wsLoadDriver) metrics() wsLoadMetrics {
	var m wsLoadMetrics
	d.must("/snapshot", &m)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.max.PeakLedgerTotal = max(d.max.PeakLedgerTotal, m.PeakLedgerTotal)
	d.max.PeakLedgerWS = max(d.max.PeakLedgerWS, m.PeakLedgerWS)
	d.max.PeakHeapAlloc = max(d.max.PeakHeapAlloc, m.PeakHeapAlloc)
	d.max.PeakHeapInuse = max(d.max.PeakHeapInuse, m.PeakHeapInuse)
	d.max.PeakRSS = max(d.max.PeakRSS, m.PeakRSS)
	d.max.PeakCg = max(d.max.PeakCg, m.PeakCg)
	d.max.PeakSwap = max(d.max.PeakSwap, m.PeakSwap)
	d.max.CgPeak, d.max.SwapPeak, d.max.CgEvents = m.CgPeak, m.SwapPeak, m.CgEvents
	d.max.CPUSeconds, d.max.GCCPUSeconds, d.max.NumGC, d.max.WSDenied, d.max.Panics = m.CPUSeconds, m.GCCPUSeconds, m.NumGC, m.WSDenied, m.Panics
	return m
}

func (d *wsLoadDriver) sleep(t time.Duration) {
	select {
	case <-time.After(t):
	case <-d.ctx.Done():
	}
}

func (d *wsLoadDriver) dial(u *wsLoadUser) (*wsLoadConn, int, error) {
	ctx, cancel := context.WithCancel(d.ctx)
	timer := time.AfterFunc(time.Minute, cancel)
	conn, resp, err := coderws.Dial(ctx, "ws://"+d.env.gatewayAddr+"/v1/responses", &coderws.DialOptions{CompressionMode: coderws.CompressionDisabled, HTTPHeader: http.Header{"Thread-Id": {u.thread()}, "X-Fixture-User": {strconv.Itoa(u.id)}}})
	timer.Stop()
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if err != nil {
		cancel()
		return nil, status, err
	}
	conn.SetReadLimit(wsLoadMiB)
	c := &wsLoadConn{conn: conn, cancel: cancel, events: make(chan []byte, 256)}
	go func() {
		defer close(c.events)
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				c.err = err
				return
			}
			select {
			case c.events <- data:
			case <-ctx.Done():
				c.err = ctx.Err()
				return
			}
		}
	}()
	return c, status, nil
}

func (d *wsLoadDriver) drop(u *wsLoadUser) {
	if u.conn != nil {
		u.conn.close()
		u.conn = nil
	}
	u.prevID = ""
}

// send streams one response.create frame; from selects the incremental suffix.
func (d *wsLoadDriver) send(c *wsLoadConn, items []*wsLoadItem, previous string, tools bool) (int64, error) {
	ctx, cancel := context.WithTimeout(d.ctx, wsLoadTurnTimeout)
	defer cancel()
	w, err := c.conn.Writer(ctx, coderws.MessageText)
	if err != nil {
		return 0, err
	}
	counter := &wsLoadCounter{w: w}
	buffered := bufio.NewWriterSize(counter, 32<<10)
	if err = wsLoadWriteBody(buffered, items, previous, true, tools); err == nil {
		err = buffered.Flush()
	}
	if err == nil {
		err = w.Close()
	}
	return counter.n.Load(), err
}

func (d *wsLoadDriver) checkReply(key wsLoadKey, deltas string, completed []byte, path string) {
	want := wsLoadReplyText(key.user, key.turn)
	if got := gjson.GetBytes(completed, path).String(); got != want {
		d.fail("downstream completed text u=%d t=%d: got %.80q want %q", key.user, key.turn, got, want)
	}
	if deltas != want {
		d.fail("downstream deltas u=%d t=%d: got %.80q want %q", key.user, key.turn, deltas, want)
	}
}

func (d *wsLoadDriver) await(c *wsLoadConn, key wsLoadKey, limit time.Duration) wsLoadAttempt {
	var out wsLoadAttempt
	var deltas strings.Builder
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	events := 0
	for {
		select {
		case data, ok := <-c.events:
			if !ok {
				out.code = int(coderws.CloseStatus(c.err))
				if out.reason == "" && c.err != nil {
					out.reason = c.err.Error()
				}
				return out
			}
			events++
			switch gjson.GetBytes(data, "type").String() {
			case "response.output_text.delta":
				out.gotContent = true
				deltas.WriteString(gjson.GetBytes(data, "delta").String())
			case "response.completed":
				out.ok = true
				out.id = gjson.GetBytes(data, "response.id").String()
				d.checkReply(key, deltas.String(), data, "response.output.0.content.0.text")
				return out
			case "error", "response.failed":
				// Keep reading briefly to learn the close code that follows.
				out.reason = string(data[:min(len(data), 300)])
				timeout.Reset(10 * time.Second)
			}
		case <-timeout.C:
			out.code = -1
			if out.reason == "" {
				d.fail("timeout waiting %s for response.completed u=%d t=%d, received %d events", limit, key.user, key.turn, events)
				out.reason = "driver timeout"
			}
			return out
		case <-d.ctx.Done():
			out.code, out.reason = -1, "driver cancelled"
			return out
		}
	}
}

// attemptWS sends the current turn once: the new suffix on a live conversation,
// otherwise the whole history on a new connection.
func (d *wsLoadDriver) attemptWS(u *wsLoadUser, from int) wsLoadAttempt {
	key := wsLoadKey{u.id, u.turn}
	d.upstream.register(key, "ws", u.items)
	if u.conn == nil {
		conn, status, err := d.dial(u)
		if err != nil {
			return wsLoadAttempt{status: status, code: -2, reason: err.Error()}
		}
		u.conn, u.prevID = conn, ""
	}
	items, previous := u.items, ""
	if u.prevID != "" {
		items, previous = u.items[from:], u.prevID
	}
	sent, err := d.send(u.conn, items, previous, wsLoadHasTools(u.items))
	limit := wsLoadTurnTimeout
	if err != nil {
		limit = 30 * time.Second
	}
	out := d.await(u.conn, key, limit)
	out.sent = sent
	return out
}

func (d *wsLoadDriver) attemptHTTP(u *wsLoadUser) wsLoadAttempt {
	key := wsLoadKey{u.id, u.turn}
	items := u.items
	d.upstream.register(key, "http", items)
	tools := wsLoadHasTools(items)
	ctx, cancel := context.WithTimeout(d.ctx, wsLoadTurnTimeout)
	defer cancel()
	reader, writer := io.Pipe()
	counter := &wsLoadCounter{w: writer}
	written := make(chan struct{})
	go func() {
		defer close(written)
		buffered := bufio.NewWriterSize(counter, 32<<10)
		err := wsLoadWriteBody(buffered, items, "", false, tools)
		if err == nil {
			err = buffered.Flush()
		}
		_ = writer.CloseWithError(err)
	}()
	defer func() { _ = reader.Close(); <-written }()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+d.env.gatewayAddr+"/v1/responses", reader)
	if err != nil {
		return wsLoadAttempt{status: -1, reason: err.Error()}
	}
	req.ContentLength = wsLoadBodyLength(items, "", false, tools)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Thread-Id", u.thread())
	req.Header.Set("X-Fixture-User", strconv.Itoa(u.id))
	resp, err := d.client.Do(req)
	if err != nil {
		return wsLoadAttempt{status: -1, reason: err.Error(), sent: counter.n.Load()}
	}
	defer func() { _ = resp.Body.Close() }()
	out := wsLoadAttempt{status: resp.StatusCode}
	if resp.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		out.reason = string(text)
		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil {
			out.retryAfter = time.Duration(seconds) * time.Second
		}
		out.sent = counter.n.Load()
		return out
	}
	lines := bufio.NewReader(resp.Body)
	var deltas strings.Builder
	for {
		line, err := lines.ReadBytes('\n')
		if data, found := bytes.CutPrefix(line, []byte("data:")); found {
			data = bytes.TrimSpace(data)
			switch gjson.GetBytes(data, "type").String() {
			case "response.output_text.delta":
				out.gotContent = true
				deltas.WriteString(gjson.GetBytes(data, "delta").String())
			case "response.completed":
				out.ok = true
				out.id = gjson.GetBytes(data, "response.id").String()
				d.checkReply(key, deltas.String(), data, "response.output.0.content.0.text")
			case "error", "response.failed":
				out.reason = string(data[:min(len(data), 300)])
			}
		}
		if err != nil {
			break
		}
	}
	out.sent = counter.n.Load()
	return out
}

// deliver checks what the upstream received for the reply the client got and
// appends the assistant output to the client history.
func (d *wsLoadDriver) deliver(u *wsLoadUser, transport, id string) {
	key := wsLoadKey{u.id, u.turn}
	obs := d.upstream.observation(id)
	switch {
	case obs == nil || obs.key != key:
		d.fail("client u=%d t=%d got response %q that the upstream did not produce for this turn", key.user, key.turn, id)
	case transport == "ws" && !obs.ws, transport == "http" && !obs.http:
		d.fail("upstream body behind %s does not match the %s history of u=%d t=%d", id, transport, key.user, key.turn)
	}
	d.mu.Lock()
	d.delivered[id] = key
	d.mu.Unlock()
	u.add(wsLoadAssistantItem, 0)
	if transport == "ws" {
		u.prevID = id
	} else {
		d.drop(u)
	}
}

// once is a single WS attempt without client retries (S1-S4).
func (d *wsLoadDriver) once(u *wsLoadUser, from int) wsLoadResult {
	a := d.attemptWS(u, from)
	res := wsLoadResult{ok: a.ok, transport: "ws", id: a.id, wsAttempts: 1}
	if a.ok {
		d.deliver(u, "ws", a.id)
		return res
	}
	u.dead = true
	d.drop(u)
	res.wasted = a.sent
	if a.status == http.StatusUpgradeRequired {
		res.n426++
	} else {
		res.codes = append(res.codes, a.code)
	}
	// Quota closes are results to record; anything else is a broken run.
	if a.status != http.StatusUpgradeRequired && a.code != int(coderws.StatusTryAgainLater) && a.code != -1 {
		d.fail("unexpected WebSocket failure u=%d t=%d status=%d code=%d: %s", u.id, u.turn, a.status, a.code, a.reason)
	}
	fmt.Printf("WSLOAD_REJECT u=%d t=%d status=%d code=%d reason=%.200s\n", u.id, u.turn, a.status, a.code, a.reason)
	return res
}

// codex follows the Codex 0.179.0 retry rules described by the test plan.
func (d *wsLoadDriver) codex(u *wsLoadUser, from int) wsLoadResult {
	var res wsLoadResult
	if !u.httpOnly {
		for retries := 0; d.ctx.Err() == nil; {
			a := d.attemptWS(u, from)
			res.wsAttempts++
			if a.ok {
				d.deliver(u, "ws", a.id)
				res.ok, res.transport, res.id = true, "ws", a.id
				return res
			}
			d.drop(u)
			res.wasted += a.sent
			if a.status == http.StatusUpgradeRequired {
				res.n426++
				u.httpOnly = true
				break
			}
			res.codes = append(res.codes, a.code)
			if a.code == int(coderws.StatusMessageTooBig) && !a.gotContent {
				u.httpOnly = true
				break
			}
			retries++
			if retries > wsLoadCodexRetries {
				u.httpOnly = true
				break
			}
			d.sleep(wsLoadBackoff << (retries - 1))
		}
	}
	for busy := 0; d.ctx.Err() == nil; {
		a := d.attemptHTTP(u)
		res.httpAttempts++
		if a.ok {
			d.deliver(u, "http", a.id)
			res.ok, res.transport, res.id = true, "http", a.id
			return res
		}
		res.wasted += a.sent
		if a.status != http.StatusServiceUnavailable {
			d.fail("unexpected HTTP result u=%d t=%d status=%d: %s", u.id, u.turn, a.status, a.reason)
			break
		}
		res.n503++
		busy++
		if busy > wsLoadHTTPRetries {
			break
		}
		d.sleep(max(a.retryAfter, time.Second))
	}
	return res
}

// ---------------------------------------------------------------------------
// Driver: scenarios
// ---------------------------------------------------------------------------

func (d *wsLoadDriver) summarize(results []wsLoadResult) map[string]any {
	codes := map[string]int{}
	var ok, failed, n426, n503, ws, httpAttempts, overHTTP int
	var wasted int64
	bodies := []map[string]any{}
	for _, r := range results {
		for _, code := range r.codes {
			codes[strconv.Itoa(code)]++
		}
		n426 += r.n426
		n503 += r.n503
		ws += r.wsAttempts
		httpAttempts += r.httpAttempts
		wasted += r.wasted
		if !r.ok {
			failed++
			continue
		}
		ok++
		if r.transport == "http" {
			overHTTP++
		}
		if obs := d.upstream.observation(r.id); obs != nil {
			bodies = append(bodies, map[string]any{"user": obs.key.user, "turn": obs.key.turn, "len": obs.bytes, "sha256": obs.sha, "items": obs.items, "transport": r.transport})
		}
	}
	sort.Slice(bodies, func(i, j int) bool { return bodies[i]["user"].(int) < bodies[j]["user"].(int) })
	return map[string]any{"ok": ok, "failed": failed, "ok_over_http": overHTTP, "close_codes": codes, "http_426": n426, "http_503": n503, "ws_attempts": ws, "http_attempts": httpAttempts, "wasted_bytes": wasted, "upstream_bodies": bodies}
}

func (d *wsLoadDriver) sampleLine(phase string, extra map[string]any) {
	line := map[string]any{"type": "phase", "phase": phase, "gateway": d.metrics(), "elapsed_ms": time.Since(d.started).Milliseconds()}
	for k, v := range extra {
		line[k] = v
	}
	d.emit(line)
}

// waitFor polls until ready reports all entries, or records what it was waiting for.
func (d *wsLoadDriver) waitFor(what string, total int, ready func() int) {
	deadline := time.Now().Add(wsLoadTurnTimeout)
	for d.ctx.Err() == nil {
		got := ready()
		if got >= total {
			return
		}
		if time.Now().After(deadline) {
			d.fail("timeout after %s waiting for %s: %d of %d", wsLoadTurnTimeout, what, got, total)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type wsLoadFlight struct {
	users   []*wsLoadUser
	keys    []wsLoadKey
	results []wsLoadResult
	done    []atomic.Bool
	wg      sync.WaitGroup
}

func (d *wsLoadDriver) launch(users []*wsLoadUser, from []int, run func(*wsLoadUser, int) wsLoadResult) *wsLoadFlight {
	f := &wsLoadFlight{users: users, keys: make([]wsLoadKey, len(users)), results: make([]wsLoadResult, len(users)), done: make([]atomic.Bool, len(users))}
	for i, u := range users {
		f.keys[i] = wsLoadKey{u.id, u.turn}
		f.wg.Add(1)
		go func(i int, u *wsLoadUser, from int) {
			defer f.wg.Done()
			defer f.done[i].Store(true)
			f.results[i] = run(u, from)
		}(i, u, from[i])
	}
	return f
}

// settled waits until every turn either reached the upstream or already ended.
func (d *wsLoadDriver) settled(what string, f *wsLoadFlight) {
	d.waitFor(what+" (reach upstream or end)", len(f.users), func() int {
		n := 0
		for i, key := range f.keys {
			if f.done[i].Load() || d.upstream.arrivals(key) > 0 {
				n++
			}
		}
		return n
	})
}

// step runs one concurrent turn for the live users. When held, the upstream
// keeps every complete request until the waiting sample (and during) are done.
func (d *wsLoadDriver) step(name string, users []*wsLoadUser, size int, tool, held bool, during func() func()) {
	var live []*wsLoadUser
	var from []int
	for _, u := range users {
		if !u.dead {
			from = append(from, u.newTurn(size, tool))
			live = append(live, u)
		}
	}
	for _, u := range live {
		d.upstream.register(wsLoadKey{u.id, u.turn}, "ws", u.items) // digest outside the timed part
	}
	d.must("/reset", nil)
	before := d.metrics()
	start := time.Now()
	release := func() {}
	if held {
		release = d.upstream.hold()
	}
	f := d.launch(live, from, d.once)
	if held {
		d.settled(name, f)
		d.sleep(500 * time.Millisecond)
		waiting := d.metrics()
		admitted := 0
		for i := range f.keys {
			if !f.done[i].Load() {
				admitted++
			}
		}
		line := map[string]any{"admitted": admitted, "history_bytes": wsLoadHistoryBytes(live)}
		if admitted > 0 {
			line["ledger_ws_per_admitted"] = waiting.LedgerWS / int64(admitted)
			line["ledger_ws_copies"] = float64(waiting.LedgerWS) / float64(admitted) / float64(wsLoadHistoryBytes(live))
		}
		d.sampleLine(name+"-waiting", line)
	}
	finish := func() {}
	if during != nil {
		finish = during()
	}
	release()
	f.wg.Wait()
	finish()
	line := d.summarize(f.results)
	line["step_ms"] = time.Since(start).Milliseconds()
	line["history_bytes"] = wsLoadHistoryBytes(live)
	ok := line["ok"].(int)
	end := d.metrics()
	line["cpu_s_round"] = end.CPUSeconds - before.CPUSeconds
	line["gc_cpu_s_round"] = end.GCCPUSeconds - before.GCCPUSeconds
	line["num_gc_round"] = int64(end.NumGC) - int64(before.NumGC)
	if ok > 0 && len(live) > 0 {
		line["peak_ledger_ws_copies"] = float64(end.PeakLedgerWS) / float64(ok) / float64(wsLoadHistoryBytes(live))
	}
	d.sampleLine(name+"-end", line)
}

// Client-side length of one user's full history.
func wsLoadHistoryBytes(users []*wsLoadUser) int64 {
	if len(users) == 0 {
		return 1
	}
	return wsLoadBodyLength(users[0].items, "", true, wsLoadHasTools(users[0].items))
}

// mixHTTP posts ordinary HTTP requests while the WS turns are held (S6).
func (d *wsLoadDriver) mixHTTP(size int) func() func() {
	return func() func() {
		count := min(5, d.env.users)
		var users []*wsLoadUser
		var from []int
		for i := 0; i < count; i++ {
			u := &wsLoadUser{id: 101 + i, httpOnly: true}
			from = append(from, u.newTurn(size, false))
			users = append(users, u)
		}
		for _, u := range users {
			d.upstream.register(wsLoadKey{u.id, u.turn}, "http", u.items)
		}
		start := time.Now()
		f := d.launch(users, from, func(u *wsLoadUser, _ int) wsLoadResult {
			a := d.attemptHTTP(u)
			res := wsLoadResult{ok: a.ok, transport: "http", id: a.id, httpAttempts: 1}
			switch {
			case a.ok:
				d.deliver(u, "http", a.id)
			case a.status == http.StatusServiceUnavailable:
				res.n503, res.wasted = 1, a.sent
			default:
				d.fail("S6 HTTP u=%d status=%d: %s", u.id, a.status, a.reason)
			}
			return res
		})
		d.settled("S6 HTTP requests", f)
		d.sleep(500 * time.Millisecond)
		d.sampleLine("S6-waiting", map[string]any{"http_requests": count})
		return func() {
			f.wg.Wait()
			line := d.summarize(f.results)
			line["step_ms"] = time.Since(start).Milliseconds()
			d.sampleLine("S6-end", line)
		}
	}
}

func (d *wsLoadDriver) closeAll(users []*wsLoadUser) {
	for _, u := range users {
		d.drop(u)
	}
}

func (d *wsLoadDriver) waitReleased(what string) {
	deadline := time.Now().Add(90 * time.Second)
	for d.ctx.Err() == nil {
		m := d.metrics()
		if m.LedgerTotal == 0 && m.LedgerWS == 0 && m.ActiveWS == 0 {
			return
		}
		if time.Now().After(deadline) {
			d.fail("%s: after 90s ledger_total=%d ledger_ws=%d active_ws=%d", what, m.LedgerTotal, m.LedgerWS, m.ActiveWS)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (d *wsLoadDriver) codexRound(name string, users []*wsLoadUser) {
	var from []int
	for _, u := range users {
		from = append(from, u.newTurn(wsLoadRoundBytes, false))
	}
	d.must("/reset", nil)
	start := time.Now()
	f := d.launch(users, from, d.codex)
	f.wg.Wait()
	line := d.summarize(f.results)
	line["step_ms"] = time.Since(start).Milliseconds()
	d.sampleLine(name, line)
}

func (d *wsLoadDriver) disconnectScenario(users []*wsLoadUser) {
	var live []*wsLoadUser
	for _, u := range users {
		if !u.dead && u.conn != nil {
			live = append(live, u)
		}
	}
	if len(live) == 0 {
		d.emit(map[string]any{"type": "phase", "phase": "S5-skipped", "reason": "no live connection"})
		return
	}
	chosen := live[:min(5, max(1, len(live)/2))]
	d.must("/gc", nil)
	before := d.metrics()
	release := d.upstream.hold()
	d.must("/reset", nil)
	var wg sync.WaitGroup
	keys := make([]wsLoadKey, len(chosen))
	ended := make([]atomic.Bool, len(chosen))
	for i, u := range chosen {
		from := u.newTurn(wsLoadRoundBytes, false)
		keys[i] = wsLoadKey{u.id, u.turn}
		d.upstream.register(keys[i], "ws", u.items)
		wg.Add(1)
		go func(i int, u *wsLoadUser, from int) {
			defer wg.Done()
			if _, err := d.send(u.conn, u.items[from:], u.prevID, wsLoadHasTools(u.items)); err != nil {
				ended[i].Store(true)
			}
		}(i, u, from)
	}
	d.waitFor("S5 turns to reach upstream", len(chosen), func() int {
		n := 0
		for i, key := range keys {
			if ended[i].Load() || d.upstream.arrivals(key) > 0 {
				n++
			}
		}
		return n
	})
	wg.Wait()
	for _, u := range chosen {
		d.drop(u)
	}
	d.sleep(time.Second)
	d.sampleLine("S5-disconnected", map[string]any{"disconnected": len(chosen), "ledger_ws_before": before.LedgerWS})
	release()
	deadline := time.Now().Add(time.Minute)
	for d.ctx.Err() == nil && before.LedgerWS > 0 {
		m := d.metrics()
		if m.LedgerWS < before.LedgerWS && m.ActiveWS <= before.ActiveWS-int64(len(chosen)) {
			break
		}
		if time.Now().After(deadline) {
			d.fail("S5: disconnected users did not return quota: ws ledger before=%d now=%d active_ws before=%d now=%d", before.LedgerWS, m.LedgerWS, before.ActiveWS, m.ActiveWS)
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	d.sampleLine("S5-released", nil)
	d.codexRound("S5-reconnect", chosen)
}

func (d *wsLoadDriver) scenarios(users []*wsLoadUser) {
	total := d.env.sizeMiB * wsLoadMiB
	if total >= 64*wsLoadMiB && total < 100*wsLoadMiB {
		total = wsLoadFrameMax
	}
	frames := []int{total}
	if total > wsLoadFrameMax {
		frames = []int{wsLoadGrowFrame, total - wsLoadGrowFrame}
	}
	for i, size := range frames {
		if i < len(frames)-1 {
			d.step("S1-build", users, size, false, false, nil)
		} else {
			d.step("S1S2", users, size, false, true, d.mixHTTP(min(d.env.sizeMiB, 22)*wsLoadMiB))
		}
	}
	d.step("S3-round1", users, wsLoadRoundBytes, false, true, nil)
	d.step("S3-round2-tools", users, wsLoadRoundBytes, true, true, nil)
	d.step("S3-round3", users, wsLoadRoundBytes, false, true, nil)

	d.must("/reset", nil)
	d.sleep(5 * time.Second)
	d.sampleLine("S4-idle-natural", nil)
	d.must("/gc", nil)
	d.sampleLine("S4-idle-gc", nil)

	d.disconnectScenario(users)

	// S7: every user resends a full history at once and retries like Codex.
	for _, round := range []string{"S7", "S7-filled"} {
		d.closeAll(users)
		d.waitReleased(round + " start")
		for _, u := range users {
			u.dead, u.httpOnly = false, false
			u.generation++
		}
		d.upstream.setDelay(3 * time.Second)
		if round == "S7-filled" {
			// Leave roughly two users' worth of WS quota free.
			leave := min(int64(d.env.sizeMiB)*6*wsLoadMiB, d.env.ws)
			d.must("/fill?leave="+strconv.FormatInt(leave, 10), nil)
			d.sampleLine("S7-filled-quota", map[string]any{"ws_quota_left": leave})
		}
		d.codexRound(round, users)
		d.upstream.setDelay(0)
		if round == "S7-filled" {
			d.must("/unfill", nil)
		}
	}
}

// frameSizes mirrors the first-turn framing used by scenarios.
func (d *wsLoadDriver) frameSizes() []int {
	total := d.env.sizeMiB * wsLoadMiB
	if total >= 64*wsLoadMiB && total < 100*wsLoadMiB {
		total = wsLoadFrameMax
	}
	return []int{total}
}

// continuation builds each history with one first turn and then runs the three
// S3 rounds, held so waiting ledger copies can be read.
func (d *wsLoadDriver) continuation(users []*wsLoadUser, held bool) {
	for _, size := range d.frameSizes() {
		d.step("S1S2", users, size, false, false, nil)
	}
	d.step("S3-round1", users, wsLoadRoundBytes, false, held, nil)
	d.step("S3-round2-tools", users, wsLoadRoundBytes, true, held, nil)
	d.step("S3-round3", users, wsLoadRoundBytes, false, held, nil)
}

// speed times continuation rounds without any upstream hold.
func (d *wsLoadDriver) speed(users []*wsLoadUser) {
	d.continuation(users, false)
	for i := 1; i <= 6; i++ {
		d.step("C"+strconv.Itoa(i), users, wsLoadRoundBytes, false, false, nil)
	}
}

// s7Filled runs only the quota-filled full resend. solo skips all earlier
// gateway traffic; residue first runs the continuation rounds; scavenge also
// returns freed memory to the OS before measuring.
func (d *wsLoadDriver) s7Filled(users []*wsLoadUser) {
	if d.env.variant == "solo" {
		for _, u := range users {
			u.newTurn(d.frameSizes()[0], false)
		}
	} else {
		d.continuation(users, false)
		d.closeAll(users)
		d.waitReleased("s7 start")
	}
	for _, u := range users {
		u.dead, u.httpOnly = false, false
		u.generation++
	}
	if d.env.variant == "scavenge" {
		d.must("/scavenge", nil)
	}
	d.upstream.setDelay(3 * time.Second)
	leave := min(int64(d.env.sizeMiB)*6*wsLoadMiB, d.env.ws)
	d.must("/fill?leave="+strconv.FormatInt(leave, 10), nil)
	d.sampleLine("S7-filled-quota", map[string]any{"ws_quota_left": leave})
	d.codexRound("S7-filled", users)
	d.upstream.setDelay(0)
	d.must("/unfill", nil)
}

// soak mixes continuations, idling, disconnects and HTTP requests for a long time.
func (d *wsLoadDriver) soak(users []*wsLoadUser) {
	base := min(d.env.sizeMiB, 63) * wsLoadMiB
	limit := int64(64*wsLoadMiB - 256<<10)
	var mu sync.Mutex
	var results []wsLoadResult
	counts := map[string]int{}
	note := func(action string, r *wsLoadResult) {
		mu.Lock()
		defer mu.Unlock()
		counts[action]++
		if r != nil {
			results = append(results, *r)
		}
	}
	d.upstream.setDelay(time.Second)
	end := time.Now().Add(time.Duration(d.env.soakSeconds) * time.Second)
	var wg sync.WaitGroup
	for _, u := range users {
		wg.Add(1)
		go func(u *wsLoadUser) {
			defer wg.Done()
			state := uint64(u.id)*0x9e3779b97f4a7c15 + uint64(d.env.repeat)
			httpTurns := 0
			reset := func() {
				d.drop(u)
				u.items, u.httpOnly, httpTurns = nil, false, 0
				u.generation++
			}
			turn := func(action string) {
				if len(u.items) == 0 {
					from := u.newTurn(base, false)
					r := d.codex(u, from)
					note("first", &r)
					return
				}
				from := u.newTurn(16<<10, false)
				r := d.codex(u, from)
				note(action, &r)
				if r.transport == "http" {
					httpTurns++
				}
			}
			for time.Now().Before(end) && d.ctx.Err() == nil {
				state = wsLoadNext(state)
				switch p := state % 100; {
				case p < 50:
					turn("continue")
				case p < 70:
					note("idle", nil)
					d.sleep(time.Duration(2+state>>32%7) * time.Second)
				case p < 85 && u.conn != nil && u.prevID != "":
					from := u.newTurn(16<<10, false)
					key := wsLoadKey{u.id, u.turn}
					d.upstream.register(key, "ws", u.items)
					if _, err := d.send(u.conn, u.items[from:], u.prevID, false); err == nil {
						d.waitFor("soak turn to reach upstream or close", 1, func() int {
							if d.upstream.arrivals(key) > 0 {
								return 1
							}
							select {
							case _, open := <-u.conn.events:
								if !open {
									return 1
								}
							default:
							}
							return 0
						})
					}
					d.drop(u)
					note("disconnect_waiting", nil)
				case p < 95:
					d.drop(u)
					turn("reconnect")
				default:
					reset()
					note("new_conversation", nil)
				}
				if len(u.items) > 0 && (httpTurns >= 3 || wsLoadBodyLength(u.items, "", true, false) > limit) {
					reset()
					note("compact", nil)
				}
			}
		}(u)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; time.Now().Before(end) && d.ctx.Err() == nil; i++ {
			u := &wsLoadUser{id: 101 + i%5, turn: i, httpOnly: true}
			from := u.newTurn(min(d.env.sizeMiB, 22)*wsLoadMiB, false)
			r := d.codex(u, from)
			note("http", &r)
			d.sleep(5 * time.Second)
		}
	}()
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	d.must("/reset", nil)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	hard := time.NewTimer(time.Until(end) + 2*wsLoadTurnTimeout)
	defer hard.Stop()
	for running := true; running; {
		select {
		case <-finished:
			running = false
		case <-ticker.C:
			mu.Lock()
			snapshot := map[string]int{}
			for k, v := range counts {
				snapshot[k] = v
			}
			mu.Unlock()
			d.sampleLine("soak-sample", map[string]any{"actions": snapshot})
			d.must("/reset", nil)
		case <-hard.C:
			d.fail("soak users did not finish %s after the deadline", 2*wsLoadTurnTimeout)
			d.cancel()
			<-finished
			running = false
		}
	}
	d.upstream.setDelay(0)
	line := d.summarize(results)
	delete(line, "upstream_bodies")
	line["actions"] = counts
	d.sampleLine("soak-end", line)
	d.closeAll(users)
	d.waitReleased("soak end")
	d.must("/reset", nil)
	d.sleep(30 * time.Second)
	d.sampleLine("soak-idle-natural", nil)
	d.must("/gc", nil)
	d.sampleLine("soak-idle-gc", nil)
}

// checkBilling verifies exactly one record per completed response and per
// completed logical turn.
func (d *wsLoadDriver) checkBilling() map[string]any {
	d.mu.Lock()
	delivered := make(map[string]wsLoadKey, len(d.delivered))
	for id, key := range d.delivered {
		delivered[id] = key
	}
	d.mu.Unlock()
	var records []wsLoadBilled
	billed := map[string]int{}
	for deadline := time.Now().Add(30 * time.Second); ; {
		records = nil
		d.must("/billing", &records)
		clear(billed)
		for _, r := range records {
			billed[r.RequestID] += r.Count
		}
		missing := 0
		for id := range delivered {
			if billed[id] == 0 {
				missing++
			}
		}
		if missing == 0 || time.Now().After(deadline) || d.ctx.Err() != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	perTurn := map[wsLoadKey]int{}
	unknown := 0
	for _, r := range records {
		obs := d.upstream.observation(r.RequestID)
		if obs == nil || int64(obs.key.user) != r.User {
			unknown++
			d.fail("billing record user=%d request=%q matches no upstream generation of that user", r.User, r.RequestID)
			continue
		}
		if r.Count != 1 {
			d.fail("response %s billed %d times", r.RequestID, r.Count)
		}
		perTurn[obs.key] += r.Count
	}
	histogram := map[string]int{}
	completed := map[wsLoadKey]bool{}
	for id, key := range delivered {
		completed[key] = true
		if billed[id] != 1 {
			d.fail("completed response %s (u=%d t=%d) billed %d times", id, key.user, key.turn, billed[id])
		}
	}
	for key := range completed {
		histogram[strconv.Itoa(perTurn[key])]++
		if perTurn[key] != 1 {
			d.fail("completed logical turn u=%d t=%d billed %d times", key.user, key.turn, perTurn[key])
		}
	}
	abandoned := 0
	for key, n := range perTurn {
		if !completed[key] {
			abandoned += n
		}
	}
	d.upstream.mu.Lock()
	generations := len(d.upstream.seen)
	for id, obs := range d.upstream.seen {
		if !obs.ws && !obs.http {
			d.failures++
			d.failed = append(d.failed, "upstream generation with wrong content: "+id)
		}
	}
	d.upstream.mu.Unlock()
	return map[string]any{"records": len(records), "upstream_generations": generations, "completed_responses": len(delivered), "bills_per_completed_logical_turn": histogram, "bills_for_turns_never_delivered": abandoned, "unknown_records": unknown}
}

func wsLoadDrive(t *testing.T, env wsLoadEnv) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	d := &wsLoadDriver{env: env, ctx: ctx, cancel: cancel, delivered: map[string]wsLoadKey{}, started: time.Now(), client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64}}}
	d.upstream = &wsLoadUpstream{ctx: ctx, expect: map[wsLoadKey]*wsLoadExpect{}, attempts: map[wsLoadKey]int{}, seen: map[string]*wsLoadObservation{}, arrived: map[wsLoadKey]int{}, failures: d.fail}
	listener, err := net.Listen("tcp", env.upstreamAddr)
	require.NoError(t, err)
	server := &http.Server{ReadHeaderTimeout: 30 * time.Second, Handler: d.upstream}
	go func() { _ = server.Serve(listener) }()
	defer func() { _ = server.Close() }()

	var baseline wsLoadMetrics
	for deadline := time.Now().Add(2 * time.Minute); ; {
		if err = d.diag("/snapshot", &baseline); err == nil {
			break
		}
		require.False(t, time.Now().After(deadline), "gateway diagnostics not reachable after 2m: %v", err)
		time.Sleep(200 * time.Millisecond)
	}
	defer func() { _ = d.diag("/shutdown", nil) }()
	d.must("/gc", nil)
	d.sampleLine("S0-empty", nil)
	baseline = d.metrics()

	users := make([]*wsLoadUser, env.users)
	for i := range users {
		users[i] = &wsLoadUser{id: i + 1}
	}
	switch env.mode {
	case "soak":
		d.soak(users)
	case "speed":
		d.speed(users)
	case "toolhist":
		wsLoadToolHistory = true
		wsLoadEnvelopeLimit = 96 * wsLoadMiB
		wsLoadSearchAsOutput = env.variant == "output"
		d.continuation(users, true)
	case "s7":
		d.s7Filled(users)
	default:
		d.scenarios(users)
	}

	// S8: everything disconnects; quota, handlers and goroutines must return.
	d.closeAll(users)
	d.waitReleased("S8")
	d.client.CloseIdleConnections()
	goroutines := 0
	for deadline := time.Now().Add(30 * time.Second); d.ctx.Err() == nil; {
		goroutines = d.metrics().Goroutines
		if goroutines <= baseline.Goroutines+150 {
			break
		}
		if time.Now().After(deadline) {
			d.fail("S8: %d goroutines remain, %d at start", goroutines, baseline.Goroutines)
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	d.must("/gc", nil)
	d.sampleLine("S8-closed", map[string]any{"goroutines_at_start": baseline.Goroutines})

	billing := d.checkBilling()
	var stats map[string]int64
	d.must("/stats", &stats)
	d.emit(map[string]any{"type": "stats", "stats": stats})
	d.metrics()
	d.mu.Lock()
	peaks, failures, failed := d.max, d.failures, append([]string(nil), d.failed...)
	d.mu.Unlock()
	if peaks.Panics != 0 {
		failures++
		failed = append(failed, fmt.Sprintf("gateway recovered %d panics", peaks.Panics))
	}
	d.emit(map[string]any{"type": "summary", "elapsed_ms": time.Since(d.started).Milliseconds(), "failures": failures, "failed": failed, "billing": billing, "max": peaks})
	if failures > 0 {
		t.Fatalf("%d failures, first ones: %s", failures, strings.Join(failed, "\n"))
	}
}
