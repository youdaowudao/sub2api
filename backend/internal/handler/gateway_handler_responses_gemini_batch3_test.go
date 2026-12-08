//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

type batch3ResponsesCache struct {
	service.GatewayCache
	mu         sync.Mutex
	entries    map[string][]byte
	gets, sets int
	read       func(context.Context) error
}

func (s *batch3ResponsesCache) GetSessionAccountID(context.Context, int64, string) (int64, error) {
	return 0, service.ErrStickySessionNotFound
}
func (*batch3ResponsesCache) SetSessionAccountID(context.Context, int64, string, int64, time.Duration) error {
	return nil
}
func (*batch3ResponsesCache) RefreshSessionTTL(context.Context, int64, string, time.Duration) error {
	return nil
}
func (*batch3ResponsesCache) DeleteSessionAccountID(context.Context, int64, string) error { return nil }
func (s *batch3ResponsesCache) GetGeminiResponsesState(ctx context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	s.gets++
	payload := append([]byte(nil), s.entries[key]...)
	s.mu.Unlock()
	if s.read != nil {
		if err := s.read(ctx); err != nil {
			return nil, err
		}
	}
	return payload, nil
}
func (s *batch3ResponsesCache) SetGeminiResponsesState(_ context.Context, key string, value []byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	if s.entries == nil {
		s.entries = map[string][]byte{}
	}
	s.entries[key] = append([]byte(nil), value...)
	return nil
}

type batch3ResponsesUpstream struct {
	service.HTTPUpstream
	urls    []string
	bodies  [][]byte
	respond func(int, *http.Request) *http.Response
}

func (s *batch3ResponsesUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	s.urls = append(s.urls, req.URL.String())
	s.bodies = append(s.bodies, body)
	if s.respond != nil {
		if response := s.respond(len(s.urls), req); response != nil {
			return response, nil
		}
	}
	payload := `{"candidates":[{"content":{"role":"model","parts":[{"text":"Gemini answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":3}}`
	contentType := "application/json"
	if strings.Contains(req.URL.Path, "streamGenerateContent") {
		payload = "data: " + payload + "\n\n"
		contentType = "text/event-stream"
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
}
func (s *batch3ResponsesUpstream) DoWithTLS(req *http.Request, proxy string, accountID int64, concurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxy, accountID, concurrency)
}

type batch3ResponsesSlots struct {
	*fakeConcurrencyCache
	held            atomic.Int64
	waitOnce        bool
	acquires        int
	cancelWait      context.CancelFunc
	accountHeld     atomic.Int64
	accountAcquires int
	waitAccountOnce bool
	onUserRelease   func()
}

func (s *batch3ResponsesSlots) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	s.acquires++
	if s.waitOnce && s.acquires == 1 {
		if s.cancelWait != nil {
			s.cancelWait()
		}
		return false, nil
	}
	s.held.Add(1)
	return true, nil
}
func (s *batch3ResponsesSlots) ReleaseUserSlot(context.Context, int64, string) error {
	if s.onUserRelease != nil {
		s.onUserRelease()
	}
	s.held.Add(-1)
	return nil
}
func (s *batch3ResponsesSlots) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	s.accountAcquires++
	if s.waitAccountOnce && s.accountAcquires <= 2 {
		return false, nil
	}
	s.accountHeld.Add(1)
	return true, nil
}
func (s *batch3ResponsesSlots) ReleaseAccountSlot(context.Context, int64, string) error {
	s.accountHeld.Add(-1)
	return nil
}

type batch3Groups struct {
	*fakeGroupRepo
	groups map[int64]*service.Group
}

func (r *batch3Groups) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return r.groups[id], nil
}
func (r *batch3Groups) GetByIDLite(ctx context.Context, id int64) (*service.Group, error) {
	return r.GetByID(ctx, id)
}

type batch3ResponsesFixture struct {
	h           *GatewayHandler
	group       *service.Group
	cache       *batch3ResponsesCache
	upstream    *batch3ResponsesUpstream
	slots       *batch3ResponsesSlots
	scheduler   *fakeSchedulerCache
	beforeWrite func([]byte)
	groups      *batch3Groups
}

type batch3CheckingWriter struct {
	*httptest.ResponseRecorder
	before func([]byte)
}

func (w *batch3CheckingWriter) Write(p []byte) (int, error) {
	if w.before != nil {
		w.before(p)
	}
	return w.ResponseRecorder.Write(p)
}

func newBatch3ResponsesFixture(t *testing.T) *batch3ResponsesFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &batch3ResponsesFixture{
		group: &service.Group{ID: 9380, Hydrated: true, Platform: service.PlatformGemini, Status: service.StatusActive, RateMultiplier: 1},
		cache: &batch3ResponsesCache{}, upstream: &batch3ResponsesUpstream{},
		slots: &batch3ResponsesSlots{fakeConcurrencyCache: &fakeConcurrencyCache{}},
	}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	cfg.Gateway.Scheduling.FallbackWaitTimeout = time.Second
	cfg.Gateway.Scheduling.FallbackMaxWaiting = 1
	account := &service.Account{
		ID: 9381, Name: "synthetic-gemini", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey,
		Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials:   map[string]any{"api_key": "synthetic-test-key", "base_url": "https://generativelanguage.googleapis.com"},
		AccountGroups: []service.AccountGroup{{AccountID: 9381, GroupID: f.group.ID}},
	}
	f.scheduler = &fakeSchedulerCache{accounts: []*service.Account{account}}
	snapshot := service.NewSchedulerSnapshotService(f.scheduler, nil, nil, nil, nil)
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	usageRepo := &openAIWSUsageHandlerUsageLogRepoStub{created: make(chan *service.UsageLog, 16)}
	f.groups = &batch3Groups{fakeGroupRepo: &fakeGroupRepo{group: f.group}, groups: map[int64]*service.Group{f.group.ID: f.group}}
	groupRepo := f.groups
	concurrency := service.NewConcurrencyService(f.slots)
	gateway := service.NewGatewayService(
		nil, groupRepo, usageRepo, &compatStreamUsageBillingRepo{}, nil, nil, nil, f.cache, cfg,
		snapshot, concurrency, service.NewBillingService(cfg, nil), nil, billingCache, nil, f.upstream,
		&service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	f.h = &GatewayHandler{
		gatewayService: gateway, billingCacheService: billingCache, cfg: cfg,
		maxAccountSwitches: 1, maxAccountSwitchesGemini: 1,
		geminiCompatService: service.NewGeminiMessagesCompatService(nil, groupRepo, f.cache, snapshot, nil, nil, f.upstream, nil, cfg),
		concurrencyHelper:   NewConcurrencyHelper(concurrency, SSEPingFormatComment, time.Millisecond),
	}
	return f
}

func (f *batch3ResponsesFixture) request(t *testing.T, ctx context.Context, userID, keyID, groupID int64, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(&batch3CheckingWriter{ResponseRecorder: recorder, before: f.beforeWrite})
	group := *f.group
	group.ID = groupID
	key := &service.APIKey{ID: keyID, UserID: userID, GroupID: &groupID, Group: &group, Status: service.StatusActive,
		User: &service.User{ID: userID, Balance: 100, Concurrency: 1}}
	ctx = context.WithValue(ctx, ctxkey.Group, &group)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware.ContextKeyAPIKey), key)
	c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID, Concurrency: 1})
	f.h.Responses(c)
	return recorder
}

// This is an old-handler RED target: all fixture APIs existed before this batch.
func TestGatewayResponses_GeminiNativeCompat(t *testing.T) {
	for _, stream := range []bool{false, true} {
		name := "json"
		if stream {
			name = "sse"
		}
		t.Run(name, func(t *testing.T) {
			f := newBatch3ResponsesFixture(t)
			f.beforeWrite = func(p []byte) {
				if strings.Contains(string(p), "event: response.completed") || (!stream && gjson.GetBytes(p, "object").String() == "response") {
					require.Equal(t, 1, f.cache.sets, "history must be saved before delivering the terminal result")
				}
			}
			body, err := json.Marshal(map[string]any{"model": "gemini-2.5-flash", "input": "hello", "stream": stream})
			require.NoError(t, err)
			rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(body))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.Len(t, f.upstream.urls, 1)
			require.Contains(t, f.upstream.urls[0], "generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:")
			require.NotContains(t, f.upstream.urls[0], "anthropic.com")
			require.Contains(t, rec.Body.String(), "Gemini answer")
			if stream {
				require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.completed"))
				require.NotContains(t, rec.Body.String(), "event: response.failed")
			} else {
				require.Equal(t, "response", gjson.Get(rec.Body.String(), "object").String())
				require.Equal(t, int64(12), gjson.Get(rec.Body.String(), "usage.input_tokens").Int())
				require.Equal(t, int64(3), gjson.Get(rec.Body.String(), "usage.output_tokens").Int())
			}
			require.Equal(t, 1, f.cache.sets, "persist once before completing the response")
			require.Zero(t, f.cache.gets)
			require.Zero(t, f.slots.held.Load())
		})
	}
}

func TestGatewayResponses_GeminiContinuationOwnership(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":"first turn","instructions":"first instructions"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	id := gjson.Get(rec.Body.String(), "id").String()
	require.NotEmpty(t, id)
	body, err := json.Marshal(map[string]any{"model": "gemini-2.5-flash", "previous_response_id": id, "input": "second turn", "instructions": "new instructions"})
	require.NoError(t, err)
	for _, tc := range []struct {
		name        string
		user, group int64
	}{
		{"other user", 9390, f.group.ID}, {"other group", 9382, f.group.ID + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejected := f.request(t, context.Background(), tc.user, 9384, tc.group, string(body))
			require.Equal(t, http.StatusBadRequest, rejected.Code, rejected.Body.String())
			require.Equal(t, "previous_response_not_found", gjson.Get(rejected.Body.String(), "error.code").String())
			require.Equal(t, "previous_response_id", gjson.Get(rejected.Body.String(), "error.param").String())
			require.Len(t, f.upstream.urls, 1, "rejected replay must not generate")
		})
	}
	f.cache.read = func(context.Context) error {
		require.Equal(t, int64(1), f.slots.held.Load(), "history is read inside the user slot")
		return nil
	}
	continued := f.request(t, context.Background(), 9382, 9384, f.group.ID, string(body))
	require.Equal(t, http.StatusOK, continued.Code, continued.Body.String())
	require.Len(t, f.upstream.bodies, 2)
	require.Contains(t, string(f.upstream.bodies[1]), "first turn")
	require.Contains(t, string(f.upstream.bodies[1]), "Gemini answer")
	require.Contains(t, string(f.upstream.bodies[1]), "second turn")
	require.Contains(t, string(f.upstream.bodies[1]), "new instructions")
	require.NotContains(t, string(f.upstream.bodies[1]), "first instructions")
	require.Equal(t, 3, f.cache.gets)
	require.Equal(t, 2, f.cache.sets)
	require.Zero(t, f.slots.held.Load())
}

func TestGatewayResponses_GeminiHistoryReadFailureAfterWait(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	f.slots.waitOnce = true
	f.cache.read = func(context.Context) error {
		require.Equal(t, int64(1), f.slots.held.Load())
		return errors.New("synthetic history unavailable")
	}
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID,
		`{"model":"gemini-2.5-flash","input":"next","stream":true,"previous_response_id":"resp_previous"}`)
	require.Equal(t, http.StatusOK, rec.Code, "slot heartbeat already committed HTTP 200")
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"), rec.Body.String())
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
	require.NotContains(t, rec.Body.String(), "event: response.completed")
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		require.False(t, strings.HasPrefix(line, "{"), "a committed stream must not receive a standalone JSON response")
	}
	require.Empty(t, f.upstream.urls)
	require.Equal(t, 1, f.cache.gets)
	require.Zero(t, f.cache.sets)
	require.Zero(t, f.slots.held.Load())
}

func TestGatewayResponses_GeminiHistoryReadCancellation(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.cache.read = func(readCtx context.Context) error { cancel(); <-readCtx.Done(); return readCtx.Err() }
	rec := f.request(t, ctx, 9382, 9383, f.group.ID,
		`{"model":"gemini-2.5-flash","input":"next","previous_response_id":"resp_previous"}`)
	require.Zero(t, rec.Body.Len(), "client cancellation must not become previous_response_not_found")
	require.Empty(t, f.upstream.urls)
	require.Equal(t, 1, f.cache.gets)
	require.Zero(t, f.slots.held.Load())
}

func TestGatewayResponses_GeminiCancelledUserWaitDoesNotReadHistory(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.slots.waitOnce, f.slots.cancelWait = true, cancel
	rec := f.request(t, ctx, 9382, 9383, f.group.ID,
		`{"model":"gemini-2.5-flash","input":"next","previous_response_id":"resp_previous"}`)
	require.Zero(t, f.cache.gets, "waiting for admission must not load conversation history")
	require.Zero(t, f.cache.sets)
	require.Empty(t, f.upstream.urls)
	// The pre-existing concurrency handler reports a cancelled wait as 499.
	// Preserve that response while ensuring no Gemini history or generation ran.
	require.Equal(t, statusClientClosedRequest, rec.Code)
	require.Equal(t, "context canceled", gjson.Get(rec.Body.String(), "error.message").String())
	require.Equal(t, "api_error", gjson.Get(rec.Body.String(), "error.type").String())
	require.Zero(t, f.slots.held.Load())
}

type batch3ReservationCache struct {
	*handlerInflightCache
	amount    float64
	amounts   []float64
	onReserve func()
}

func (s *batch3ReservationCache) ReserveInflightBalance(ctx context.Context, userID int64, id string, amount, balance float64, ttl time.Duration) (bool, float64, error) {
	s.amount = amount
	s.amounts = append(s.amounts, amount)
	if s.onReserve != nil {
		s.onReserve()
	}
	return s.handlerInflightCache.ReserveInflightBalance(ctx, userID, id, amount, balance, ttl)
}

func TestGatewayResponses_GeminiReservesReplayedHistory(t *testing.T) {
	t.Run("native", func(t *testing.T) { testGatewayResponsesReservesReplayedHistory(t, false) })
	t.Run("fallback", func(t *testing.T) { testGatewayResponsesReservesReplayedHistory(t, true) })
}

func testGatewayResponsesReservesReplayedHistory(t *testing.T, fallback bool) {
	t.Helper()
	// Use a model with built-in pricing so the test reaches balance reservation.
	f := newBatch3ResponsesFixture(t)
	firstBody, err := json.Marshal(map[string]any{"model": "gemini-4-carbon", "input": strings.Repeat("long history ", 2000)})
	require.NoError(t, err)
	first := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(firstBody))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	id := gjson.Get(first.Body.String(), "id").String()
	require.NotEmpty(t, id)
	if fallback {
		fallbackGroup := *f.group
		fallbackGroup.ID++
		f.groups.groups[fallbackGroup.ID] = &fallbackGroup
		f.group.Platform, f.group.ClaudeCodeOnly, f.group.FallbackGroupID = service.PlatformAnthropic, true, &fallbackGroup.ID
	}
	var stored struct {
		Items []json.RawMessage `json:"items"`
	}
	for _, value := range f.cache.entries {
		require.NoError(t, json.Unmarshal(value, &stored))
	}
	require.NotEmpty(t, stored.Items)
	current := json.RawMessage(`{"type":"message","role":"user","content":"next"}`)
	body, err := json.Marshal(map[string]any{"model": "gemini-4-carbon", "previous_response_id": id, "input": []json.RawMessage{current}, "store": false})
	require.NoError(t, err)
	combined := append(append([]json.RawMessage(nil), stored.Items...), current)
	input, err := json.Marshal(combined)
	require.NoError(t, err)
	expectedBody, err := sjson.SetRawBytes(body, "input", input)
	require.NoError(t, err)
	expectedBody, err = sjson.DeleteBytes(expectedBody, "previous_response_id")
	require.NoError(t, err)

	f.h.cfg.RunMode = "standard"
	f.h.cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60, MaxInputTokens: 100000}
	reservation := &batch3ReservationCache{handlerInflightCache: newHandlerInflightCache(100)}
	reservation.onReserve = func() {
		require.Equal(t, 1, f.cache.gets, "the history must have been read before the reservation")
		require.Equal(t, int64(1), f.slots.held.Load())
	}
	billing := service.NewBillingCacheService(reservation, nil, nil, nil, nil, nil, f.h.cfg, nil)
	t.Cleanup(billing.Stop)
	f.h.billingCacheService = billing
	key := &service.APIKey{ID: 9383, UserID: 9382, GroupID: &f.group.ID, Group: f.group, User: &service.User{ID: 9382, Balance: 100}}
	expected, priced := f.h.gatewayService.EstimateInflightReservation(context.Background(), key, tokenInflightEstimate("gemini-4-carbon", expectedBody))
	require.True(t, priced)
	shortEstimate, shortPriced := f.h.gatewayService.EstimateInflightReservation(context.Background(), key, tokenInflightEstimate("gemini-4-carbon", body))
	require.True(t, shortPriced)
	require.Greater(t, expected, shortEstimate, "the fixture must distinguish replayed history from the short continuation")
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(body))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.InDelta(t, expected, reservation.amount, 1e-12)
	require.Equal(t, 1, f.cache.gets)
	require.Zero(t, f.slots.held.Load())
}

func TestGatewayResponses_GeminiRetryReusesHistory(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	first := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":"history to replay"}`)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	id := gjson.Get(first.Body.String(), "id").String()
	secondAccount := *f.scheduler.accounts[0]
	secondAccount.ID = 9391
	secondAccount.Priority = f.scheduler.accounts[0].Priority + 1
	f.scheduler.accounts = append(f.scheduler.accounts, &secondAccount)
	f.upstream.respond = func(call int, req *http.Request) *http.Response {
		if call == 2 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"synthetic unavailable"}}`))}
		}
		return nil
	}
	body, err := json.Marshal(map[string]any{"model": "gemini-2.5-flash", "previous_response_id": id, "input": "retry turn"})
	require.NoError(t, err)
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(body))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, f.upstream.bodies, 3)
	require.Equal(t, 1, f.cache.gets, "changing accounts must not fetch or append history a second time")
	for _, request := range f.upstream.bodies[1:] {
		require.Contains(t, string(request), "history to replay")
		require.Contains(t, string(request), "retry turn")
	}
	require.Zero(t, f.slots.held.Load())
}

func TestGatewayResponses_NonGeminiFallbackUsesNativeGemini(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	fallback := *f.group
	fallback.ID++
	f.groups.groups[fallback.ID] = &fallback
	f.group.Platform, f.group.ClaudeCodeOnly, f.group.FallbackGroupID = service.PlatformAnthropic, true, &fallback.ID
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":"hello"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Gemini answer")
	require.Zero(t, f.cache.gets)
	require.Equal(t, 1, f.cache.sets)
	require.Len(t, f.upstream.urls, 1)
	require.Contains(t, f.upstream.urls[0], "generativelanguage.googleapis.com/v1beta/models/")
	require.Zero(t, f.slots.held.Load())
	require.Zero(t, f.slots.accountHeld.Load())
}

func TestGatewayResponses_GeminiNoPreviousAntigravityKeepsOriginalIngress(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	account := f.scheduler.accounts[0]
	account.Platform, account.Type = service.PlatformAntigravity, service.AccountTypeOAuth
	account.Extra = map[string]any{"mixed_scheduling": true}
	account.Credentials["model_mapping"] = map[string]any{"gemini-2.5-flash": "gemini-2.5-flash"}
	// Invalid for Gemini's new normalizer, but the existing AG branch must be
	// selected without invoking it. The absent AG service gives a known old error.
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":123,"messages":[]}`)
	require.Equal(t, http.StatusBadGateway, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "Antigravity compatibility service is not configured")
	require.Zero(t, f.cache.gets)
	require.Zero(t, f.cache.sets)
	require.Empty(t, f.upstream.urls)
	require.Zero(t, f.slots.held.Load())
	require.Zero(t, f.slots.accountHeld.Load())
}

func TestGatewayResponses_GeminiPreparationErrorAfterAccountWait(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	f.slots.waitAccountOnce = true
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":123,"stream":true}`)
	require.Equal(t, http.StatusOK, rec.Code, "account wait has committed a heartbeat")
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"), rec.Body.String())
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"))
	require.NotContains(t, rec.Body.String(), "event: response.completed")
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		require.False(t, strings.HasPrefix(line, "{"))
	}
	require.Empty(t, f.upstream.urls)
	require.Zero(t, f.cache.gets)
	require.Zero(t, f.slots.held.Load())
	require.Zero(t, f.slots.accountHeld.Load())
}

func TestGatewayResponses_AntigravityCompleteInputDoesNotReadGeminiHistory(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	account := f.scheduler.accounts[0]
	account.Platform, account.Type = service.PlatformAntigravity, service.AccountTypeOAuth
	account.Extra = map[string]any{"mixed_scheduling": true}
	account.Credentials = map[string]any{
		"model_mapping": map[string]any{"gemini-2.5-flash": "gemini-2.5-flash"},
		"access_token":  "synthetic-token", "project_id": "synthetic-project",
		"expires_at": time.Now().Add(time.Hour).Format(time.RFC3339),
	}
	settings := service.NewSettingService(&contentModerationHandlerSettingRepo{}, f.h.cfg)
	f.h.antigravityGatewayService = service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, f.upstream, settings, nil)
	f.cache.read = func(context.Context) error {
		t.Error("Antigravity must not read Gemini history")
		return errors.New("synthetic unavailable")
	}
	f.upstream.respond = func(_ int, _ *http.Request) *http.Response {
		payload := `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"AG answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":12,"candidatesTokenCount":3}}}` + "\n\n"
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(payload))}
	}
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"gemini-2.5-flash","input":"complete user context","previous_response_id":"unrelated"}`)
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "AG answer")
	require.Zero(t, f.cache.gets)
	require.Zero(t, f.cache.sets)
	require.Len(t, f.upstream.urls, 1)
	require.Zero(t, f.slots.held.Load())
	require.Zero(t, f.slots.accountHeld.Load())
}

func TestGatewayResponses_AntigravityRetryToGeminiReservesFullHistory(t *testing.T) {
	// Built-in Gemini pricing keeps the short/full reservation comparison offline.
	for _, insufficient := range []bool{false, true} {
		name := "allowed"
		if insufficient {
			name = "insufficient"
		}
		t.Run(name, func(t *testing.T) {
			f := newBatch3ResponsesFixture(t)
			firstBody, _ := json.Marshal(map[string]any{"model": "gemini-4-carbon", "input": strings.Repeat("long history ", 2000)})
			first := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(firstBody))
			require.Equal(t, 200, first.Code, first.Body.String())
			id := gjson.Get(first.Body.String(), "id").String()
			require.NotEmpty(t, id)
			fallback := *f.group
			fallback.ID++
			f.groups.groups[fallback.ID] = &fallback
			f.group.Platform, f.group.ClaudeCodeOnly, f.group.FallbackGroupID = service.PlatformAnthropic, true, &fallback.ID
			native := f.scheduler.accounts[0]
			native.Priority = 10
			ag := *native
			ag.ID, ag.Priority, ag.Platform, ag.Type = 9399, 0, service.PlatformAntigravity, service.AccountTypeOAuth
			ag.Extra = map[string]any{"mixed_scheduling": true}
			// Missing access token makes the first AG attempt fail before response bytes.
			ag.Credentials = map[string]any{"model_mapping": map[string]any{"gemini-4-carbon": "gemini-4-carbon"}}
			f.scheduler.accounts = []*service.Account{&ag, native}
			f.h.antigravityGatewayService = service.NewAntigravityGatewayService(nil, nil, nil, service.NewAntigravityTokenProvider(nil, nil, nil), nil, f.upstream, nil, nil)
			f.h.cfg.RunMode = "standard"
			f.h.cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60, MaxInputTokens: 100000}
			reservation := &batch3ReservationCache{handlerInflightCache: newHandlerInflightCache(100)}
			billing := service.NewBillingCacheService(reservation, nil, nil, nil, nil, nil, f.h.cfg, nil)
			t.Cleanup(billing.Stop)
			f.h.billingCacheService = billing
			body, _ := json.Marshal(map[string]any{"model": "gemini-4-carbon", "previous_response_id": id, "input": "next", "store": false})
			key := &service.APIKey{ID: 9383, UserID: 9382, GroupID: &f.group.ID, Group: f.group, User: &service.User{ID: 9382, Balance: 100}}
			shortAmount, priced := f.h.gatewayService.EstimateInflightReservation(context.Background(), key, tokenInflightEstimate("gemini-4-carbon", body))
			require.True(t, priced)
			var state struct {
				Items []json.RawMessage `json:"items"`
			}
			for _, payload := range f.cache.entries {
				require.NoError(t, json.Unmarshal(payload, &state))
			}
			current, err := json.Marshal(map[string]any{"type": "message", "role": "user", "content": "next"})
			require.NoError(t, err)
			combined, err := json.Marshal(append(state.Items, json.RawMessage(current)))
			require.NoError(t, err)
			fullBody, err := sjson.SetRawBytes(body, "input", combined)
			require.NoError(t, err)
			fullBody, err = sjson.DeleteBytes(fullBody, "previous_response_id")
			require.NoError(t, err)
			fullAmount, fullPriced := f.h.gatewayService.EstimateInflightReservation(context.Background(), key, tokenInflightEstimate("gemini-4-carbon", fullBody))
			require.True(t, fullPriced)
			require.Greater(t, fullAmount, shortAmount)
			if insufficient {
				reservation.res["other-request"] = shortAmount / 2
				reservation.balance = (shortAmount+fullAmount)/2 + shortAmount/2
			}
			f.slots.onUserRelease = func() {
				remaining := 0
				if insufficient {
					remaining = 1
				}
				require.Equal(t, remaining, reservation.count(), "return the attempt hold before making the user slot available")
			}
			rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, string(body))
			require.Len(t, reservation.amounts, 2, "each actual attempt must reserve for its own body")
			require.Greater(t, reservation.amounts[1], reservation.amounts[0], "Gemini history must be included after the AG attempt")
			require.Equal(t, 1, f.cache.gets)
			if insufficient {
				require.NotEqual(t, 200, rec.Code, rec.Body.String())
				require.Len(t, f.upstream.urls, 1, "only the initial history-producing request reached upstream")
				require.Equal(t, 1, reservation.count(), "only the other request retains a reservation")
			} else {
				require.Equal(t, 200, rec.Code, rec.Body.String())
				require.Len(t, f.upstream.urls, 2)
				require.Contains(t, string(f.upstream.bodies[1]), "long history")
			}
			require.Zero(t, f.slots.held.Load())
			require.Zero(t, f.slots.accountHeld.Load())
		})
	}
}

func TestGatewayResponses_NonGeminiFallbackReservationFailureAfterHeartbeat(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	f.group.Platform = service.PlatformAnthropic
	fallback := *f.group
	fallback.ID++
	f.groups.groups[fallback.ID] = &fallback
	f.group.ClaudeCodeOnly, f.group.FallbackGroupID = true, &fallback.ID
	f.scheduler.accounts[0].Platform = service.PlatformAnthropic
	f.slots.waitAccountOnce = true
	f.h.cfg.RunMode = "standard"
	f.h.cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60, FailClosedOnUnpriced: true}
	cache := newHandlerInflightCache(0.000000001)
	cache.res["other-request"] = 0.000000001
	billing := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, f.h.cfg, nil)
	t.Cleanup(billing.Stop)
	f.h.billingCacheService = billing
	rec := f.request(t, context.Background(), 9382, 9383, f.group.ID, `{"model":"unpriced-fixture-model","input":"hello","stream":true}`)
	require.Equal(t, 200, rec.Code, "the account-wait heartbeat committed HTTP 200")
	require.True(t, strings.HasPrefix(rec.Body.String(), ":\n\n"), rec.Body.String())
	require.Equal(t, 1, strings.Count(rec.Body.String(), "event: response.failed"), rec.Body.String())
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		require.False(t, strings.HasPrefix(line, "{"), "no bare JSON after heartbeat")
	}
	require.Empty(t, f.upstream.urls)
	require.Zero(t, f.slots.held.Load())
	require.Zero(t, f.slots.accountHeld.Load())
}
