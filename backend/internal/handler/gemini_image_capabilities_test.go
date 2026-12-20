//go:build unit && !red_old

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGeminiImageCapabilitiesAsyncRejectsBeforeDispatch(t *testing.T) {
	f := newBatch3ResponsesFixture(t)
	f.group.Platform = service.PlatformComposite
	f.group.AllowImageGeneration = true
	f.scheduler.accounts[0].Extra = map[string]any{
		service.AccountExtraGeminiImageCapabilities: map[string]any{
			"nano-banana-3": map[string]any{"svg_image_id": false},
		},
	}
	h, store, _, _ := newLocalAsyncFixture(t, 1<<20)
	key := &service.APIKey{ID: 9, UserID: 7, Group: f.group, GroupID: &f.group.ID, User: &service.User{ID: 7, Balance: 100, Concurrency: 8}}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyAPIKey), key)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7, Concurrency: 8})
		ctx := context.WithValue(c.Request.Context(), ctxkey.Group, f.group)
		c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(ctx, service.PlatformGemini))
		c.Next()
	})
	router.POST("/v1beta/models/*modelAction", func(c *gin.Context) { h.SubmitGemini(c, f.h, "https://api.example.invalid") })
	router.GET("/v1/images/tasks/:task_id", h.Get)
	submit := func(values ...string) *httptest.ResponseRecorder {
		body := `{"contents":[{"role":"user","parts":[{"text":"draw"}]}],"generationConfig":{"responseModalities":["IMAGE"]}}`
		req := httptest.NewRequest(http.MethodPost, "/v1beta/models/nano-banana-3:generateContent/async", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, value := range values {
			req.Header.Add(service.GeminiImageCapabilitiesHeader, value)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	invalid := submit("uppercase_INVALID")
	require.Equal(t, http.StatusBadRequest, invalid.Code, invalid.Body.String())
	require.Contains(t, invalid.Body.String(), service.GeminiImageCapabilitiesHeader)
	store.mu.RLock()
	taskCount := len(store.tasks)
	store.mu.RUnlock()
	require.Zero(t, taskCount)

	accepted := submit("custom_id, svg_image_id", "svg_image_id")
	require.Equal(t, http.StatusAccepted, accepted.Code, accepted.Body.String())
	path := accepted.Header().Get("Location")
	require.NotEmpty(t, path)
	var result gjson.Result
	require.Eventually(t, func() bool {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		result = gjson.Parse(w.Body.String())
		return w.Code == http.StatusOK && result.Get("status").String() == "failed"
	}, time.Second, 5*time.Millisecond)
	require.EqualValues(t, http.StatusServiceUnavailable, result.Get("http_status").Int())
	require.Equal(t, service.GeminiImageCapabilityErrorCode, result.Get("error.type").String())
	require.Contains(t, result.Get("error.message").String(), "No image request was sent")
	require.Contains(t, result.Get("error.message").String(), "svg_image_id")
	require.Empty(t, f.upstream.urls)
}
