//go:build unit && !red_old

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayHandlerInlineReferencePriceAndWarnings(t *testing.T) {
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.RequestBodyMemoryBudgetBytes = 1 << 20
	price, cost := 0.75, 0.2
	rules := func(value *float64) []service.VideoRelayPriceRule {
		return []service.VideoRelayPriceRule{{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: value, HasReferenceVideo: true}}
	}
	group := &service.Group{ID: 21, Platform: service.PlatformOpenAI, AllowImageGeneration: true, RateMultiplier: 1, ModelPricing: []service.ChannelModelPricing{{Models: []string{"public-video"}, BillingMode: service.BillingModeVideo, VideoRules: rules(&price)}}}
	accounts := &videoRelayHandlerAccounts{account: &service.Account{ID: 41, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{"base_url": "http://127.0.0.1:1", "api_key": "local-fixture", "model_mapping": map[string]any{"public-video": "mapped-video"}, "openai_capabilities": []any{"videos"},
			"openai_videos": map[string]any{"resolutions": []any{"480p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": rules(&cost), "reference_limits": map[string]any{
				"max_images": 2, "max_videos": 1, "max_total": 3, "allow_image_base64": true, "image_base64_max_bytes": 100, "base64_total_max_bytes": 200, "reference_resolutions": []any{"480p"},
			}}}}}
	user := &service.User{ID: 71, Balance: 10}
	key := &service.APIKey{ID: 81, UserID: user.ID, User: user, GroupID: &group.ID, Group: group}
	billing := service.NewBillingService(cfg, nil)
	cache := service.NewBillingCacheService(nil, &videoRelayHandlerUsers{user: user}, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(cache.Stop)
	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, cfg, nil, nil, billing, nil, cache, repository.NewHTTPUpstream(cfg), nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil, nil)
	audit := &videoRelayHandlerAudit{}
	concurrency := service.NewConcurrencyService(&concurrencyCacheMock{acquireUserSlotFn: func(context.Context, int64, int, string) (bool, error) { return true, nil }})
	g := &OpenAIGatewayHandler{gatewayService: gateway, billingCacheService: cache, apiKeyService: &service.APIKeyService{}, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, time.Second), securityAuditCoordinator: securityaudit.NewCoordinator(audit, nil)}
	store := &videoRelayHandlerStore{}
	h := NewVideoRelayHandler(service.NewVideoRelayService(store, gateway, nil), g)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"public-video","prompt":"Wave @图片1","images":["aW1hZ2U="],"videos":["https://fixture.test/reference.mp4"]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), key)
	c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: user.ID, Concurrency: 1})
	budget := gateway.RequestBodyMemoryBudget()
	require.Same(t, budget, g.RequestBodyMemoryBudget())
	ctx, release := pkghttputil.WithRequestBodyMemoryBudget(c.Request.Context(), budget)
	defer release()
	c.Request = c.Request.WithContext(ctx)
	h.Submit(c)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "prefer_image_urls")
	require.Contains(t, w.Body.String(), "generation_may_take_time")
	require.Equal(t, price, store.task.HoldAmount)
	require.NotNil(t, store.task.UpstreamCost)
	require.Equal(t, cost, *store.task.UpstreamCost)
	require.Equal(t, "aW1hZ2U=", store.task.QueuedInlinePayload)
	require.NotContains(t, string(store.task.QueuedPayload), "aW1hZ2U=")
	require.Len(t, audit.requests, 1)
	var auditBody map[string]any
	require.NoError(t, json.Unmarshal(audit.requests[0].Body, &auditBody))
	require.Equal(t, map[string]any{"prompt": "Wave @图片1"}, auditBody)
	release()
	later, done := pkghttputil.WithRequestBodyMemoryBudget(context.Background(), budget)
	defer done()
	require.NoError(t, pkghttputil.ReserveRequestBodyMemory(later, 1<<20))
}
