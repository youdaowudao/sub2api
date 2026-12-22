package routes

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestCompositeGeminiMiddlewareResolvesInteractionsBodyModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	groupID := int64(77)
	resolver := service.NewCompositeRouteResolver(compositeRouteRepoStub{
		routes: []service.CompositeModelRoute{
			{
				GroupID:        groupID,
				PublicModel:    "nb3-alias",
				TargetPlatform: service.PlatformGemini,
				UpstreamModel:  "gemini-nano-banana-3",
				Enabled:        true,
			},
		},
	})

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("api_key", &service.APIKey{
			ID:      1,
			GroupID: &groupID,
			Group:   &service.Group{ID: groupID, Platform: service.PlatformComposite, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"nb3-alias"}}},
		})
		c.Next()
	})
	router.Use(servermiddleware.GroupModelAllowlist())
	router.Use(compositeGeminiTargetPlatformMiddleware(resolver))
	const body = `{"model":"models/nb3-alias","input":"draw"}`
	router.POST("/v1beta/interactions", func(c *gin.Context) {
		platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context())
		require.True(t, ok)
		require.Equal(t, service.PlatformGemini, platform)
		upstreamModel, ok := service.ResolvedUpstreamModelFromContext(c.Request.Context())
		require.True(t, ok)
		require.Equal(t, "gemini-nano-banana-3", upstreamModel)
		raw, err := io.ReadAll(c.Request.Body)
		require.NoError(t, err)
		require.Equal(t, body, string(raw))
		c.Status(http.StatusNoContent)
	})

	req := httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusNoContent, w.Code)
	denied := httptest.NewRequest(http.MethodPost, "/v1beta/interactions", strings.NewReader(`{"model":"other-model","input":"draw"}`))
	denied.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	router.ServeHTTP(w, denied)
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Contains(t, w.Body.String(), "is not available for this group")
	require.Contains(t, w.Body.String(), "other-model")
}
