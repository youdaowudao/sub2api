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

type claudeResetRouteAccounts struct {
	service.AdminService
	accounts map[int64]*service.Account
}

func (r *claudeResetRouteAccounts) GetAccount(_ context.Context, id int64) (*service.Account, error) {
	return r.accounts[id], nil
}

type claudeResetRouteRepo struct {
	service.AccountRepository
	admin *claudeResetRouteAccounts
}

func (r claudeResetRouteRepo) GetByID(ctx context.Context, id int64) (*service.Account, error) {
	return r.admin.GetAccount(ctx, id)
}

// 用真实鉴权和查询服务。范围内的合成账户缺少 user:profile，应在获取令牌前返回明确的业务错误。
func TestScopedAdminClaudeResetRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, permission, method, path string
		standard                       bool
		want                           int
	}{
		{"未授权查询", "accounts.usage.read", "GET", "/accounts/1/claude/reset-credits", false, 403},
		{"已授权查询", "claude.resets.read", "GET", "/accounts/1/claude/reset-credits", false, 400},
		{"分组全权可查询", adminaccess.GroupFullPermission, "GET", "/accounts/1/claude/reset-credits", false, 400},
		{"分组全权越界", adminaccess.GroupFullPermission, "GET", "/accounts/3/claude/reset-credits", false, 404},
		{"完整账户权限查询", adminaccess.AccountFullPermission, "GET", "/accounts/1/claude/reset-credits", true, 400},
		{"完整账户权限越界", adminaccess.AccountFullPermission, "GET", "/accounts/3/claude/reset-credits", true, 404},
		{"查询权限不能兑换", "claude.resets.read", "POST", "/accounts/1/claude/reset-credits/redeem", false, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			settings := service.NewSettingService(nil, nil)
			settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
			rule := adminaccess.Rule{Permissions: []string{tc.permission}, GroupIDs: []int64{1}}
			if tc.permission != adminaccess.GroupFullPermission {
				rule.AccountTypes = []string{"oauth"}
			}
			policy := adminaccess.Policy{Rules: []adminaccess.Rule{rule}}
			require.NoError(t, adminaccess.ValidatePolicy(policy))
			key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "重置查询", Enabled: true, Policy: policy, ConfirmAccountFullAccess: tc.standard}, 9)
			require.NoError(t, err)
			auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
			admin := &claudeResetRouteAccounts{accounts: map[int64]*service.Account{
				1: {ID: 1, Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, GroupIDs: []int64{1}},
				3: {ID: 3, Platform: service.PlatformAnthropic, Type: service.AccountTypeOAuth, GroupIDs: []int64{2}},
			}}
			accounts := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			repo := claudeResetRouteRepo{admin: admin}
			accounts.SetClaudeResetCreditService(service.NewClaudeResetCreditService(repo, nil, nil, settings))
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
			require.Equal(t, tc.want, w.Code)
			if tc.want == 400 {
				require.Contains(t, w.Body.String(), "CLAUDE_RESET_PROFILE_SCOPE_REQUIRED")
			}
		})
	}
}
