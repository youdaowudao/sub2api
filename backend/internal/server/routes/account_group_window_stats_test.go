//go:build unit && !red_old

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountGroupWindowRouteRepo struct {
	service.UsageLogRepository
	calls int
}

func (r *accountGroupWindowRouteRepo) GetAccountGroupWindowStats(context.Context, time.Time, time.Time) ([]usagestats.AccountGroupStat, error) {
	r.calls++
	return []usagestats.AccountGroupStat{{AccountID: 41, GroupID: 16, GroupName: "fixture", AccountStats: usagestats.AccountStats{Requests: 17}}}, nil
}

func TestAccountGroupWindowStatsAuthorization(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, identity := range []string{"global", "custom-full", "jwt", "limited", "account-full", "user-jwt", "invalid"} {
		t.Run(identity, func(t *testing.T) {
			ctx := context.Background()
			cfg := &config.Config{JWT: config.JWTConfig{Secret: "synthetic-jwt-signing-fixture", ExpireHour: 1}}
			settings := service.NewSettingService(&fullOpsReadSettings{}, cfg)
			settings.SetScopedAdminKeyRepository(&scopedRouteKeys{})
			key := fullOpsTestCredential
			if identity == "custom-full" || identity == "limited" || identity == "account-full" {
				policy := adminaccess.Policy{FullAccess: identity == "custom-full"}
				if !policy.FullAccess {
					permission := "accounts.read"
					if identity == "account-full" {
						permission = adminaccess.AccountFullPermission
					}
					policy.Rules = []adminaccess.Rule{{Permissions: []string{permission}, GroupIDs: []int64{16}, AccountTypes: []string{"apikey"}}}
				}
				var err error
				key, _, err = settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "account group fixture", Enabled: true, ConfirmFullAccess: policy.FullAccess, Policy: policy}, 9)
				require.NoError(t, err)
			}
			if identity == "invalid" {
				key = "invalid-fixture-key"
			}
			users := service.NewUserService(&fullOpsReadUsers{}, nil, nil, nil)
			authService := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
			auth := middleware.NewAdminAuthMiddleware(authService, users, settings, nil)
			accounts := &fullOpsReadAccounts{account: service.Account{ID: 41, GroupIDs: []int64{16}, Type: service.AccountTypeAPIKey}}
			repo := &accountGroupWindowRouteRepo{}
			usage := adminhandler.NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, accounts, nil, nil)
			account := adminhandler.NewAccountHandler(accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account, Usage: usage}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.AbortWithStatus(403) }), nil, nil)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/usage/cache-hit-rate?dimension=account_group&include_window_stats=1&start_time=2026-12-22T02:02:00Z&end_time=2026-12-22T03:02:00Z&timezone=UTC", nil)
			if identity == "jwt" || identity == "user-jwt" {
				id := int64(9)
				if identity == "user-jwt" {
					id = 10
				}
				u, err := users.GetByID(ctx, id)
				require.NoError(t, err)
				token, err := authService.GenerateToken(ctx, u)
				require.NoError(t, err)
				req.Header.Set("Authorization", "Bearer "+token)
			} else {
				req.Header.Set("x-api-key", key)
			}
			if identity == "account-full" {
				req.Header.Set("X-Admin-Account-Contract", "standard")
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			switch identity {
			case "global", "custom-full", "jwt":
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), `"account_id":41`)
				require.Contains(t, w.Body.String(), `"group_id":16`)
				require.Contains(t, w.Body.String(), `"requests":17`)
				require.Equal(t, 1, repo.calls)
			case "invalid":
				require.Equal(t, http.StatusUnauthorized, w.Code)
				require.Zero(t, repo.calls)
			default:
				require.Equal(t, http.StatusForbidden, w.Code)
				require.Zero(t, repo.calls)
			}
		})
	}
}
