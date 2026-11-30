//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Keep the real durable repository in the path while retaining the actual
// command for the same-event replay assertion.
type speechBillingCapture struct {
	service.UsageBillingRepository
	mu       sync.Mutex
	commands []service.UsageBillingCommand
}

func (r *speechBillingCapture) Apply(ctx context.Context, cmd *service.UsageBillingCommand) (*service.UsageBillingApplyResult, error) {
	r.mu.Lock()
	r.commands = append(r.commands, *cmd)
	r.mu.Unlock()
	return r.UsageBillingRepository.Apply(ctx, cmd)
}

func (r *speechBillingCapture) snapshot() []service.UsageBillingCommand {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]service.UsageBillingCommand(nil), r.commands...)
}

type speechFailingReserveCache struct {
	service.BillingCache
	service.InflightBalanceReservationCache
	calls atomic.Int32
}

func (c *speechFailingReserveCache) ReserveInflightBalance(context.Context, int64, string, float64, float64, time.Duration) (bool, float64, error) {
	c.calls.Add(1)
	return false, 0, errors.New("fixture reservation failure")
}

type speechBillingFixture struct {
	router        *gin.Engine
	user          *service.User
	key           *service.APIKey
	group         *service.Group
	account       *service.Account
	groups        service.GroupRepository
	accounts      service.AccountRepository
	subscription  *service.UserSubscription
	redis         *redis.Client
	concurrency   service.ConcurrencyCache
	cache         *service.BillingCacheService
	billing       *speechBillingCapture
	failedReserve *speechFailingReserveCache
}

func newSpeechBillingFixture(t *testing.T, upstream string, balance, price, userMultiplier, accountMultiplier float64, subscription, profitGate, failReserve bool, reservationCap float64) *speechBillingFixture {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	rdb := testRedis(t)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.MaxBodySize = 64 * 1024
	cfg.Gateway.TextMaxBodySize = 64 * 1024
	cfg.Gateway.RequestBodyMemoryBudgetBytes = 1 << 20
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: reservationCap > 0 || failReserve, MaxReservationUSD: reservationCap, TTLSeconds: 60}
	accounts := NewAccountRepository(client, integrationDB, nil)
	users := NewUserRepository(client, integrationDB)
	groups := NewGroupRepository(client, integrationDB)
	keysRepo := NewAPIKeyRepository(client, integrationDB)
	subRepo := NewUserSubscriptionRepository(client)
	rates := NewUserGroupRateRepository(integrationDB)
	group := mustCreateGroup(t, client, &service.Group{Name: "speech-" + uuid.NewString(), Platform: service.PlatformOpenAI,
		RateMultiplier: 1, ProfitControlEnabled: profitGate, ProfitMinMargin: 0.2})
	if subscription {
		group.SubscriptionType = service.SubscriptionTypeSubscription
		limit := 100.0
		group.DailyLimitUSD, group.WeeklyLimitUSD, group.MonthlyLimitUSD = &limit, &limit, &limit
	}
	group.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"public-speech"}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &price}}
	require.NoError(t, groups.Update(ctx, group))
	user := mustCreateUser(t, client, &service.User{Balance: balance, Concurrency: 4})
	require.NoError(t, rates.SyncUserGroupRates(ctx, user.ID, map[int64]*float64{group.ID: &userMultiplier}))
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-fixture-" + uuid.NewString(), GroupID: &group.ID, Quota: 100, RateLimit5h: 100})
	account := mustCreateAccount(t, client, &service.Account{Name: "speech-account-" + uuid.NewString(), Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 4,
		Credentials: map[string]any{"api_key": "fixture-only", "base_url": upstream, "openai_capabilities": []string{"chat_completions", "audio_speech"},
			"model_mapping": map[string]any{"public-speech": "provider-speech"}}, Extra: map[string]any{"quota_limit": 100.0}})
	_, err := client.Account.UpdateOneID(account.ID).SetRateMultiplier(accountMultiplier).Save(ctx)
	require.NoError(t, err)
	mustBindAccountToGroup(t, client, account.ID, group.ID, 1)
	var sub *service.UserSubscription
	if subscription {
		sub = mustCreateSubscription(t, client, &service.UserSubscription{UserID: user.ID, GroupID: group.ID})
	}
	// The shared repository harness must not retain this fixture's data after
	// success or assertion failure. Scope cleanup strictly to its own IDs.
	t.Cleanup(func() {
		cleanup := context.Background()
		for _, statement := range []struct {
			query string
			id    int64
		}{
			{`DELETE FROM video_relay_tasks WHERE api_key_id=$1`, key.ID},
			{`DELETE FROM usage_billing_dedup WHERE api_key_id=$1`, key.ID},
			{`DELETE FROM scheduler_outbox WHERE account_id=$1`, account.ID},
			{`DELETE FROM scheduler_outbox WHERE group_id=$1`, group.ID},
			{`DELETE FROM users WHERE id=$1`, user.ID},
			{`DELETE FROM accounts WHERE id=$1`, account.ID},
			{`DELETE FROM groups WHERE id=$1`, group.ID},
		} {
			_, err := integrationDB.ExecContext(cleanup, statement.query, statement.id)
			require.NoError(t, err)
		}
	})
	var bc service.BillingCache = NewBillingCache(rdb)
	// Warm the real cache so this test examines the synchronous reservation
	// deduction rather than racing the existing asynchronous cache-fill path.
	require.NoError(t, bc.SetUserBalance(ctx, user.ID, balance))
	var failed *speechFailingReserveCache
	if failReserve {
		actual, ok := bc.(service.InflightBalanceReservationCache)
		require.True(t, ok)
		failed = &speechFailingReserveCache{BillingCache: bc, InflightBalanceReservationCache: actual}
		bc = failed
	}
	cache := service.NewBillingCacheService(bc, users, subRepo, keysRepo, nil, rates, cfg, nil)
	t.Cleanup(cache.Stop)
	subs := service.NewSubscriptionService(groups, subRepo, cache, client, cfg)
	t.Cleanup(subs.Stop)
	keys := service.NewAPIKeyService(keysRepo, users, groups, subRepo, rates, NewAPIKeyCache(rdb), cfg)
	concurrencyCache := NewConcurrencyCache(rdb, 1, 10)
	concurrency := service.NewConcurrencyService(concurrencyCache)
	billing := service.NewBillingService(cfg, nil)
	resolver := service.NewModelPricingResolver(nil, billing)
	transport := NewHTTPUpstream(cfg)
	billingRepo := &speechBillingCapture{UsageBillingRepository: NewUsageBillingRepository(client, integrationDB)}
	openAI := service.NewOpenAIGatewayService(accounts, NewUsageLogRepository(client, integrationDB), billingRepo, users, subRepo, rates,
		nil, cfg, nil, concurrency, billing, nil, cache, transport, &service.DeferredService{}, nil, nil, resolver, nil, nil, nil, nil)
	gateway := handler.NewOpenAIGatewayHandler(openAI, concurrency, cache, keys, nil, nil, nil, nil, cfg)
	catalog := service.NewGatewayService(accounts, groups, nil, nil, users, nil, nil, nil, cfg, nil, concurrency, billing,
		nil, cache, nil, transport, nil, nil, nil, nil, nil, nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil)
	models := handler.NewGatewayHandler(catalog, openAI, nil, nil, nil, concurrency, cache, nil, keys, nil, nil, nil, nil, cfg, nil)
	videoHandler := handler.NewVideoRelayHandler(service.NewVideoRelayService(NewVideoRelayRepository(integrationDB), openAI, keys), gateway)
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.Use(middleware.SessionBindingContext(cfg))
	routes.RegisterGatewayRoutes(router, &handler.Handlers{Gateway: models, OpenAIGateway: gateway, VideoRelay: videoHandler},
		middleware.NewAPIKeyAuthMiddleware(keys, subs, cfg), keys, nil, nil, nil, nil, cfg)
	return &speechBillingFixture{router: router, user: user, key: key, group: group, account: account, groups: groups, accounts: accounts, subscription: sub, redis: rdb,
		concurrency: concurrencyCache, cache: cache, billing: billingRepo, failedReserve: failed}
}

var speechBillingAudio = []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, 0, 0xff, 0xfb}

func (f *speechBillingFixture) request(path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"public-speech","input":"fixture text","voice":"alloy","response_format":"mp3"}`))
	req.Header.Set("Authorization", "Bearer "+f.key.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Request-ID", "same-client-fixture")
	req.Header.Set("X-Request-ID", "same-client-fixture")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *speechBillingFixture) assertReleased(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	zset, _ := billingInflightKeys(f.user.ID)
	require.Eventually(t, func() bool {
		users, userErr := f.concurrency.GetUserConcurrency(ctx, f.user.ID)
		accounts, accountErr := f.concurrency.GetAccountConcurrency(ctx, f.account.ID)
		reserved, reserveErr := f.redis.ZCard(ctx, zset).Result()
		return userErr == nil && accountErr == nil && reserveErr == nil && users == 0 && accounts == 0 && reserved == 0
	}, 3*time.Second, 20*time.Millisecond)
}

func TestOpenAISpeechFixedQuoteBillingIntegration(t *testing.T) {
	for _, tc := range []struct {
		name                                     string
		subscription                             bool
		price, userMultiplier, accountMultiplier float64
		count                                    int
		charge, accountCharge                    float64
	}{
		{"balance", false, .25, 2, 1.5, 2, 1, .75},
		{"zero_multiplier", false, .25, 0, 1.5, 1, 0, .375},
		{"tiny_subscription", true, 4e-9, 10, 10, 1, 4e-8, 4e-8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var status atomic.Int32
			status.Store(http.StatusOK)
			var hits atomic.Int32
			var actualModel atomic.Value
			var f *speechBillingFixture
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := hits.Add(1)
				// Change the real stored card after admission but before the
				// first successful audio. Its charge must stay on the quote.
				if attempt == 1 && !tc.subscription {
					changed := *f.group
					higher := 12.0
					changed.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"public-speech"}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &higher}}
					if err := f.groups.Update(r.Context(), &changed); err != nil {
						http.Error(w, "fixture price update failed", http.StatusInternalServerError)
						return
					}
				}
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) == nil {
					if model, ok := body["model"].(string); ok {
						actualModel.Store(model)
					}
				}
				w.Header().Set("X-Request-Id", "same-upstream-fixture")
				if status.Load() != http.StatusOK {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(int(status.Load()))
					_, _ = w.Write([]byte(`{"error":{"message":"fixture unavailable"}}`))
					return
				}
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write(speechBillingAudio)
			}))
			defer upstream.Close()
			f = newSpeechBillingFixture(t, upstream.URL, 100, tc.price, tc.userMultiplier, tc.accountMultiplier, tc.subscription, false, false, 1)
			for i := 0; i < tc.count; i++ {
				path := "/v1/audio/speech"
				if i%2 == 1 {
					path = "/audio/speech"
				}
				rec := f.request(path)
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.Equal(t, speechBillingAudio, rec.Body.Bytes())
				require.Equal(t, "provider-speech", actualModel.Load())
				if i == 0 && !tc.subscription {
					var after float64
					require.NoError(t, integrationDB.QueryRowContext(context.Background(), "SELECT balance FROM users WHERE id=$1", f.user.ID).Scan(&after))
					require.InDelta(t, 100-tc.price*tc.userMultiplier, after, 1e-12)
					require.NoError(t, f.groups.Update(context.Background(), f.group))
				}
			}
			cmds := f.billing.snapshot()
			require.Len(t, cmds, tc.count)
			for _, cmd := range cmds {
				require.True(t, strings.HasPrefix(cmd.RequestID, "openai_speech:"))
			}
			if tc.count > 1 {
				require.NotEqual(t, cmds[0].RequestID, cmds[1].RequestID)
			}
			dup, err := f.billing.UsageBillingRepository.Apply(context.Background(), &cmds[0])
			require.NoError(t, err)
			require.NotNil(t, dup)
			require.False(t, dup.Applied)
			status.Store(http.StatusServiceUnavailable)
			require.GreaterOrEqual(t, f.request("/v1/audio/speech").Code, 400)
			require.Len(t, f.billing.snapshot(), tc.count, "unconfirmed generation does not bill")
			require.EqualValues(t, tc.count+1, hits.Load(), "5xx isn't replayed")
			ctx := context.Background()
			var balance, quota, rate, accountCost float64
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", f.user.ID).Scan(&balance))
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT quota_used, usage_5h FROM api_keys WHERE id=$1", f.key.ID).Scan(&quota, &rate))
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT COALESCE((extra->>'quota_used')::numeric,0) FROM accounts WHERE id=$1", f.account.ID).Scan(&accountCost))
			require.InDelta(t, tc.charge, quota, 1e-12)
			require.InDelta(t, tc.charge, rate, 1e-12)
			require.InDelta(t, tc.accountCharge, accountCost, 1e-12)
			if tc.subscription {
				var used float64
				require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT daily_usage_usd FROM user_subscriptions WHERE id=$1", f.subscription.ID).Scan(&used))
				require.InDelta(t, tc.charge, used, 1e-12)
				require.Equal(t, 100.0, balance)
			} else {
				require.InDelta(t, 100-tc.charge, balance, 1e-12)
				cached, cacheErr := f.cache.GetUserBalance(ctx, f.user.ID)
				require.NoError(t, cacheErr)
				require.InDelta(t, balance, cached, 1e-10)
			}
			var rows, unique int
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*),count(DISTINCT request_id) FROM usage_logs WHERE api_key_id=$1 AND billing_mode='per_request' AND upstream_model='provider-speech'", f.key.ID).Scan(&rows, &unique))
			require.Equal(t, tc.count, rows)
			require.Equal(t, tc.count, unique)
			f.assertReleased(t)
		})
	}
}

func TestOpenAISpeechInflightAndProfitIntegration(t *testing.T) {
	t.Run("cap_first_admission_and_release", func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				close(started)
				<-release
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(speechBillingAudio)
		}))
		defer upstream.Close()
		var once sync.Once
		defer once.Do(func() { close(release) })
		f := newSpeechBillingFixture(t, upstream.URL, .5, 1.5, 1, 1, false, false, false, .6)
		response := make(chan *httptest.ResponseRecorder, 1)
		go func() { response <- f.request("/v1/audio/speech") }()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("first below-estimate request didn't reach upstream")
		}
		_, hash := billingInflightKeys(f.user.ID)
		// The integration Redis hook prefixes HGETALL, but not HVALS.
		// Inspect the same actual namespaced hash written by ReserveInflight.
		vals, err := f.redis.HGetAll(context.Background(), hash).Result()
		require.NoError(t, err)
		require.Len(t, vals, 1)
		for _, value := range vals {
			amount, err := strconv.ParseFloat(value, 64)
			require.NoError(t, err)
			require.InDelta(t, .6, amount, 1e-9)
		}
		require.GreaterOrEqual(t, f.request("/v1/audio/speech").Code, 400)
		require.EqualValues(t, 1, hits.Load())
		once.Do(func() { close(release) })
		select {
		case rec := <-response:
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		case <-time.After(5 * time.Second):
			t.Fatal("first response did not finish")
		}
		require.Len(t, f.billing.snapshot(), 1)
		var balance float64
		require.NoError(t, integrationDB.QueryRowContext(context.Background(), "SELECT balance FROM users WHERE id=$1", f.user.ID).Scan(&balance))
		require.InDelta(t, -1, balance, 1e-9, "cap is an in-flight estimate, not the actual charge")
		f.assertReleased(t)
	})
	for _, tc := range []struct {
		name                string
		profit, failReserve bool
		rate                float64
		expected            bool
	}{
		{"profit_veto", true, false, 1.2, false},
		{"profit_disabled_and_redis_reserve_fail_open", false, true, 1.2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write(speechBillingAudio)
			}))
			defer upstream.Close()
			f := newSpeechBillingFixture(t, upstream.URL, 10, .5, 1, tc.rate, false, tc.profit, tc.failReserve, 1)
			rec := f.request("/v1/audio/speech")
			if tc.expected {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				require.EqualValues(t, 1, hits.Load())
				require.Len(t, f.billing.snapshot(), 1)
				require.EqualValues(t, 1, f.failedReserve.calls.Load())
			} else {
				require.GreaterOrEqual(t, rec.Code, 400)
				require.Zero(t, hits.Load())
				require.Empty(t, f.billing.snapshot())
			}
			f.assertReleased(t)
		})
	}
}

// A real mixed account remains eligible for its original video endpoint after
// speech rejects. Submission is a durable queued task; no real provider is used.
func TestOpenAISpeechFailuresDoNotDisableMixedVideoIntegration(t *testing.T) {
	var status atomic.Int32
	var hits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(int(status.Load()))
		_, _ = w.Write([]byte(`{"error":{"message":"fixture endpoint refusal"}}`))
	}))
	defer upstream.Close()
	f := newSpeechBillingFixture(t, upstream.URL, 100, .25, 1, 1, false, false, false, 1)
	ctx := context.Background()
	price := .1
	f.group.AllowImageGeneration = true
	f.group.ModelPricing = append(f.group.ModelPricing, service.ChannelModelPricing{Platform: service.PlatformOpenAI, Models: []string{"public-video"}, BillingMode: service.BillingModeVideo,
		VideoRules: []service.VideoRelayPriceRule{{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &price}}})
	require.NoError(t, f.groups.Update(ctx, f.group))
	f.account.Credentials["openai_capabilities"] = []string{"chat_completions", "audio_speech", "videos", "media_multi_endpoint"}
	f.account.Credentials["model_mapping"] = map[string]any{"public-speech": "provider-speech", "public-video": "provider-video"}
	f.account.Credentials["openai_videos"] = map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(f.account.Platform, f.account.Type, f.account.Credentials))
	rate := 1.0
	f.account.RateMultiplier = &rate
	require.NoError(t, f.accounts.Update(ctx, f.account))
	for _, code := range []int{401, 402, 403, 405, 429, 503} {
		status.Store(int32(code))
		require.GreaterOrEqual(t, f.request("/v1/audio/speech").Code, 400)
		a, err := f.accounts.GetByID(ctx, f.account.ID)
		require.NoError(t, err)
		require.Equal(t, service.StatusActive, a.Status)
		require.True(t, a.Schedulable)
		require.Nil(t, a.RateLimitResetAt)
		require.Nil(t, a.TempUnschedulableUntil)
		require.Nil(t, a.OverloadUntil)
		require.True(t, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
		require.True(t, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	}
	require.EqualValues(t, 6, hits.Load())
	require.Empty(t, f.billing.snapshot())
	accepted := videoRelayAuditRequest(f.router, f.key.Key, http.MethodPost, "/v1/videos", `{"model":"public-video","prompt":"fixture","seconds":5,"resolution":"480p"}`)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	var submitted struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &submitted))
	require.Equal(t, service.VideoRelayStatusQueued, submitted.Status)
	require.NotEmpty(t, submitted.ID)
	// The integration DB is shared. Refund this exact unsent queued fixture
	// through the original claim/settlement path without sending audio or video.
	repo := NewVideoRelayRepository(integrationDB)
	claim, err := repo.(service.VideoRelayQueueRepository).ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, submitted.ID, claim.TaskID)
	finished, result, err := repo.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.Applied)
	require.Equal(t, service.VideoRelayRefunded, finished.BillingState)
	var pending bool
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT queued_payload IS NOT NULL FROM video_relay_tasks WHERE task_id=$1`, submitted.ID).Scan(&pending))
	require.False(t, pending)
	require.EqualValues(t, 6, hits.Load(), "video still queues on the original durable route, rather than calling speech")
}
