//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminVideoTasksUsesReadOnlyFullAdminRoute(t *testing.T) {
	router := gin.New()
	next := func(c *gin.Context) { c.Next() }
	RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{}},
		middleware.AdminAuthMiddleware(next), middleware.AuditLogMiddleware(next),
		middleware.StepUpAuthMiddleware(next), nil, nil)
	const path = "/api/v1/admin/video-tasks"
	var methods []string
	for _, route := range router.Routes() {
		if route.Path == path {
			methods = append(methods, route.Method)
		}
	}
	require.Equal(t, []string{http.MethodGet}, methods)
	require.True(t, adminaccess.RouteAllowed(adminaccess.Policy{FullAccess: true}, http.MethodGet, path))
	require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{}, http.MethodGet, path))
	require.False(t, adminaccess.RouteAllowed(adminaccess.Policy{GlobalPermissions: []string{"usage.read"}}, http.MethodGet, path))
}

func TestFutureOperationsInheritRegisteredDomain(t *testing.T) {
	policy := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"groups.full"}, GroupIDs: []int64{8}}}, GlobalPermissions: []string{"video.full"}}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "test", Enabled: true, Policy: policy}, 9)
	require.NoError(t, err)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	r := gin.New()
	base := r.Group("/api/v1/admin", gin.HandlerFunc(auth))
	done := func(c *gin.Context) { c.Status(204) }
	operations(base, adminaccess.GroupResource).PUT("/groups/:id/future", done)
	operations(base, adminaccess.VideoGlobal).PUT("/video-future", done)
	base.PUT("/other", done)
	for path, want := range map[string]int{"/groups/8/future": 204, "/groups/9/future": 403, "/video-future": 204, "/other": 403} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("PUT", "/api/v1/admin"+path, nil)
		req.Header.Set("x-api-key", key)
		r.ServeHTTP(w, req)
		require.Equal(t, want, w.Code, path)
	}
}
