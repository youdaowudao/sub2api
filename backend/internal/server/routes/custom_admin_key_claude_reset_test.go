//go:build unit

package routes

import (
	"context"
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

type claudeResetRouteAccounts struct{ scopedRouteAccounts }

func (s *claudeResetRouteAccounts) AuthorizeStandardAccountIDs(ctx context.Context, ids []int64) error {
	for _, id := range ids {
		a, err := s.GetAccount(ctx, id)
		if err != nil {
			return err
		}
		if err := service.StandardAccountAccess(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// 走真实路由与鉴权：查询需显式授权，兑换即使持有查询权限也一律拒绝。
func TestScopedAdminClaudeResetRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, permission, method, path string
		standard                       bool
		want                           int
	}{
		{"未授权查询", "accounts.usage.read", "GET", "/accounts/1/claude/reset-credits", false, 403},
		// 未装配查询服务时返回 503，说明请求已通过鉴权与账户范围校验。
		{"已授权查询", "claude.resets.read", "GET", "/accounts/1/claude/reset-credits", false, 503},
		{"完整账户权限查询", adminaccess.AccountFullPermission, "GET", "/accounts/1/claude/reset-credits", true, 503},
		{"完整账户权限越界", adminaccess.AccountFullPermission, "GET", "/accounts/3/claude/reset-credits", true, 404},
		{"查询权限不能兑换", "claude.resets.read", "POST", "/accounts/1/claude/reset-credits/redeem", false, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(nil, nil)
			settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
			policy := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{tc.permission}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}}}}
			key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "重置查询", Enabled: true, Policy: policy, ConfirmAccountFullAccess: tc.standard}, 9)
			require.NoError(t, err)
			auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
			admin := &claudeResetRouteAccounts{scopedRouteAccounts{t: t}}
			accounts := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			pass := func(c *gin.Context) { c.Next() }
			RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: accounts}}, auth, middleware.AuditLogMiddleware(pass), middleware.StepUpAuthMiddleware(pass), nil, nil)
			request := httptest.NewRequest(tc.method, "/api/v1/admin"+tc.path, nil)
			request.Header.Set("x-api-key", key)
			if tc.standard {
				request.Header.Set("X-Admin-Account-Contract", "standard")
			}
			request.Header.Set("Idempotency-Key", "must-not-redeem")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, request)
			require.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
}
