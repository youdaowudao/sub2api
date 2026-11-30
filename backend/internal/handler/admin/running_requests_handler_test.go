//go:build unit && !red_old

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRunningRequestsAdminDetailIsJWTOnlyAndIndependentOfOpsSwitch(t *testing.T) {
	concurrency := service.NewConcurrencyService(nil)
	group, otherGroup := int64(12), int64(13)
	for _, gid := range []*int64{&group, &group, &otherGroup, nil} {
		key := &service.APIKey{ID: 23, Name: "Fixture key", UserID: 34, GroupID: gid, Key: "synthetic-key-not-for-response"}
		ctx := service.WithRunningTracker(context.Background(), concurrency.RunningTracker())
		ctx = service.BindRunningRequest(ctx, key, "public-model", service.RunningRequest)
		ctx = service.WithRunningAccount(ctx, &service.Account{ID: 45, Name: "Fixture account", Platform: service.PlatformOpenAI})
		slot, err := concurrency.AcquireAccountSlot(ctx, 45, 0)
		require.NoError(t, err)
		defer slot.ReleaseFunc()
		service.ObserveRunningUpstreamModel(ctx, "mapped-model")
	}
	cfg := &config.Config{} // Ops is disabled, but usage running remains available.
	ops := service.NewOpsService(nil, nil, cfg, nil, nil, concurrency, nil, nil, nil, nil, nil)
	h := NewOpsHandler(ops)
	call := func(authMethod, query string, principal *adminaccess.Principal) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/usage/running"+query, nil)
		if principal != nil {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
		}
		c.Set("auth_method", authMethod)
		h.ListRunningRequests(c)
		return rec
	}
	for _, auth := range []string{"", "admin_api_key", "custom_admin_api_key"} {
		require.Equal(t, http.StatusForbidden, call(auth, "", nil).Code)
	}
	require.Equal(t, http.StatusForbidden, call("jwt", "", &adminaccess.Principal{}).Code)
	require.Equal(t, http.StatusBadRequest, call("jwt", "?group_id=-1", nil).Code)
	rec := call("jwt", "?group_id=12&account_id=45&user_id=34&api_key_id=23&platform=openai&model=public-model&q=%23%32%33&page=2&page_size=1", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "synthetic-key-not-for-response")
	var response struct {
		Data struct {
			Items     []service.RunningRequestRow `json:"items"`
			Total     int                         `json:"total"`
			Page      int                         `json:"page"`
			Available bool                        `json:"available"`
			Summary   struct {
				RunningCount int `json:"running_count"`
				UserCount    int `json:"user_count"`
			} `json:"summary"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.True(t, response.Data.Available)
	require.Len(t, response.Data.Items, 1)
	require.Equal(t, 2, response.Data.Page)
	require.Equal(t, 2, response.Data.Total)
	require.Equal(t, 2, response.Data.Summary.RunningCount)
	require.Equal(t, 1, response.Data.Summary.UserCount)
	require.EqualValues(t, 12, *response.Data.Items[0].GroupID)
	require.Equal(t, "mapped-model", response.Data.Items[0].UpstreamModel)
}

func TestRunningRequestsUnavailableIsNotZero(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/usage/running", nil)
	c.Set("auth_method", "jwt")
	NewOpsHandler(nil).ListRunningRequests(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, false, body.Data["available"])
	require.Nil(t, body.Data["total"])
	require.Nil(t, body.Data["summary"])
}

func TestRunningRequestsAccountListOptInGroupTotalAndStableETag(t *testing.T) {
	concurrency := service.NewConcurrencyService(nil)
	groupID, other := int64(77), int64(88)
	adminSvc := newStubAdminService()
	adminSvc.accounts = []service.Account{{ID: 501, Name: "shared", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 4, GroupIDs: []int64{groupID, other}}}
	handler := NewAccountHandler(adminSvc, nil, nil, nil, nil, nil, nil, nil, nil, concurrency, nil, nil, nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("auth_method", c.GetHeader("X-Fixture-Auth")); c.Next() })
	router.GET("/api/v1/admin/accounts", handler.List)
	start := func(gid int64, account int64, model string) func() {
		ctx := service.WithRunningTracker(context.Background(), concurrency.RunningTracker())
		ctx = service.BindRunningRequest(ctx, &service.APIKey{ID: 2, UserID: 3, GroupID: &gid}, model, service.RunningRequest)
		ctx = service.WithRunningAccount(ctx, &service.Account{ID: account, Platform: service.PlatformOpenAI})
		slot, err := concurrency.AcquireAccountSlot(ctx, account, 0)
		require.NoError(t, err)
		t.Cleanup(slot.ReleaseFunc)
		return slot.ReleaseFunc
	}
	release := start(groupID, 501, "model-a")
	start(groupID, 999, "not-listed")
	start(other, 501, "other-group")
	call := func(auth, query, etag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts?page=1&page_size=20&group=77"+query, nil)
		req.Header.Set("X-Fixture-Auth", auth)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, lite := range []string{"", "&lite=1"} {
		for _, tc := range []struct{ auth, query string }{{"jwt", lite}, {"admin_api_key", lite + "&include_running=1"}} {
			rec := call(tc.auth, tc.query, "")
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "running_summary")
			require.NotContains(t, rec.Body.String(), "group_running_count")
		}
		rec := call("jwt", lite+"&include_running=1", "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			Data struct {
				Items []struct {
					Summary service.RunningAccountSummary `json:"running_summary"`
				} `json:"items"`
				Count     int  `json:"group_running_count"`
				Available bool `json:"running_available"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.True(t, body.Data.Available)
		require.Equal(t, 2, body.Data.Count, "whole group includes the running account no longer in this list")
		require.Len(t, body.Data.Items, 1)
		require.Equal(t, 1, body.Data.Items[0].Summary.Count)
		require.Equal(t, "model-a", body.Data.Items[0].Summary.Models[0].Model)
		require.Equal(t, http.StatusNotModified, call("jwt", lite+"&include_running=1", rec.Header().Get("ETag")).Code)
	}
	previous := call("jwt", "&lite=1&include_running=1", "")
	release()
	start(groupID, 501, "model-b")
	changed := call("jwt", "&lite=1&include_running=1", previous.Header().Get("ETag"))
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.Contains(t, changed.Body.String(), "model-b")
	require.NotEqual(t, previous.Header().Get("ETag"), changed.Header().Get("ETag"))
}

type runningAdminUserRepo struct {
	service.UserRepository
	user           *service.User
	reads, avatars int
}

func (r *runningAdminUserRepo) GetByID(_ context.Context, id int64) (*service.User, error) {
	r.reads++
	if id != r.user.ID {
		return nil, service.ErrUserNotFound
	}
	v := *r.user
	return &v, nil
}
func (r *runningAdminUserRepo) GetUserAvatar(context.Context, int64) (*service.UserAvatar, error) {
	r.avatars++
	return nil, nil
}

type runningAdminSettingsRepo struct {
	service.SettingRepository
	values map[string]string
	reads  map[string]int
	writes int
}

func (r *runningAdminSettingsRepo) GetValue(_ context.Context, key string) (string, error) {
	r.reads[key]++
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}
func (r *runningAdminSettingsRepo) Set(_ context.Context, key, value string) error {
	r.writes++
	r.values[key] = value
	return nil
}

func TestRunningRequestsActualAdminMiddlewareReadBudget(t *testing.T) {
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "synthetic-fixture-key", ExpireHour: 1}}
	user := &service.User{ID: 12, Email: "fixture@example.invalid", Role: service.RoleAdmin, Status: service.StatusActive, TokenVersion: 1}
	users := &runningAdminUserRepo{user: user}
	adminSettings := &runningAdminSettingsRepo{values: map[string]string{}, reads: map[string]int{}}
	settings := service.NewSettingService(adminSettings, cfg)
	_, err := settings.AcceptAdminCompliance(context.Background(), service.AdminComplianceAcceptInput{AdminUserID: user.ID, Phrase: service.AdminComplianceAckPhraseEN, Language: "en"})
	require.NoError(t, err)
	adminSettings.reads = map[string]int{}
	adminSettings.writes = 0
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	token, err := auth.GenerateToken(context.Background(), user)
	require.NoError(t, err)
	userService := service.NewUserService(users, nil, nil, nil)
	concurrency := service.NewConcurrencyService(nil)
	ops := service.NewOpsService(nil, nil, nil, nil, nil, concurrency, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(gin.HandlerFunc(middleware.NewAdminAuthMiddleware(auth, userService, settings, nil)))
	router.Use(middleware.NewPanelRateLimiter(nil, settings).Global())
	router.Use(gin.HandlerFunc(middleware.NewAuditLogMiddleware(nil)))
	router.Use(middleware.AdminComplianceGuard(settings))
	router.Use((&AccountHandler{}).ScopedAdminKeyAccounts)
	router.GET("/api/v1/admin/usage/running", NewOpsHandler(ops).ListRunningRequests)
	for i := 1; i <= 2; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/usage/running", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, i, users.reads)
		require.Equal(t, i, users.avatars)
		require.Equal(t, i, adminSettings.reads[service.SettingKeySessionBindingEnabled])
		require.Equal(t, 1, adminSettings.reads[service.SettingKeyPanelRateLimitSettings], "shared config read occurs once, not once per refresh")
		total := 0
		for _, n := range adminSettings.reads {
			total += n
		}
		require.Equal(t, 2*i+1, total, "one compliance read and session setting read per request, one shared cold limit setting read")
		require.Zero(t, adminSettings.writes)
	}
}
