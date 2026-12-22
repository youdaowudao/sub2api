//go:build unit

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
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const fullOpsTestCredential = "synthetic-ops-test-credential"

type fullOpsReadSettings struct{ service.SettingRepository }

func (*fullOpsReadSettings) GetValue(_ context.Context, key string) (string, error) {
	if key == service.SettingKeyAdminAPIKey {
		return fullOpsTestCredential, nil
	}
	return "", service.ErrSettingNotFound
}

type fullOpsReadUsers struct{ scopedRouteUsers }

func (*fullOpsReadUsers) GetFirstAdmin(context.Context) (*service.User, error) {
	return &service.User{ID: 9, Role: service.RoleAdmin, Status: service.StatusActive}, nil
}
func (r *fullOpsReadUsers) GetVideoTaskAdmin(ctx context.Context, id *int64, _ bool) (*service.User, bool, error) {
	if id != nil {
		u, err := r.GetByID(ctx, *id)
		return u, false, err
	}
	u, err := r.GetFirstAdmin(ctx)
	return u, false, err
}
func (r *fullOpsReadUsers) GetByID(ctx context.Context, id int64) (*service.User, error) {
	if id == 10 {
		return &service.User{ID: 10, Role: service.RoleUser, Status: service.StatusActive}, nil
	}
	return r.scopedRouteUsers.GetByID(ctx, id)
}

type fullOpsReadAccounts struct {
	service.AdminService
	account service.Account
}

func (s *fullOpsReadAccounts) GetAccount(context.Context, int64) (*service.Account, error) {
	return &s.account, nil
}
func (s *fullOpsReadAccounts) ListAccounts(context.Context, int, int, string, string, string, string, int64, string, string, string, ...int64) ([]service.Account, int64, error) {
	return []service.Account{s.account}, 1, nil
}
func (s *fullOpsReadAccounts) ListAccountsByWindowMetric(context.Context, pagination.PaginationParams, string, string, string, string, int64, string, int64, time.Time, time.Time, bool) (service.AccountMetricSortResult, error) {
	return service.AccountMetricSortResult{Accounts: []service.Account{s.account}, Total: 1, WindowStats: fullOpsReadStats()}, nil
}
func (*fullOpsReadAccounts) GetAccountAdminWindowStats(context.Context, []int64, time.Time, time.Time, int64) (map[int64]service.AccountAdminWindowStats, error) {
	return fullOpsReadStats(), nil
}
func (*fullOpsReadAccounts) GetAccountAdminWindowErrors(context.Context, []int64, time.Time, time.Time, int64) (map[int64]int64, error) {
	return map[int64]int64{41: 1}, nil
}
func (*fullOpsReadAccounts) ListScheduleIndicators(_ context.Context, _ []int64, restricted bool) (map[int64]bool, error) {
	return map[int64]bool{41: !restricted}, nil
}
func fullOpsReadStats() map[int64]service.AccountAdminWindowStats {
	rate := 42.5
	return map[int64]service.AccountAdminWindowStats{41: {WindowStats: service.WindowStats{Requests: 17, UserCost: 3}, CacheHitRate: &rate}}
}

type fullOpsReadUsage struct{ service.UsageLogRepository }

func (*fullOpsReadUsage) GetGroupStatsWithUsageFilters(context.Context, time.Time, time.Time, usagestats.UsageLogFilters) ([]usagestats.GroupStat, error) {
	return []usagestats.GroupStat{{GroupID: 16, Requests: 17}}, nil
}

type fullOpsReadVideos struct{ service.VideoRelayRepository }

func (*fullOpsReadVideos) ListAdmin(_ context.Context, filter service.VideoRelayAdminFilter, _, _ int) ([]service.VideoRelayAdminRow, int64, error) {
	rows := []service.VideoRelayAdminRow{{TaskID: "pending-task"}}
	if filter.SendState != "pending" {
		rows = append(rows, service.VideoRelayAdminRow{TaskID: "sent-task"})
	}
	return rows, int64(len(rows)), nil
}

func TestFullAdminKeyObservabilityRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, identity := range []string{"global", "custom-full", "jwt", "limited", "invalid", "user-jwt"} {
		t.Run(identity, func(t *testing.T) {
			cfg := &config.Config{JWT: config.JWTConfig{Secret: "synthetic-jwt-signing-fixture", ExpireHour: 1}}
			settings := service.NewSettingService(&fullOpsReadSettings{}, cfg)
			keys := &scopedRouteKeys{}
			settings.SetScopedAdminKeyRepository(keys)
			key := fullOpsTestCredential
			if identity == "custom-full" || identity == "limited" {
				policy := adminaccess.Policy{FullAccess: identity == "custom-full"}
				if identity == "limited" {
					policy.Rules = []adminaccess.Rule{{Permissions: []string{"accounts.read"}, GroupIDs: []int64{16}, AccountTypes: []string{"apikey"}}}
				}
				var err error
				key, _, err = settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "ops fixture", Enabled: true, ConfirmFullAccess: policy.FullAccess, Policy: policy}, 9)
				require.NoError(t, err)
			}
			if identity == "invalid" {
				key = "invalid-fixture-key"
			}
			users := service.NewUserService(&fullOpsReadUsers{}, nil, nil, nil)
			authService := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
			auth := middleware.NewAdminAuthMiddleware(authService, users, settings, nil)
			token := ""
			if identity == "jwt" || identity == "user-jwt" {
				id := int64(9)
				if identity == "user-jwt" {
					id = 10
				}
				u, err := users.GetByID(context.Background(), id)
				require.NoError(t, err)
				token, err = authService.GenerateToken(context.Background(), u)
				require.NoError(t, err)
			}
			accounts := &fullOpsReadAccounts{account: service.Account{ID: 41, Name: "fixture account", Platform: service.PlatformGemini, Type: service.AccountTypeAPIKey, GroupIDs: []int64{16}, Credentials: map[string]any{"api_key": fullOpsTestCredential, "model_mapping": map[string]any{"gemini-good": "gemini-good"}}, Extra: map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"paused": map[string]any{"gemini-good": map[string]any{"reason": "fixture-private-reason"}}}}}}
			concurrency := service.NewConcurrencyService(nil)
			group := int64(16)
			ctx := service.WithRunningTracker(context.Background(), concurrency.RunningTracker())
			ctx = service.BindRunningRequest(ctx, &service.APIKey{ID: 23, Name: "fixture consumer key", UserID: 34, GroupID: &group, Key: fullOpsTestCredential}, "gemini-good", service.RunningRequest)
			ctx = service.WithRunningAccount(ctx, &accounts.account)
			slot, err := concurrency.AcquireAccountSlot(ctx, 41, 0)
			require.NoError(t, err)
			defer slot.ReleaseFunc()
			ops := service.NewOpsService(nil, nil, nil, nil, nil, concurrency, nil, nil, nil, nil, nil)
			account := adminhandler.NewAccountHandler(accounts, nil, nil, nil, nil, nil, nil, nil, nil, concurrency, nil, nil, nil, nil)
			usage := adminhandler.NewUsageHandler(service.NewUsageService(&fullOpsReadUsage{}, nil, nil, nil), nil, accounts, nil, ops)
			r := gin.New()
			RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account, Usage: usage, Ops: adminhandler.NewOpsHandler(ops), VideoTask: adminhandler.NewVideoTaskHandler(&fullOpsReadVideos{}, nil, nil)}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.AbortWithStatus(403) }), nil, nil)
			get := func(path string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/admin"+path, nil)
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				} else {
					req.Header.Set("x-api-key", key)
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				return w
			}
			const window = "include_window_stats=1&start_time=2026-12-22T02:02:00Z&end_time=2026-12-22T03:02:00Z&timezone=UTC"
			if identity == "limited" || identity == "invalid" || identity == "user-jwt" {
				status := http.StatusForbidden
				if identity == "invalid" {
					status = http.StatusUnauthorized
				}
				for _, path := range []string{"/accounts?sort_by=today_user_cost&" + window, "/usage/running", "/usage/cache-hit-rate?dimension=account&account_ids=41&" + window} {
					require.Equal(t, status, get(path).Code, path)
				}
				return
			}
			for _, tc := range []struct {
				path     string
				contains []string
			}{
				{"/accounts?sort_by=today_user_cost&" + window, []string{`"window_stats"`, `"requests":17`, `"user_cost":3`, `"stats_window"`}},
				{"/accounts?sort_by=cache_hit_rate&" + window, []string{`"window_stats"`, `"cache_hit_rate":42.5`}},
				{"/usage/cache-hit-rate?dimension=account&account_ids=41&" + window, []string{`"41"`, `"requests":17`}},
				{"/usage/cache-hit-rate?dimension=group&" + window, []string{`"group_id":16`, `"requests":17`}},
				{"/accounts?group=16&lite=1&include_running=1&include_avoidance=1", []string{`"running_available":true`, `"group_running_count":1`, `"running_summary"`, `"whitelist_count":1`, `"scheduled_test_enabled":true`, `"saved_whitelist_testable_count":1`}},
				{"/accounts/41", []string{`"saved_whitelist_testable_count":1`}},
				{"/usage/running?account_id=41&group_id=16&api_key_id=23", []string{`"total":1`, `"api_key_id":23`, `"api_key_name":"fixture consumer key"`, `"requested_model":"gemini-good"`}},
				{"/video-tasks?send_state=pending", []string{`"total":1`, `"task_id":"pending-task"`}},
			} {
				t.Run(tc.path, func(t *testing.T) {
					w := get(tc.path)
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					for _, field := range tc.contains {
						require.Contains(t, w.Body.String(), field)
					}
					require.NotContains(t, w.Body.String(), fullOpsTestCredential)
					if identity != "jwt" {
						require.NotContains(t, w.Body.String(), "fixture-private-reason")
					}
				})
			}
			require.Equal(t, http.StatusBadRequest, get("/video-tasks?send_state=other").Code)
			require.Equal(t, http.StatusBadRequest, get("/usage/running?account_id=-1").Code)
			require.Equal(t, http.StatusBadRequest, get("/usage/cache-hit-rate?dimension=group&group_id=16&"+window).Code)
		})
	}
}
