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

func TestAdminGroupProbeUsesRealCompositeAllowlistAndRouteResolution(t *testing.T) {
	gin.SetMode(gin.TestMode)
	group := &service.Group{ID: 1, Platform: service.PlatformComposite, ModelAllowlist: service.GroupModelAllowlist{Enabled: true, Models: []string{"public-alias"}}}
	resolver := service.NewCompositeRouteResolver(compositeRouteRepoStub{routes: []service.CompositeModelRoute{{
		ID: 1, GroupID: group.ID, PublicModel: "public-alias", MatchType: service.CompositeRouteMatchExact, TargetPlatform: service.PlatformOpenAI,
		UpstreamModel: "gpt-5", Endpoint: service.CompositeRouteEndpointChatCompletions, Enabled: true,
	}}})
	for _, admin := range []bool{false, true} {
		engine := gin.New()
		if admin {
			engine.Use(servermiddleware.GroupModelAllowlistForGroup(group))
			engine.Use(compositeTargetPlatformMiddlewareForGroup(resolver, group))
		} else {
			engine.Use(func(c *gin.Context) {
				c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{ID: 10, GroupID: &group.ID, Group: group})
				c.Next()
			})
			engine.Use(servermiddleware.GroupModelAllowlist())
			engine.Use(compositeTargetPlatformMiddleware(resolver))
		}
		calls := 0
		engine.POST("/v1/chat/completions", func(c *gin.Context) {
			calls++
			platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context())
			require.True(t, ok)
			require.Equal(t, service.PlatformOpenAI, platform)
			public, ok := service.RequestedPublicModelFromContext(c.Request.Context())
			require.True(t, ok)
			require.Equal(t, "public-alias", public)
			body, err := io.ReadAll(c.Request.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"gpt-5","messages":[]}`, string(body))
			c.Status(http.StatusNoContent)
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"public-alias","messages":[]}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, http.StatusNoContent, w.Code)
		req = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-5","messages":[]}`))
		req.Header.Set("Content-Type", "application/json")
		w = httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		require.Equal(t, http.StatusNotFound, w.Code)
		require.Equal(t, 1, calls, "the public model allowlist is checked before upstream alias rewrite")
	}
}
