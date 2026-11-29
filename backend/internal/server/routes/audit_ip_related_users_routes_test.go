package routes

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAuditIPRelatedUsersRouteCoexistsWithAuditRoutes(t *testing.T) {
	r := gin.New()
	registerAuditLogRoutes(r.Group("/api/v1/admin"), &handler.Handlers{Admin: &handler.AdminHandlers{AuditLog: adminhandler.NewAuditLogHandler(nil, nil)}}, nil)
	paths := map[string]bool{}
	for _, info := range r.Routes() {
		if info.Method == http.MethodGet {
			paths[info.Path] = true
		}
	}
	for _, path := range []string{"/api/v1/admin/audit-logs", "/api/v1/admin/audit-logs/:id", "/api/v1/admin/audit-logs/ip-related-users"} {
		require.True(t, paths[path], path)
	}
}
