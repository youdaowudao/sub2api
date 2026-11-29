//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const (
	grokChargeCustomer = "grok-imagine-video-customer"
	grokChargeUpstream = "grok-imagine-video-provider"
	grokChargeTask     = "fixture-video-task"
)

// These stubs implement the existing production interfaces on both sides of RED.
// No network, real credentials or persistent storage are involved.
type grokChargeCache struct {
	testutil.StubGatewayCache
	mu                                     sync.Mutex
	bindings                               map[string]int64
	pending                                map[string][]byte
	claims                                 map[string]bool
	loadErr                                error
	writes, reads, claimAttempts, releases int
}

func (s *grokChargeCache) GetSessionAccountID(_ context.Context, group int64, key string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bindings[fmt.Sprintf("%d:%s", group, key)], nil
}
func (s *grokChargeCache) SetSessionAccountID(_ context.Context, group int64, key string, owner int64, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bindings[fmt.Sprintf("%d:%s", group, key)] = owner
	return nil
}
func (s *grokChargeCache) SetGrokVideoPendingBilling(_ context.Context, key string, payload []byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	s.pending[key] = append([]byte(nil), payload...)
	return nil
}
func (s *grokChargeCache) GetGrokVideoPendingBilling(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	return s.pending[key], nil
}
func (s *grokChargeCache) ClaimGrokVideoBilled(_ context.Context, key string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimAttempts++
	if s.claims[key] {
		return false, nil
	}
	s.claims[key] = true
	return true, nil
}
func (s *grokChargeCache) ReleaseGrokVideoBilled(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releases++
	delete(s.claims, key)
	return nil
}

type grokChargeBalanceCache struct{ service.BillingCache }

func (grokChargeBalanceCache) GetUserBalance(context.Context, int64) (float64, error) {
	return 100, nil
}
func (grokChargeBalanceCache) DeductUserBalance(context.Context, int64, float64) error { return nil }

type grokChargeBilling struct {
	service.UsageBillingRepository
	mu       sync.Mutex
	commands []service.UsageBillingCommand
	failNext bool
}

func (s *grokChargeBilling) Apply(_ context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failNext {
		s.failNext = false
		return nil, errors.New("fixture billing failure")
	}
	s.commands = append(s.commands, *cmd)
	return &service.UsageBillingApplyResult{Applied: true}, nil
}

type grokChargeUsage struct {
	mu sync.Mutex
	compatibleImagesUsage
}

func (s *grokChargeUsage) Create(ctx context.Context, log *service.UsageLog) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compatibleImagesUsage.Create(ctx, log)
}

type grokChargeUpstreamStub struct {
	service.HTTPUpstream
	mu           sync.Mutex
	model        string
	omitDuration bool
	seedance     bool
	submissions  []string
}

func (s *grokChargeUpstreamStub) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, contentType := "", "application/json"
	switch {
	case req.Method == http.MethodPost:
		var payload struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
			return nil, err
		}
		s.submissions = append(s.submissions, payload.Model)
		body = `{"request_id":"` + grokChargeTask + `","status":"pending"}`
		if s.seedance {
			body = `{"id":"` + grokChargeTask + `","status":"queued"}`
		}
	case s.seedance:
		body = `{"id":"` + grokChargeTask + `","status":"succeeded","model":"doubao-seedance","usage":{"completion_tokens":1000}}`
	case strings.HasSuffix(req.URL.Path, "/content") || req.URL.Hostname() == "vidgen.x.ai":
		body, contentType = "fixture-video-content", "video/mp4"
	default:
		model, duration := "", ""
		if s.model != "" {
			model = fmt.Sprintf(`,"model":%q`, s.model)
		}
		if !s.omitDuration {
			duration = `,"duration":6`
		}
		body = `{"request_id":"` + grokChargeTask + `","status":"done"` + model + `,"video":{"url":"https://vidgen.x.ai/fixture.mp4"` + duration + `}}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}, "X-Request-Id": {"fixture-upstream-request"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type grokChargeFixture struct {
	group    *service.Group
	router   *gin.Engine
	cache    *grokChargeCache
	billing  *grokChargeBilling
	usage    *grokChargeUsage
	upstream *grokChargeUpstreamStub
}

func newGrokChargeFixture(t *testing.T, seedance bool) *grokChargeFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	const groupID int64 = 24
	platform, customer, provider := service.PlatformGrok, grokChargeCustomer, grokChargeUpstream
	if seedance {
		platform, customer, provider = service.PlatformOpenAI, "doubao-seedance", "doubao-seedance"
	}
	group := &service.Group{ID: groupID, Platform: platform, AllowImageGeneration: true, RateMultiplier: 1.5}
	account := service.Account{ID: 1, Platform: platform, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 10,
		GroupIDs: []int64{groupID}, Credentials: map[string]any{"api_key": "fixture-key", "model_mapping": map[string]any{customer: provider}}}
	if seedance {
		account.Credentials["base_url"] = "https://ark.example/v3"
		account.Credentials["openai_capabilities"] = []string{"seedance"}
	}
	cache := &grokChargeCache{bindings: map[string]int64{}, pending: map[string][]byte{}, claims: map[string]bool{}}
	bills, usage := &grokChargeBilling{}, &grokChargeUsage{}
	upstream := &grokChargeUpstreamStub{model: provider, seedance: seedance}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	billingCache := service.NewBillingCacheService(grokChargeBalanceCache{}, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	pricing := service.NewBillingService(cfg, nil)
	concurrency := service.NewConcurrencyService(testutil.StubConcurrencyCache{})
	repo := compatibleImagesAccounts{accounts: []service.Account{account}}
	gateway := service.NewOpenAIGatewayService(repo, usage, bills, nil, nil, nil, cache, cfg, nil, concurrency, pricing, nil, billingCache, upstream, &service.DeferredService{}, nil, nil, service.NewModelPricingResolver(nil, pricing), nil, nil, nil, nil)
	h := handler.NewOpenAIGatewayHandler(gateway, concurrency, billingCache, service.NewAPIKeyService(nil, nil, nil, nil, nil, nil, cfg), nil, nil, nil, nil, cfg)
	f := &grokChargeFixture{group: group, router: gin.New(), cache: cache, billing: bills, usage: usage, upstream: upstream}
	f.router.Use(func(c *gin.Context) {
		c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{ID: 20, UserID: 10, GroupID: &f.group.ID, Group: f.group, User: &service.User{ID: 10, Balance: 100}})
		c.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: 10, Concurrency: 5})
		c.Next()
	})
	f.router.POST("/v1/videos/generations", h.GrokVideoGeneration)
	f.router.POST("/v1/videos/edits", h.GrokVideoEdit)
	f.router.POST("/v1/videos/extensions", h.GrokVideoExtension)
	f.router.GET("/v1/videos/:request_id", h.GrokVideoStatus)
	f.router.GET("/v1/videos/:request_id/content", h.GrokVideoContent)
	f.router.POST("/api/v3/contents/generations/tasks", h.SeedanceTasks)
	f.router.GET("/api/v3/contents/generations/tasks/:task_id", h.SeedanceTasks)
	return f
}

func grokChargeCard(model, tier string, price float64) service.ChannelModelPricing {
	return service.ChannelModelPricing{Models: []string{model}, BillingMode: service.BillingModeVideo, Intervals: []service.PricingInterval{{TierLabel: tier, PerRequestPrice: &price}}}
}

func (f *grokChargeFixture) request(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *grokChargeFixture) submit(t *testing.T, endpoint string) {
	t.Helper()
	path := "/v1/videos/" + endpoint
	body := fmt.Sprintf(`{"model":%q,"prompt":"fixture","duration":6,"resolution":"720p"}`, grokChargeCustomer)
	if endpoint != "generations" {
		body = strings.TrimSuffix(body, "}") + `,"video":{"url":"https://example.com/fixture.mp4"}}`
	}
	w := f.request(http.MethodPost, path, body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), grokChargeTask)
	require.Equal(t, []string{grokChargeUpstream}, f.upstream.submissions)
	require.Equal(t, 1, f.cache.writes)
	require.Len(t, f.cache.pending, 1)
	require.Empty(t, f.cache.claims)
	require.Empty(t, f.usage.logs)
	require.Empty(t, f.billing.commands)
}

func (f *grokChargeFixture) observe(content bool) *httptest.ResponseRecorder {
	path := "/v1/videos/" + grokChargeTask
	if content {
		path += "/content"
	}
	return f.request(http.MethodGet, path, "")
}

func (f *grokChargeFixture) requireCompleted(t *testing.T, w *httptest.ResponseRecorder, content bool) {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	if content {
		require.Equal(t, "fixture-video-content", w.Body.String())
	} else {
		require.Contains(t, w.Body.String(), `"status":"done"`)
	}
}

func (f *grokChargeFixture) requireOneVideoCharge(t *testing.T, model, resolution string, total, actual float64) {
	t.Helper()
	require.Len(t, f.usage.logs, 1, "completion must record exactly one real usage row")
	require.Len(t, f.billing.commands, 1, "completion must reach the standard billing repository exactly once")
	log, cmd := f.usage.logs[0], f.billing.commands[0]
	require.Equal(t, model, log.Model)
	require.Equal(t, model, log.RequestedModel)
	require.NotNil(t, log.UpstreamModel)
	require.Equal(t, grokChargeUpstream, *log.UpstreamModel)
	require.Equal(t, 1, log.VideoCount)
	require.NotNil(t, log.VideoResolution)
	require.Equal(t, resolution, *log.VideoResolution)
	require.NotNil(t, log.VideoDurationSeconds)
	require.Equal(t, 6, *log.VideoDurationSeconds)
	require.Equal(t, service.StableGrokVideoBillingRequestID(grokChargeTask), log.RequestID)
	require.Equal(t, log.RequestID, cmd.RequestID)
	// The existing RED tool emits actual child names and terminal statuses, not
	// raw successful-run logs. Name this child from the unique observed usage row
	// on BOTH versions; all business expectations stay fixed.
	t.Run(fmt.Sprintf("observed_usage_charge_%.6f", log.ActualCost), func(t *testing.T) {
		require.InDelta(t, actual, log.ActualCost, 1e-9)
		require.InDelta(t, total, log.TotalCost, 1e-9)
		require.InDelta(t, actual, cmd.BalanceCost, 1e-9)
	})
}

func TestGrokVideoSubmitPriceModelControlsCompletionCharge(t *testing.T) {
	for _, tc := range []struct {
		name, endpoint, responseModel string
		content                       bool
	}{
		{"create_status", "generations", grokChargeUpstream, false},
		{"edit_status", "edits", grokChargeUpstream, false},
		{"extend_download", "extensions", grokChargeUpstream, true},
		{"missing_response_model", "generations", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGrokChargeFixture(t, false)
			f.upstream.model = tc.responseModel
			f.group.ModelPricing = []service.ChannelModelPricing{
				grokChargeCard(grokChargeCustomer, "720p", 0.2),
				grokChargeCard(grokChargeUpstream, "480p", 0.05),
				grokChargeCard("grok-imagine-video", "480p", 0.05),
			}
			f.submit(t, tc.endpoint)
			f.requireCompleted(t, f.observe(tc.content), tc.content)
			f.requireCompleted(t, f.observe(!tc.content), !tc.content)
			model := tc.responseModel
			if model == "" {
				model = "grok-imagine-video"
			}
			f.requireOneVideoCharge(t, model, "720p", 1.2, 1.8)
			require.Len(t, f.cache.claims, 1)
			require.Equal(t, 2, f.cache.claimAttempts)
			require.Equal(t, 2, f.cache.reads)
			require.Equal(t, 1, f.cache.writes)
		})
	}
}

type grokChargeFallbackLogSink struct {
	mu      sync.Mutex
	reasons []string
	indexed bool
}

func (s *grokChargeFallbackLogSink) WriteLogEvent(event *logger.LogEvent) {
	if event.Message != "grok_media.validated_video_price_fallback" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reason, _ := event.Fields["reason"].(string)
	s.reasons = append(s.reasons, reason)
	skip, _ := event.Fields[logger.OpsSystemLogSkipField].(bool)
	s.indexed = s.indexed || !skip
}

func TestGrokVideoCompletionPriceCompatibility(t *testing.T) {
	logger.InitBootstrap()
	for _, tc := range []struct {
		name          string
		alter         func(*grokChargeFixture)
		total, actual float64
	}{
		{"effective_reprice", func(f *grokChargeFixture) {
			current := *f.group
			current.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeCustomer, "720p", 0.4), f.group.ModelPricing[1]}
			f.group = &current
		}, 2.4, 3.6},
		{"effective_default", func(f *grokChargeFixture) {
			price := 0.3
			f.group.ModelPricing[0] = service.ChannelModelPricing{Models: []string{grokChargeCustomer}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price}
		}, 1.8, 2.7},
		{"deleted_card", func(f *grokChargeFixture) { f.group.ModelPricing = f.group.ModelPricing[1:] }, 0.3, 0.45},
		{"non_video_card", func(f *grokChargeFixture) { f.group.ModelPricing[0].BillingMode = service.BillingModePerRequest }, 0.3, 0.45},
		{"invalid_tier_and_default", func(f *grokChargeFixture) { f.group.ModelPricing[0] = grokChargeCard(grokChargeCustomer, "480p", 0.2) }, 0.3, 0.45},
		{"zero_multiplier", func(f *grokChargeFixture) { f.group.RateMultiplier = 0 }, 1.2, 0},
		{"legacy_pending", func(f *grokChargeFixture) {
			for key := range f.cache.pending {
				f.cache.pending[key] = []byte(fmt.Sprintf(`{"model":%q,"billing_model":%q,"upstream_model":%q,"video_resolution":"720p","video_duration_seconds":6}`, grokChargeCustomer, grokChargeCustomer, grokChargeUpstream))
			}
		}, 0.3, 0.45},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newGrokChargeFixture(t, false)
			f.group.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeCustomer, "720p", 0.2), grokChargeCard(grokChargeUpstream, "720p", 0.05)}
			if tc.name == "zero_multiplier" {
				f.group.RateMultiplier = 0
			}
			f.submit(t, "generations")
			tc.alter(f)
			sink := &grokChargeFallbackLogSink{}
			logger.SetSink(sink)
			t.Cleanup(func() { logger.SetSink(nil) })
			f.requireCompleted(t, f.observe(false), false)
			f.requireOneVideoCharge(t, grokChargeUpstream, "720p", tc.total, tc.actual)
			require.False(t, sink.indexed, "fallback must not add an Ops database log")
			switch tc.name {
			case "deleted_card", "non_video_card":
				require.Equal(t, []string{"group_video_card_missing_or_changed_mode"}, sink.reasons)
			case "invalid_tier_and_default":
				require.Equal(t, []string{"group_video_unit_price_invalid"}, sink.reasons)
			default:
				require.Empty(t, sink.reasons)
			}
		})
	}
	t.Run("unmatched_at_submit", func(t *testing.T) {
		f := newGrokChargeFixture(t, false)
		f.group.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeUpstream, "720p", 0.05)}
		f.submit(t, "generations")
		f.group.ModelPricing = append(f.group.ModelPricing, grokChargeCard(grokChargeCustomer, "720p", 0.2))
		f.requireCompleted(t, f.observe(false), false)
		f.requireOneVideoCharge(t, grokChargeUpstream, "720p", 0.3, 0.45)
	})
	t.Run("relay_only_exact_card_does_not_hide_legacy_wildcard", func(t *testing.T) {
		f := newGrokChargeFixture(t, false)
		var relayOnly service.ChannelModelPricing
		// JSON is the existing group-card representation; the old version may
		// ignore the relay-only field, so this protection is not a new RED target.
		require.NoError(t, json.Unmarshal([]byte(`{"models":["`+grokChargeCustomer+`"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":0.8}]}`), &relayOnly))
		f.group.ModelPricing = []service.ChannelModelPricing{relayOnly, grokChargeCard("grok-imagine-video-cust*", "720p", 0.2), grokChargeCard(grokChargeUpstream, "720p", 0.05)}
		f.submit(t, "generations")
		f.group.ModelPricing[1] = grokChargeCard("grok-imagine-video-cust*", "720p", 0.3)
		f.requireCompleted(t, f.observe(false), false)
		f.requireOneVideoCharge(t, grokChargeUpstream, "720p", 1.8, 2.7)
	})

}

func TestGrokVideoCompletionPendingFailureAndClaimRecovery(t *testing.T) {
	for _, pendingError := range []bool{false, true} {
		for _, durationPresent := range []bool{false, true} {
			t.Run(fmt.Sprintf("read_error_%t_duration_%t", pendingError, durationPresent), func(t *testing.T) {
				f := newGrokChargeFixture(t, false)
				f.group.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeCustomer, "720p", 0.2), grokChargeCard(grokChargeUpstream, "480p", 0.05)}
				f.submit(t, "generations")
				if pendingError {
					f.cache.loadErr = errors.New("fixture pending read error")
				} else {
					clear(f.cache.pending)
				}
				f.upstream.omitDuration = !durationPresent
				f.requireCompleted(t, f.observe(false), false)
				if durationPresent {
					require.Equal(t, 1, f.cache.claimAttempts)
					// With no pending, the old status-only contract uses 480p and does not have the sent model.
					require.Len(t, f.usage.logs, 1)
					require.Len(t, f.billing.commands, 1)
					require.Equal(t, "480p", *f.usage.logs[0].VideoResolution)
					require.InDelta(t, 0.45, f.usage.logs[0].ActualCost, 1e-9)
					require.InDelta(t, 0.45, f.billing.commands[0].BalanceCost, 1e-9)
				} else {
					require.Zero(t, f.cache.claimAttempts)
					require.Empty(t, f.usage.logs)
					require.Empty(t, f.billing.commands)
				}
			})
		}
	}
	t.Run("concurrent_status_and_content", func(t *testing.T) {
		f := newGrokChargeFixture(t, false)
		f.group.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeCustomer, "720p", 0.2), grokChargeCard(grokChargeUpstream, "720p", 0.05)}
		f.submit(t, "generations")
		var wg sync.WaitGroup
		start := make(chan struct{})
		results := make([]*httptest.ResponseRecorder, 2)
		for i := range results {
			wg.Add(1)
			go func() { defer wg.Done(); <-start; results[i] = f.observe(i == 1) }()
		}
		close(start)
		wg.Wait()
		for i, w := range results {
			f.requireCompleted(t, w, i == 1)
		}
		f.requireOneVideoCharge(t, grokChargeUpstream, "720p", 1.2, 1.8)
		require.Equal(t, 2, f.cache.claimAttempts)
		require.Len(t, f.cache.claims, 1)
	})
	t.Run("billing_failure_releases_claim", func(t *testing.T) {
		f := newGrokChargeFixture(t, false)
		f.group.ModelPricing = []service.ChannelModelPricing{grokChargeCard(grokChargeCustomer, "720p", 0.2), grokChargeCard(grokChargeUpstream, "720p", 0.05)}
		f.submit(t, "generations")
		f.billing.failNext = true
		f.requireCompleted(t, f.observe(false), false)
		require.Empty(t, f.billing.commands)
		require.Empty(t, f.cache.claims)
		require.Equal(t, 1, f.cache.releases)
		require.Len(t, f.usage.logs, 1)
		require.Zero(t, f.usage.logs[0].ActualCost)
		f.requireCompleted(t, f.observe(true), true)
		f.requireCompleted(t, f.observe(false), false)
		require.Len(t, f.billing.commands, 1)
		require.InDelta(t, 1.8, f.billing.commands[0].BalanceCost, 1e-9)
		require.Len(t, f.cache.claims, 1)
		require.Equal(t, 1, f.cache.releases)
	})
}

func TestGrokVideoCompletionLeavesSeedanceTokenBilling(t *testing.T) {
	f := newGrokChargeFixture(t, true)
	price := 0.001
	f.group.ModelPricing = []service.ChannelModelPricing{{Models: []string{"doubao-seedance"}, BillingMode: service.BillingModeToken, OutputPrice: &price}}
	w := f.request(http.MethodPost, "/api/v3/contents/generations/tasks", `{"model":"doubao-seedance","content":[{"type":"text","text":"fixture"}]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), grokChargeTask)
	require.Empty(t, f.billing.commands)
	require.Len(t, f.cache.pending, 1)
	for range 2 {
		w = f.request(http.MethodGet, "/api/v3/contents/generations/tasks/"+grokChargeTask, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"status":"succeeded"`)
	}
	require.Len(t, f.usage.logs, 1)
	require.Len(t, f.billing.commands, 1)
	require.Equal(t, 1000, f.usage.logs[0].OutputTokens)
	require.Zero(t, f.usage.logs[0].VideoCount)
	require.InDelta(t, 1.5, f.usage.logs[0].ActualCost, 1e-9)
	require.InDelta(t, 1.5, f.billing.commands[0].BalanceCost, 1e-9)
}
