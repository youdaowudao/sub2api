//go:build unit

package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Keep this regression compatible with the original four-field video request
// and legacy group pricing, so RED exercises the old actual HTTP submit path.
func TestVideoRelaySubmitPricedRouteCooling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	price := 0.1
	group := &service.Group{ID: 21, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []service.ChannelModelPricing{{Models: []string{"public-video"}, BillingMode: service.BillingModeVideo,
			Intervals: []service.PricingInterval{{TierLabel: "720p", PerRequestPrice: &price}}}}}
	user := &service.User{ID: 71, Balance: 10}
	key := &service.APIKey{ID: 81, UserID: user.ID, User: user, GroupID: &group.ID, Group: group}
	account := func(id int64, resolution string) service.Account {
		return service.Account{ID: id, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
			GroupIDs: []int64{group.ID}, Priority: int(id), Credentials: map[string]any{
				"base_url": "https://fixture.test", "api_key": "local-simulator", "model_mapping": map[string]any{"public-video": "mapped-video"},
				"openai_capabilities": []any{"videos"},
				"openai_videos":       map[string]any{"resolutions": []any{resolution}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5},
			}}
	}
	first, second := account(41, "480p"), account(42, "720p")
	coolingUntil := time.Now().Add(time.Hour)
	second.RateLimitResetAt = &coolingUntil
	// Reuse the existing candidate fixture: metadata can still be visible
	// in a scheduling snapshot while the account is cooling.
	accounts := &openAIImagesFailoverAccountRepo{accounts: []service.Account{first, second}}
	upstream := &grokMediaSlotUpstream{call: func(*http.Request, int64) (*http.Response, error) {
		t.Fatal("a rejected video must not be sent")
		return nil, nil
	}}
	billing := service.NewBillingService(cfg, nil)
	cache := service.NewBillingCacheService(nil, &videoRelayHandlerUsers{user: user}, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	slots := &grokMediaSlotsCache{accounts: map[string]int64{}, users: map[string]int64{}}
	concurrency := service.NewConcurrencyService(slots)
	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, cfg, nil, concurrency, billing, nil, cache,
		upstream, nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
	g := &OpenAIGatewayHandler{
		gatewayService: gateway, billingCacheService: cache, apiKeyService: &service.APIKeyService{},
		concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second),
	}
	store := &videoRelayHandlerStore{}
	h := NewVideoRelayHandler(service.NewVideoRelayService(store, gateway, nil), g)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"public-video","prompt":"waves","seconds":5}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), key)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: user.ID, Concurrency: 1})
	h.Submit(c)

	require.Empty(t, store.task.TaskID, "no reservation or frozen amount")
	require.Zero(t, upstream.calls)
	slots.assertReleased(t)
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.JSONEq(t, `{"error":{"type":"upstream_error","message":"No video route is available. Try again later. 暂时没有可用的视频线路，请稍后重试。本次未扣费。"}}`, w.Body.String())
}
