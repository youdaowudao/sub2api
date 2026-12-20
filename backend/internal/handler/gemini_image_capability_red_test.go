//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGeminiIndependentImageTaskDoesNotReadContentStickyBinding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(3)
	group := &service.Group{ID: groupID, Platform: service.PlatformComposite, Status: service.StatusActive, Hydrated: true, AllowImageGeneration: true, RateMultiplier: 1}
	key := &service.APIKey{ID: 9, UserID: 7, Group: group, GroupID: &groupID, User: &service.User{ID: 7, Balance: 100, Concurrency: 8}}
	cache := &stickyWritebackCache{accountID: 2}
	cfg := &config.Config{RunMode: config.RunModeSimple}
	snapshot := service.NewSchedulerSnapshotService(&fakeSchedulerCache{}, nil, nil, nil, nil)
	bcs := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(bcs.Stop)
	concurrency := service.NewConcurrencyService(&fakeConcurrencyCache{})
	gw := service.NewGatewayService(nil, &fakeGroupRepo{group: group}, nil, nil, nil, nil, nil, cache, cfg,
		snapshot, concurrency, service.NewBillingService(cfg, nil), nil, bcs, nil, nil, &service.DeferredService{}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := &GatewayHandler{gatewayService: gw, billingCacheService: bcs, concurrencyHelper: NewConcurrencyHelper(concurrency, SSEPingFormatNone, 0), cfg: cfg}
	body := `{"contents":[{"role":"user","parts":[{"text":"draw a leaf"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":"8K"}}}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/nano-banana-3:generateContent/async", strings.NewReader(body))
	c.Params = gin.Params{{Key: "modelAction", Value: "/nano-banana-3:generateContent/async"}}
	c.Set(string(middleware.ContextKeyAPIKey), key)
	subject := middleware.AuthSubject{UserID: 7, Concurrency: 8}
	c.Set(string(middleware.ContextKeyUser), subject)
	ctx := context.WithValue(c.Request.Context(), ctxkey.Group, group)
	c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(ctx, service.PlatformGemini))
	actor := customerTextActor(key, subject)
	prepared := h.prepareGeminiRequest(c, actor, true)
	require.NotNil(t, prepared, w.Body.String())
	h.executeGeminiRequest(c, actor, prepared, &service.GeminiImageTaskResponse{})
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	require.Empty(t, cache.lookups, "independent image tasks must not use content-derived account affinity")
}
