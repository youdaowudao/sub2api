//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type grokMediaSlotsCache struct {
	testutil.StubConcurrencyCache
	mu                                             sync.Mutex
	accounts                                       map[string]int64
	users                                          map[string]int64
	acquired, released, userAcquired, userReleased int
	waiting, denied                                int
	full                                           bool
	queueFull                                      bool
	onWait                                         func()
	duplicateRelease                               bool
	peak                                           int
}

func (s *grokMediaSlotsCache) AcquireAccountSlot(_ context.Context, id int64, _ int, request string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.full || s.denied > 0 {
		if s.denied > 0 {
			s.denied--
		}
		return false, nil
	}
	s.accounts[request] = id
	s.acquired++
	if len(s.accounts) > s.peak {
		s.peak = len(s.accounts)
	}
	return true, nil
}

func (s *grokMediaSlotsCache) ReleaseAccountSlot(_ context.Context, _ int64, request string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[request]; !ok {
		s.duplicateRelease = true
	}
	delete(s.accounts, request)
	s.released++
	return nil
}

func (s *grokMediaSlotsCache) AcquireUserSlot(_ context.Context, id int64, _ int, request string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[request] = id
	s.userAcquired++
	return true, nil
}

func (s *grokMediaSlotsCache) ReleaseUserSlot(_ context.Context, _ int64, request string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.users[request]; !ok {
		s.duplicateRelease = true
	}
	delete(s.users, request)
	s.userReleased++
	return nil
}

func (s *grokMediaSlotsCache) IncrementAccountWaitCount(context.Context, int64, int) (bool, error) {
	s.mu.Lock()
	if s.queueFull {
		s.mu.Unlock()
		return false, nil
	}
	s.waiting++
	onWait := s.onWait
	s.mu.Unlock()
	if onWait != nil {
		onWait()
	}
	return true, nil
}

func (s *grokMediaSlotsCache) DecrementAccountWaitCount(context.Context, int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting--
	return nil
}

func (s *grokMediaSlotsCache) assertReleased(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	require.Empty(t, s.accounts)
	require.Empty(t, s.users)
	require.Equal(t, s.acquired, s.released)
	require.Equal(t, s.userAcquired, s.userReleased)
	require.False(t, s.duplicateRelease)
	require.Zero(t, s.waiting)
}

type grokMediaSlotBindings struct {
	testutil.StubGatewayCache
	owner        int64
	writes       int
	key          string
	billed       map[string]bool
	pending      map[string][]byte
	pendingReads int
}

func (s *grokMediaSlotBindings) SetGrokVideoPendingBilling(_ context.Context, key string, body []byte, _ time.Duration) error {
	if s.pending == nil {
		s.pending = make(map[string][]byte)
	}
	s.pending[key] = append([]byte(nil), body...)
	return nil
}
func (s *grokMediaSlotBindings) GetGrokVideoPendingBilling(_ context.Context, key string) ([]byte, error) {
	s.pendingReads++
	return s.pending[key], nil
}

func (s *grokMediaSlotBindings) GetSessionAccountID(_ context.Context, groupID int64, key string) (int64, error) {
	if groupID != 24 || key != s.key {
		return 0, service.ErrStickySessionNotFound
	}
	return s.owner, nil
}
func (s *grokMediaSlotBindings) SetSessionAccountID(_ context.Context, _ int64, key string, owner int64, _ time.Duration) error {
	s.key, s.owner = key, owner
	s.writes++
	return nil
}
func (s *grokMediaSlotBindings) RefreshSessionTTL(context.Context, int64, string, time.Duration) error {
	s.writes++
	return nil
}
func (s *grokMediaSlotBindings) DeleteSessionAccountID(context.Context, int64, string) error {
	s.writes++
	return nil
}

func (s *grokMediaSlotBindings) ClaimGrokVideoBilled(_ context.Context, key string, _ time.Duration) (bool, error) {
	if s.billed == nil {
		s.billed = make(map[string]bool)
	}
	if s.billed[key] {
		return false, nil
	}
	s.billed[key] = true
	return true, nil
}

type grokMediaSlotRepo struct {
	openAIImagesFailoverAccountRepo
	mismatch bool
}

func (r grokMediaSlotRepo) GetByID(ctx context.Context, id int64) (*service.Account, error) {
	if r.mismatch {
		return r.openAIImagesFailoverAccountRepo.GetByID(ctx, 2)
	}
	return r.openAIImagesFailoverAccountRepo.GetByID(ctx, id)
}

type grokMediaSlotUpstream struct {
	service.HTTPUpstream
	call  func(*http.Request, int64) (*http.Response, error)
	calls int
}

func (u *grokMediaSlotUpstream) Do(req *http.Request, _ string, id int64, _ int) (*http.Response, error) {
	u.calls++
	return u.call(req, id)
}

type grokMediaSlotProber func(context.Context, int64) (bool, string, error)

func (p grokMediaSlotProber) ProbeMediaEligibility(ctx context.Context, id int64) (bool, string, error) {
	return p(ctx, id)
}

func newGrokMediaSlotHandler(t *testing.T, oauth, mismatch bool, platforms ...string) (*OpenAIGatewayHandler, *grokMediaSlotsCache, *grokMediaSlotBindings, *grokMediaSlotUpstream) {
	t.Helper()
	return newGrokMediaSlotHandlerWithBilling(t, oauth, mismatch, &config.Config{RunMode: config.RunModeSimple}, nil, platforms...)
}

func newGrokMediaSlotHandlerWithBilling(t *testing.T, oauth, mismatch bool, cfg *config.Config, cache service.BillingCache, platforms ...string) (*OpenAIGatewayHandler, *grokMediaSlotsCache, *grokMediaSlotBindings, *grokMediaSlotUpstream) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	accounts := make([]service.Account, 3)
	for i := range accounts {
		accounts[i] = service.Account{ID: int64(i + 1), Platform: service.PlatformGrok, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Concurrency: 50, Priority: i,
			GroupIDs: []int64{24}, Credentials: map[string]any{"api_key": "test-key", "access_token": "test-token"}}
		if len(platforms) > 0 {
			accounts[i].Platform = platforms[0]
			accounts[i].Credentials["base_url"] = "https://ark.cn-beijing.volces.com/api/v3"
			accounts[i].Credentials["openai_capabilities"] = []string{"seedance"}
		}
		if oauth {
			accounts[i].Type = service.AccountTypeOAuth
			accounts[i].Credentials["refresh_token"] = "test-refresh"
			accounts[i].Credentials["expires_at"] = time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
		}
	}
	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(slots)
	bindings := &grokMediaSlotBindings{owner: 1}
	upstream := &grokMediaSlotUpstream{call: func(*http.Request, int64) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"request_id":"task","status":"pending"}`))}, nil
	}}
	cfg.Gateway.Scheduling.StickySessionWaitTimeout = 20 * time.Millisecond
	cfg.Gateway.Scheduling.StickySessionMaxWaiting = 3
	cfg.Gateway.OpenAIScheduler.StickyEscapeEnabled = true
	repo := grokMediaSlotRepo{openAIImagesFailoverAccountRepo: openAIImagesFailoverAccountRepo{accounts: accounts}, mismatch: mismatch}
	provider := service.NewGrokTokenProvider(repo, nil)
	if oauth {
		_, err := provider.GetAccessToken(context.Background(), &accounts[1])
		require.NoError(t, err)
	}
	var pricing *service.BillingService
	var resolver *service.ModelPricingResolver
	if cache != nil {
		pricing = service.NewBillingService(cfg, nil)
		resolver = service.NewModelPricingResolver(nil, pricing)
	}
	gateway := service.NewOpenAIGatewayService(repo, nil, nil, nil, nil, nil, bindings, cfg, nil, concurrency, pricing, nil, nil, upstream, nil, nil, provider, resolver, nil, nil, nil, nil)
	groupID := int64(24)
	require.NoError(t, gateway.BindGrokMediaVideoRequestAccount(context.Background(), &groupID, "task", 10, 20, 1))
	bindings.writes = 0
	billing := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	handler := NewOpenAIGatewayHandler(gateway, concurrency, billing, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	return handler, slots, bindings, upstream
}

func grokMediaSlotContext(ctx context.Context, generation bool) (*gin.Context, *httptest.ResponseRecorder) {
	groupID := int64(24)
	method, path, body := http.MethodGet, "/v1/videos/task", ""
	if generation {
		method, path, body = http.MethodPost, "/v1/videos/generations", `{"model":"grok-imagine-video","prompt":"test","duration":6}`
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	if !generation {
		req.Header.Set("session-id", "unrelated-client-session")
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	c.Params = gin.Params{{Key: "request_id", Value: "task"}}
	c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{ID: 20, UserID: 10, GroupID: &groupID,
		Group: &service.Group{ID: groupID, Platform: service.PlatformGrok, AllowImageGeneration: true}, User: &service.User{ID: 10}})
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 10, Concurrency: 5})
	return c, w
}

func TestGrokMediaLookupSlotLifecycle(t *testing.T) {
	for _, scenario := range []string{"normal", "mismatch acquired", "mismatch wait", "full", "queue full", "cancel while waiting", "wait then acquired", "upstream error", "cancel", "panic"} {
		t.Run(scenario, func(t *testing.T) {
			h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, strings.HasPrefix(scenario, "mismatch"))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if scenario == "full" || scenario == "mismatch wait" || scenario == "queue full" || scenario == "cancel while waiting" {
				slots.full = true
			}
			if scenario == "queue full" {
				slots.queueFull = true
			}
			if scenario == "cancel while waiting" {
				slots.onWait = cancel
			}
			if scenario == "wait then acquired" {
				slots.denied = 1
			}
			original := upstream.call
			upstream.call = func(req *http.Request, id int64) (*http.Response, error) {
				require.Equal(t, int64(1), id)
				switch scenario {
				case "upstream error":
					return nil, errors.New("upstream unavailable")
				case "cancel":
					cancel()
					return nil, context.Canceled
				case "panic":
					panic("test upstream panic")
				}
				return original(req, id)
			}
			for range 20 {
				c, w := grokMediaSlotContext(ctx, false)
				h.GrokVideoStatus(c)
				slots.assertReleased(t)
				if strings.HasPrefix(scenario, "mismatch") {
					require.Equal(t, 404, w.Code)
				}
				if scenario == "normal" || scenario == "wait then acquired" {
					require.Equal(t, 200, w.Code)
				}
				if scenario == "full" || scenario == "queue full" {
					require.Equal(t, http.StatusTooManyRequests, w.Code)
				}
			}
			require.Zero(t, bindings.writes, "lookups must preserve owner and TTL")
			if scenario == "mismatch acquired" {
				require.Equal(t, 20, slots.released)
			}
			if slots.full {
				require.Zero(t, slots.released)
				require.Zero(t, upstream.calls)
			}
			if scenario == "full" || strings.HasPrefix(scenario, "mismatch") {
				require.Zero(t, upstream.calls)
			}
			switch scenario {
			case "normal", "wait then acquired", "upstream error", "panic":
				require.Equal(t, 20, upstream.calls)
				require.Equal(t, 20, slots.released)
			case "cancel":
				require.Equal(t, 1, upstream.calls)
				require.Equal(t, 1, slots.released)
			}
		})
	}
}

func TestGrokMediaEligibilityReleasesBeforeSwitch(t *testing.T) {
	for _, scenario := range []string{"switch", "exhausted", "cancel during probe"} {
		t.Run(scenario, func(t *testing.T) {
			h, slots, _, upstream := newGrokMediaSlotHandler(t, true, false)
			h.maxAccountSwitches = 1
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probes := 0
			h.grokMediaEligibilityProber = grokMediaSlotProber(func(context.Context, int64) (bool, string, error) {
				probes++
				if scenario == "cancel during probe" {
					cancel()
					require.Eventually(t, func() bool { slots.mu.Lock(); defer slots.mu.Unlock(); return len(slots.accounts) == 0 }, time.Second, time.Millisecond)
				}
				if scenario == "switch" && probes == 2 {
					return true, "eligible", nil
				}
				return false, "billing_unobserved", errors.New("probe failed")
			})
			c, w := grokMediaSlotContext(ctx, true)
			h.GrokVideoGeneration(c)
			slots.assertReleased(t)
			require.Equal(t, 1, slots.peak, "rejected attempts must release before the next selection")
			if scenario == "switch" {
				events, _ := c.Get(service.OpsUpstreamErrorsKey)
				detail, err := json.Marshal(events)
				require.NoError(t, err)
				require.Equal(t, 200, w.Code, "body=%s probes=%d upstream=%d events=%s", w.Body.String(), probes, upstream.calls, detail)
				require.Equal(t, 1, upstream.calls)
			}
			if scenario == "exhausted" {
				require.Equal(t, 503, w.Code)
				require.Equal(t, 2, slots.released)
				require.Zero(t, upstream.calls)
			}
		})
	}
}

func TestGrokMediaVideoLookupOwnerIsolation(t *testing.T) {
	for _, other := range []string{"user", "api key", "group", "task"} {
		t.Run(other, func(t *testing.T) {
			h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false)
			c, w := grokMediaSlotContext(context.Background(), false)
			key, ok := middleware2.GetAPIKeyFromContext(c)
			require.True(t, ok)
			switch other {
			case "user":
				c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 11, Concurrency: 5})
			case "api key":
				key.ID = 21
			case "group":
				groupID := int64(25)
				key.GroupID = &groupID
			case "task":
				c.Params = gin.Params{{Key: "request_id", Value: "other-task"}}
			}
			h.GrokVideoStatus(c)
			require.Equal(t, http.StatusNotFound, w.Code)
			slots.assertReleased(t)
			require.Zero(t, slots.acquired)
			require.Zero(t, upstream.calls)
			require.Zero(t, bindings.writes)
		})
	}
}

func TestGrokMediaVideoCompletionStillClaimsBillingOnce(t *testing.T) {
	h, _, bindings, _ := newGrokMediaSlotHandler(t, false, false)
	c, _ := grokMediaSlotContext(context.Background(), false)
	key, ok := middleware2.GetAPIKeyFromContext(c)
	require.True(t, ok)
	subject := middleware2.AuthSubject{UserID: 10, Concurrency: 5}
	result := &service.OpenAIForwardResult{ResponseID: "task", Model: "grok-imagine-video",
		VideoCount: 1, VideoDurationSeconds: 6}
	for i := range 20 {
		bill := prepareGrokVideoCompletionBilling(c.Request.Context(), h, zap.NewNop(), key, subject, "task", result)
		if i == 0 {
			require.NotNil(t, bill)
			require.Equal(t, service.StableGrokVideoBillingRequestID("task"), bill.RequestID)
		} else {
			require.Nil(t, bill)
		}
	}
	require.Len(t, bindings.billed, 1)
}

type grokVideoReservationCache struct {
	*handlerInflightCache
	attempts int
}

func (m *grokVideoReservationCache) ReserveInflightBalance(ctx context.Context, userID int64, id string, amount, balance float64, ttl time.Duration) (bool, float64, error) {
	m.attempts++
	return m.handlerInflightCache.ReserveInflightBalance(ctx, userID, id, amount, balance, ttl)
}

func TestGrokVideoSubmitRejectsUnpricedGroupTier(t *testing.T) {
	const missing = "This model has no video price for the requested resolution. 这个模型还没有配置该分辨率的视频价格，本次未扣费。"
	for _, endpoint := range []struct {
		path string
		call func(*OpenAIGatewayHandler, *gin.Context)
	}{
		{"/v1/videos/generations", (*OpenAIGatewayHandler).GrokVideoGeneration},
		{"/v1/videos/edits", (*OpenAIGatewayHandler).GrokVideoEdit},
		{"/v1/videos/extensions", (*OpenAIGatewayHandler).GrokVideoExtension},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			price, zero, negative := 0.1, 0.0, -0.1
			infinite, nan := math.Inf(1), math.NaN()
			for _, tc := range []struct {
				name, resolution             string
				balance, rate                float64
				defaultPrice                 *float64
				legacy, nonVideo             bool
				wantStatus, wantReservations int
				wantMessage                  string
			}{
				{name: "priced tier", resolution: "720p", balance: 10, rate: 1, wantStatus: 200, wantReservations: 1},
				{name: "missing tier", resolution: "480p", balance: 10, rate: 1, wantStatus: 400, wantMessage: missing},
				{name: "omitted resolution", balance: 10, rate: 1, wantStatus: 400, wantMessage: missing},
				{name: "zero default", resolution: "480p", balance: 10, rate: 1, defaultPrice: &zero, wantStatus: 400, wantMessage: missing},
				{name: "negative default", resolution: "480p", balance: 10, rate: 1, defaultPrice: &negative, wantStatus: 400, wantMessage: missing},
				{name: "infinite default", resolution: "480p", balance: 10, rate: 1, defaultPrice: &infinite, wantStatus: 400, wantMessage: missing},
				{name: "NaN default", resolution: "480p", balance: 10, rate: 1, defaultPrice: &nan, wantStatus: 400, wantMessage: missing},
				{name: "balance first", resolution: "480p", balance: 0, rate: 1, wantStatus: 403, wantMessage: "账户余额不足"},
				{name: "default price", resolution: "480p", balance: 10, rate: 1, defaultPrice: &price, wantStatus: 200, wantReservations: 1},
				{name: "zero rate priced", resolution: "720p", balance: 10, rate: 0, wantStatus: 200},
				{name: "legacy price", resolution: "480p", balance: 10, rate: 1, legacy: true, wantStatus: 200, wantReservations: 1},
				{name: "non video card", resolution: "480p", balance: 10, rate: 1, nonVideo: true, wantStatus: 200, wantReservations: 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					cache := &grokVideoReservationCache{handlerInflightCache: newHandlerInflightCache(tc.balance)}
					cfg := &config.Config{RunMode: config.RunModeStandard}
					cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
					h, slots, bindings, upstream := newGrokMediaSlotHandlerWithBilling(t, false, false, cfg, cache)
					c, w := grokMediaSlotContext(context.Background(), true)
					key, ok := middleware2.GetAPIKeyFromContext(c)
					require.True(t, ok)
					key.User.Balance = 10 // balance eligibility must use the configured cache, not this snapshot.
					key.Group.RateMultiplier = tc.rate
					card := service.ChannelModelPricing{
						Models: []string{"grok-imagine-video"}, BillingMode: service.BillingModeVideo,
						Intervals:       []service.PricingInterval{{TierLabel: "720p", PerRequestPrice: &price}},
						PerRequestPrice: tc.defaultPrice,
					}
					if tc.name == "default price" {
						card.Intervals = nil
					}
					if tc.legacy || tc.nonVideo {
						key.Group.VideoPrice480P = &price
					}
					if !tc.legacy {
						if tc.nonVideo {
							card.BillingMode = service.BillingModePerRequest
						}
						key.Group.ModelPricing = []service.ChannelModelPricing{card}
					}
					payload := map[string]any{"model": "grok-imagine-video", "prompt": "test", "duration": 6}
					if endpoint.path != "/v1/videos/generations" {
						payload["video"] = map[string]string{"url": "https://example.com/in.mp4"}
					}
					if tc.resolution != "" {
						payload["resolution"] = tc.resolution
					}
					body, err := json.Marshal(payload)
					require.NoError(t, err)
					c.Request = httptest.NewRequest(http.MethodPost, endpoint.path, strings.NewReader(string(body)))
					c.Request.Header.Set("Content-Type", "application/json")
					endpoint.call(h, c)
					require.Equal(t, tc.wantStatus, w.Code, w.Body.String())
					require.Equal(t, tc.wantReservations, cache.attempts, "actual reservation attempts, not just remaining reservations")
					slots.assertReleased(t)
					require.Zero(t, cache.count())
					if tc.wantStatus == http.StatusOK {
						require.Equal(t, 1, upstream.calls)
						require.Positive(t, bindings.writes)
						require.Len(t, bindings.pending, 1)
					} else {
						require.Contains(t, w.Body.String(), tc.wantMessage)
						if tc.wantStatus == http.StatusBadRequest {
							require.JSONEq(t, `{"error":{"type":"invalid_request_error","message":"`+missing+`"}}`, w.Body.String())
						}
						require.Zero(t, slots.acquired)
						require.Zero(t, upstream.calls)
						require.Zero(t, bindings.writes)
						require.Empty(t, bindings.pending)
					}
					require.Empty(t, bindings.billed, "submission must not claim deferred settlement")
				})
			}
		})
	}
}

func TestGrokSubmitPriceOnlyAppliesToVideoPosts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		call    func(*OpenAIGatewayHandler, *gin.Context)
		isImage bool
	}{
		{"image", (*OpenAIGatewayHandler).GrokImages, true},
		{"status", (*OpenAIGatewayHandler).GrokVideoStatus, false},
		{"content", (*OpenAIGatewayHandler).GrokVideoContent, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, slots, _, upstream := newGrokMediaSlotHandler(t, false, false)
			c, w := grokMediaSlotContext(context.Background(), tc.isImage)
			key, ok := middleware2.GetAPIKeyFromContext(c)
			require.True(t, ok)
			key.Group.ModelPricing = []service.ChannelModelPricing{{Models: []string{"*"}, BillingMode: service.BillingModeVideo}}
			if tc.isImage {
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"grok-imagine-image","prompt":"test"}`))
				c.Request.Header.Set("Content-Type", "application/json")
			}
			// An upstream result proves these routes were not stopped by the new
			// submit check. Use a deterministic upstream error to avoid billing.
			upstream.call = func(*http.Request, int64) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":"invalid_request","error":"fixture upstream rejection"}`))}, nil
			}
			tc.call(h, c)
			require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), "fixture upstream rejection")
			require.Equal(t, 1, upstream.calls)
			slots.assertReleased(t)
		})
	}
}

func TestGrokVideoSubmitMissingBillingDependencies(t *testing.T) {
	h, slots, bindings, upstream := newGrokMediaSlotHandler(t, false, false)
	c, w := grokMediaSlotContext(context.Background(), true)
	key, ok := middleware2.GetAPIKeyFromContext(c)
	require.True(t, ok)
	price := 0.1
	key.Group.ModelPricing = []service.ChannelModelPricing{{
		Models: []string{"grok-imagine-video"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price,
	}}
	h.GrokVideoGeneration(c)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "billing_service_error")
	require.Zero(t, upstream.calls)
	require.Zero(t, slots.acquired)
	require.Zero(t, bindings.writes)
	require.Empty(t, bindings.pending)
	slots.assertReleased(t)
}
