//go:build unit && !red_old

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type memberUsageRepo struct {
	service.UserRepository
	service.EnterpriseRepository
	spending    service.EnterpriseSpending
	quota, used float64
	readIDs     []int64
	keyIDs      []int64
	err         error
}

func (r *memberUsageRepo) EnterpriseSpending(_ context.Context, id int64) (*service.EnterpriseSpending, error) {
	r.readIDs = append(r.readIDs, id)
	return &r.spending, r.err
}

func (r *memberUsageRepo) EnterpriseKeyUsage(_ context.Context, id, keyID int64) (*service.EnterpriseKeyUsage, error) {
	r.readIDs = append(r.readIDs, id)
	r.keyIDs = append(r.keyIDs, keyID)
	started := time.Now()
	return &service.EnterpriseKeyUsage{
		Spending: r.spending, Quota: r.quota,
		Windows: service.APIKeyRateLimitData{QuotaUsed: r.used, Usage1d: 3, Window1dStart: &started},
	}, r.err
}

type memberUsageKeyRepo struct {
	service.APIKeyRepository
	reads int
}

func (r *memberUsageKeyRepo) GetRateLimitData(context.Context, int64) (*service.APIKeyRateLimitData, error) {
	r.reads++
	started := time.Now()
	return &service.APIKeyRateLimitData{Window1dStart: &started, Usage1d: 3}, nil
}

func TestEnterpriseGatewayUsageAndConcurrency(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Run("member_usage", testMemberGatewayUsage)
	t.Run("voice_and_search", testEnterpriseVoiceAndSearch)
	t.Run("failover_and_disconnect", testEnterpriseVoiceFailover)
	t.Run("key_price", func(t *testing.T) {
		for _, platform := range []string{service.PlatformAnthropic, service.PlatformOpenAI} {
			group := &service.Group{ID: 3, Platform: platform, RateMultiplier: 1}
			key := &service.APIKey{UserID: 10, User: &service.User{ID: 10, EnterpriseID: 1}, Group: group, GroupID: &group.ID}
			rate := 0.5
			repo := &keyBillingUserGroupRateRepo{rate: &rate}
			c, w := newKeyBillingContext(key)
			newKeyBillingHandler(repo).KeyBillingInfo(c)
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, int64(1), repo.gotUserID)
			require.Equal(t, 1, repo.lookupCalls)
			var response keyBillingInfoResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.Equal(t, 0.5, response.ResolvedRateMultiplier)
		}
	})
}

func testMemberGatewayUsage(t *testing.T) {
	daily, total, zero := 15.0, 100.0, 0.0
	for _, tc := range []struct {
		name        string
		user        service.User
		quota, rate float64
		spending    service.EnterpriseSpending
		remaining   float64
	}{
		{"member_tighter", service.User{ID: 10, EnterpriseID: 1}, 50, 0, service.EnterpriseSpending{Daily: &daily, DailyUsed: 13}, 2},
		{"key_tighter", service.User{ID: 10, EnterpriseID: 1}, 10, 0, service.EnterpriseSpending{Total: &total, TotalUsed: 90}, 1},
		{"rate_only", service.User{ID: 10, EnterpriseID: 1, EnterpriseRole: service.EnterpriseAdmin}, 0, 20, service.EnterpriseSpending{Total: &total, TotalUsed: 97}, 3},
		{"zero_limit", service.User{ID: 10, EnterpriseID: 1}, 50, 0, service.EnterpriseSpending{Daily: &zero}, 0},
		{"unlimited_member", service.User{ID: 10, EnterpriseID: 1}, 50, 0, service.EnterpriseSpending{}, 50},
		{"unlimited_key", service.User{ID: 10, EnterpriseID: 1}, 0, 0, service.EnterpriseSpending{Daily: &daily, DailyUsed: 6}, 9},
		{"owner", service.User{ID: 1, EnterpriseID: 1}, 50, 0, service.EnterpriseSpending{}, 50},
		{"personal", service.User{ID: 10}, 50, 0, service.EnterpriseSpending{}, 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &memberUsageRepo{spending: tc.spending, quota: tc.quota}
			if tc.name == "key_tighter" {
				// The cached key still says zero used after a charge below its limit.
				repo.used = 9
			}
			keys := &memberUsageKeyRepo{}
			h := &GatewayHandler{
				userService:   service.NewUserService(repo, nil, nil, nil),
				apiKeyService: service.NewAPIKeyService(keys, nil, nil, nil, nil, nil, &config.Config{}),
			}
			key := &service.APIKey{ID: 20, UserID: tc.user.ID, User: &tc.user, Status: service.StatusAPIKeyActive, Quota: tc.quota, RateLimit1d: tc.rate}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
			c.Set(string(middleware.ContextKeyAPIKey), key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.user.ID})
			h.Usage(c)
			require.Equal(t, http.StatusOK, w.Code)
			var response map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.Equal(t, tc.remaining, response["remaining"])
			require.Equal(t, "USD", response["unit"])
			if tc.quota > 0 {
				require.Equal(t, tc.quota-repo.used, response["quota"].(map[string]any)["remaining"])
				require.Equal(t, repo.used, response["quota"].(map[string]any)["used"])
				require.Zero(t, key.QuotaUsed)
			}
			if tc.rate > 0 {
				require.Equal(t, float64(17), response["rate_limits"].([]any)[0].(map[string]any)["remaining"])
			}
			if tc.user.IsEnterpriseMember() {
				require.Equal(t, []int64{tc.user.ID}, repo.readIDs)
				if tc.quota > 0 || tc.rate > 0 {
					require.Equal(t, []int64{key.ID}, repo.keyIDs)
				}
				require.Zero(t, keys.reads)
				require.NotContains(t, response, "balance")
				amounts, err := json.Marshal(tc.spending)
				require.NoError(t, err)
				actual, err := json.Marshal(response["enterprise_quota"])
				require.NoError(t, err)
				require.JSONEq(t, string(amounts), string(actual))
			} else {
				require.Empty(t, repo.readIDs)
				require.NotContains(t, response, "enterprise_quota")
			}
		})
	}

	t.Run("subscription", func(t *testing.T) {
		repo := &memberUsageRepo{err: errors.New("quota unavailable")}
		h := &GatewayHandler{
			userService:   service.NewUserService(repo, nil, nil, nil),
			apiKeyService: service.NewAPIKeyService(&memberUsageKeyRepo{}, nil, nil, nil, nil, nil, &config.Config{}),
		}
		for _, limit := range []float64{50, 0} {
			key := &service.APIKey{
				ID: 20, UserID: 10, User: &service.User{ID: 10, EnterpriseID: 1},
				Group: &service.Group{SubscriptionType: service.SubscriptionTypeSubscription},
				Quota: limit, RateLimit1d: 20, Status: service.StatusAPIKeyActive,
			}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
			c.Set(string(middleware.ContextKeyAPIKey), key)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 10})
			c.Set(string(middleware.ContextKeySubscription), &service.UserSubscription{})
			h.Usage(c)
			require.Equal(t, http.StatusOK, w.Code)
			require.Empty(t, repo.readIDs)
			var response map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
			require.NotContains(t, response, "enterprise_quota")
			require.Contains(t, response, "rate_limits")
			if limit > 0 {
				require.Equal(t, limit, response["remaining"])
			} else {
				require.NotContains(t, response, "remaining")
			}
		}
	})

	t.Run("read_failure", func(t *testing.T) {
		repo := &memberUsageRepo{err: errors.New("quota unavailable")}
		h := &GatewayHandler{userService: service.NewUserService(repo, nil, nil, nil)}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/usage", nil)
		c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{ID: 20, User: &service.User{ID: 10, EnterpriseID: 1}, Quota: 50})
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 10})
		h.Usage(c)
		require.Equal(t, http.StatusInternalServerError, w.Code)
		require.NotContains(t, w.Body.String(), "remaining")
	})
}

func testEnterpriseVoiceAndSearch(t *testing.T) {
	h, _, _, upstream := newGrokMediaSlotHandler(t, false, false)
	slots := &concurrencyCacheMock{}
	h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(slots), SSEPingFormatNone, time.Second)
	search := &GatewayHandler{billingCacheService: h.billingCacheService, concurrencyHelper: h.concurrencyHelper}
	user := &service.User{ID: 10, EnterpriseID: 1, Concurrency: 1}
	calls := 0
	slots.acquireUserSlotFn = func(_ context.Context, id int64, limit int, _ string) (bool, error) {
		require.Equal(t, user.ID, id)
		require.Equal(t, user.Concurrency, limit)
		calls++
		return false, nil
	}
	for _, endpoint := range []string{"tts", "stt", "custom-voices", "realtime", "web_search", "x_search"} {
		t.Run(endpoint, func(t *testing.T) {
			before := calls
			c, w := grokMediaSlotContext(context.Background(), true)
			key, _ := middleware.GetAPIKeyFromContext(c)
			key.User = user
			key.ID++
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, strings.NewReader(`{"input":"hello","query":"test"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			switch endpoint {
			case "realtime":
				c.Request.Method = http.MethodGet
				c.Request.Header.Set("Connection", "Upgrade")
				c.Request.Header.Set("Upgrade", "websocket")
				// No upstream is available even if a regression bypasses the limit.
				realtime := &OpenAIGatewayHandler{
					gatewayService:      service.NewOpenAIGatewayService(&openAIImagesFailoverAccountRepo{}, nil, nil, nil, nil, nil, nil, h.cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil),
					billingCacheService: h.billingCacheService,
					apiKeyService:       h.apiKeyService,
					concurrencyHelper:   h.concurrencyHelper,
				}
				realtime.GrokRealtime(c)
			case "web_search", "x_search":
				c.Set("grok_x_search_endpoint", endpoint == "x_search")
				key.GroupID = nil
				search.WebSearch(c)
			default:
				h.GrokVoice(c, endpoint)
			}
			require.Equal(t, http.StatusTooManyRequests, w.Code)
			require.Contains(t, w.Body.String(), gatewayConcurrencyLimitCode)
			require.Equal(t, before+1, calls)
			require.Zero(t, slots.releaseUserCalled)
			require.Zero(t, upstream.calls)
		})
	}

	t.Run("owner_and_cache_failure", func(t *testing.T) {
		user.ID, user.EnterpriseID = 1, 1
		slots.acquireUserSlotFn = func(_ context.Context, id int64, limit int, _ string) (bool, error) {
			require.Equal(t, user.ID, id)
			require.Equal(t, 1, limit)
			return false, errors.New("cache unavailable")
		}
		c, w := grokMediaSlotContext(context.Background(), true)
		key, _ := middleware.GetAPIKeyFromContext(c)
		key.User = user
		h.GrokVoice(c, "custom-voices")
		require.Equal(t, http.StatusServiceUnavailable, w.Code)
		require.Zero(t, upstream.calls)
	})

	t.Run("personal_and_voice_management", func(t *testing.T) {
		for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodPatch, http.MethodDelete} {
			c, w := grokMediaSlotContext(context.Background(), true)
			key, _ := middleware.GetAPIKeyFromContext(c)
			if method != http.MethodPost {
				key.User = &service.User{ID: 10, EnterpriseID: 1, Concurrency: 1}
			}
			c.Request.Method = method
			h.GrokVoice(c, "custom-voices")
			require.Equal(t, http.StatusOK, w.Code)
		}
		require.Equal(t, 4, upstream.calls)
	})
}

type releaseNotifyingSlots struct {
	*grokMediaSlotsCache
	releasedUser chan struct{}
}

func (s *releaseNotifyingSlots) ReleaseUserSlot(ctx context.Context, id int64, request string) error {
	err := s.grokMediaSlotsCache.ReleaseUserSlot(ctx, id, request)
	close(s.releasedUser)
	return err
}

func testEnterpriseVoiceFailover(t *testing.T) {
	h, slots, _, upstream := newGrokMediaSlotHandler(t, false, false)
	notify := &releaseNotifyingSlots{grokMediaSlotsCache: slots, releasedUser: make(chan struct{})}
	h.concurrencyHelper = NewConcurrencyHelper(service.NewConcurrencyService(notify), SSEPingFormatNone, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, w := grokMediaSlotContext(ctx, true)
	key, _ := middleware.GetAPIKeyFromContext(c)
	key.User = &service.User{ID: 10, EnterpriseID: 1, Concurrency: 1}
	var accounts []int64
	upstream.call = func(_ *http.Request, id int64) (*http.Response, error) {
		accounts = append(accounts, id)
		slots.mu.Lock()
		require.Len(t, slots.users, 1)
		require.Equal(t, 1, slots.userAcquired)
		slots.mu.Unlock()
		status := http.StatusOK
		if len(accounts) == 1 {
			status = http.StatusServiceUnavailable
		} else {
			cancel()
			select {
			case <-notify.releasedUser:
			case <-time.After(time.Second):
				t.Fatal("user slot still held after cancellation while the upstream is active")
			}
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	}
	h.GrokVoice(c, "custom-voices")
	require.Equal(t, http.StatusOK, w.Code)
	require.Len(t, accounts, 2)
	require.NotEqual(t, accounts[0], accounts[1])
	slots.assertReleased(t)
	require.Equal(t, 1, slots.userReleased)
}
