//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLocalImageHandoffRejectsBothActualAsyncRoutesBeforeDispatch(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	t.Setenv("SUB2API_SKIP_STARTUP_SLOT_CLEANUP", "1")
	t.Setenv("SUB2API_PREDECESSOR_NOTICE", "1")
	h, store, _, _ := newLocalAsyncFixture(t, 1<<20)
	var dispatches atomic.Int32
	h.execute = func(string, *gin.Context) { dispatches.Add(1) }
	router := localAsyncRouter(h)
	gateway := &GatewayHandler{}
	router.POST("/v1beta/models/*modelAction", func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyAPIKey), &service.APIKey{
			ID: 9, UserID: 7, Group: &service.Group{ID: 3, Platform: service.PlatformComposite, AllowImageGeneration: true},
		})
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 7})
		c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformGemini))
		h.SubmitGemini(c, gateway, "https://app.example.test")
	})
	openAI := submitLocalAsync(router, context.Background())
	require.Equal(t, http.StatusServiceUnavailable, openAI.Code, openAI.Body.String())
	require.Contains(t, openAI.Body.String(), "IMAGE_TASK_HANDOVER")
	req := httptest.NewRequest(http.MethodPost, "/v1beta/models/nano-banana-3:generateContent/async", strings.NewReader(`{"generationConfig":{"responseModalities":["IMAGE"]}}`))
	req.Header.Set("Content-Type", "application/json")
	gemini := httptest.NewRecorder()
	router.ServeHTTP(gemini, req)
	require.Equal(t, http.StatusServiceUnavailable, gemini.Code, gemini.Body.String())
	require.Contains(t, gemini.Body.String(), "IMAGE_TASK_HANDOVER")
	require.Zero(t, dispatches.Load())
	store.mu.RLock()
	defer store.mu.RUnlock()
	require.Empty(t, store.tasks, "neither entry may create a billable task before handoff")
}
