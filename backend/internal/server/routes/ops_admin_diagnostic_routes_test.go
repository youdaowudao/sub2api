//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type scopedOpsDiagnosticRepo struct {
	service.OpsRepository
	calls int
}

func (r *scopedOpsDiagnosticRepo) GetAdminErrorLogByID(_ context.Context, id int64) (*service.OpsAdminErrorLogDetail, error) {
	r.calls++
	return &service.OpsAdminErrorLogDetail{
		OpsErrorLogDetail: &service.OpsErrorLogDetail{OpsErrorLog: service.OpsErrorLog{ID: id}},
		AdminDiagnostic:   &service.OpsAdminDiagnostic{Kind: "stream_missing_terminal"},
	}, nil
}

func TestScopedAdminOpsDiagnosticRequiresErrorPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, permission := range []string{"ops.read", "ops.errors.read"} {
		t.Run(permission, func(t *testing.T) {
			settings := service.NewSettingService(nil, nil)
			settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
			key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{
				Name: "diagnostic test", Enabled: true, Policy: adminaccess.Policy{GlobalPermissions: []string{permission}},
			}, 9)
			require.NoError(t, err)
			auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
			repo := &scopedOpsDiagnosticRepo{}
			ops := adminhandler.NewOpsHandler(service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil))
			account := adminhandler.NewAccountHandler(&scopedRouteAccounts{t: t}, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			r := gin.New()
			RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account, Ops: ops}},
				auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
			for _, path := range []string{"/errors/1", "/request-errors/1", "/upstream-errors/1"} {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops"+path, nil)
				req.Header.Set("x-api-key", key)
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				if permission == "ops.errors.read" {
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					require.Contains(t, w.Body.String(), "stream_missing_terminal")
				} else {
					require.Equal(t, http.StatusForbidden, w.Code)
					require.NotContains(t, w.Body.String(), "admin_diagnostic")
				}
			}
			if permission == "ops.errors.read" {
				require.Equal(t, 3, repo.calls)
			} else {
				require.Zero(t, repo.calls)
			}
		})
	}
}
