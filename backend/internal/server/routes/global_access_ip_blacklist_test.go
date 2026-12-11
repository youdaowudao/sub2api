package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGlobalAccessIPBlacklistAdminSettingsRoutes(t *testing.T) {
	r := gin.New()
	group := r.Group("/api/v1/admin")
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{Setting: &admin.SettingHandler{}}}
	registerSettingsRoutes(group, handlers, middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }))
	const path = "/api/v1/admin/settings/global-access-ip-blacklist"
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		req := httptest.NewRequest(method, path, strings.NewReader(`{"ips":[]}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		// Both actual registered handlers fail explicitly when the service is absent.
		require.Equal(t, http.StatusInternalServerError, w.Code, method)
		require.Contains(t, w.Body.String(), "GLOBAL_ACCESS_IP_BLACKLIST_UNAVAILABLE")
	}
}
