//go:build unit && !red_old

package routes

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountFullAccessWriteService struct {
	accountFullAccessRoutesService
	created   *service.CreateAccountInput
	updated   *service.UpdateAccountInput
	bulk      *service.BulkUpdateAccountsInput
	deleted   int64
	listCalls int
}

func (s *accountFullAccessWriteService) ListAccounts(ctx context.Context, _, _ int, _, _, _, _ string, _ int64, _, _, _ string, _ ...int64) ([]service.Account, int64, error) {
	s.listCalls++
	return []service.Account{{ID: 558, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}}, 1, nil
}

func (s *accountFullAccessWriteService) CreateAccount(ctx context.Context, in *service.CreateAccountInput) (*service.Account, error) {
	require.Nil(s.t, adminaccess.AccountRestrictedFromContext(ctx))
	s.created = in
	return &service.Account{ID: 559, Name: in.Name, Platform: in.Platform, Type: in.Type, GroupIDs: in.GroupIDs}, nil
}
func (*accountFullAccessWriteService) ForceOpenAIPrivacy(context.Context, *service.Account) string {
	return ""
}
func (*accountFullAccessWriteService) ForceAntigravityPrivacy(context.Context, *service.Account) string {
	return ""
}
func (s *accountFullAccessWriteService) UpdateAccount(ctx context.Context, id int64, in *service.UpdateAccountInput) (*service.Account, error) {
	require.Nil(s.t, adminaccess.AccountRestrictedFromContext(ctx))
	s.updated = in
	return &service.Account{ID: id, Name: in.Name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: in.Credentials}, nil
}
func (s *accountFullAccessWriteService) BulkUpdateAccounts(ctx context.Context, in *service.BulkUpdateAccountsInput) (*service.BulkUpdateAccountsResult, error) {
	require.Nil(s.t, adminaccess.AccountRestrictedFromContext(ctx))
	s.bulk = in
	return &service.BulkUpdateAccountsResult{Success: 1}, nil
}
func (s *accountFullAccessWriteService) DeleteAccount(ctx context.Context, id int64) error {
	require.Nil(s.t, adminaccess.AccountRestrictedFromContext(ctx))
	s.deleted = id
	return nil
}

func (s *accountFullAccessWriteService) AuthorizeStandardAccountIDs(_ context.Context, ids []int64) error {
	for _, id := range ids {
		if id != 558 {
			return service.ErrAccountNotFound
		}
	}
	return nil
}

type accountFullAccessConcurrencyCache struct {
	service.ConcurrencyCache
	requests [][]int64
}

func (s *accountFullAccessConcurrencyCache) GetAccountConcurrencyBatch(_ context.Context, ids []int64) (map[int64]int, error) {
	s.requests = append(s.requests, append([]int64(nil), ids...))
	return map[int64]int{558: 2}, nil
}

func TestAccountFullAccessDomainAndStandardWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)
	keys := &scopedRouteKeys{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{
		Name: "fixture", Enabled: true, ConfirmAccountFullAccess: true,
		Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}},
	}, 9)
	require.NoError(t, err)
	svc := &accountFullAccessWriteService{accountFullAccessRoutesService: accountFullAccessRoutesService{scopedRouteAccounts: scopedRouteAccounts{t: t}}}
	cache := &accountFullAccessConcurrencyCache{}
	account := adminhandler.NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, service.NewConcurrencyService(cache), nil, nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	r := gin.New()
	v1 := r.Group("/api/v1")
	RegisterAdminRoutes(v1, &handler.Handlers{Admin: &handler.AdminHandlers{Account: account}}, auth,
		middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.AbortWithStatus(403) }), nil, nil)
	accountRoutes := accountRouteGroup{group: v1.Group("/admin"), common: []gin.HandlerFunc{gin.HandlerFunc(auth)}, account: account}
	accountRoutes.mountByAccountID("GET", "/future-account-action/:id", func(c *gin.Context) {
		require.True(t, adminaccess.AccountFullAccessFromContext(c.Request.Context()))
		require.NotNil(t, adminaccess.RestrictedFromContext(c.Request.Context()))
		require.Equal(t, service.AuditAuthMethodAdminAPIKey, c.GetString("auth_method"))
		c.Status(204)
	})
	for _, path := range []string{"/accounts/future-other-action", "/accounts/future-unchecked-read/:id", "/accounts/future-unchecked-input"} {
		method := "GET"
		if path == "/accounts/future-unchecked-input" {
			method = "POST"
		}
		accountRoutes.mount(method, path, func(c *gin.Context) {
			t.Fatal("a new handler without a resolver must not run")
		}, nil)
	}
	do := func(method, path, body string, standard bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		if standard {
			req.Header.Set("X-Admin-Account-Contract", "standard")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 204, do("GET", "/future-account-action/558", "", true).Code)
	require.Equal(t, 404, do("GET", "/future-account-action/560", "", true).Code)
	require.Equal(t, 403, do("GET", "/accounts/future-other-action", "", true).Code)
	require.Equal(t, 403, do("GET", "/accounts/future-unchecked-read/558", "", true).Code)
	require.Equal(t, 403, do("POST", "/accounts/future-unchecked-input", `{"account_id":558}`, true).Code)
	require.Equal(t, 403, do("GET", "/accounts/future-other-action", "", false).Code)
	w := do("GET", "/accounts/558", "", true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"current_concurrency":2`)
	w = do("GET", "/accounts?group=ungrouped", "", true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 1, svc.reads)
	require.Equal(t, 1, svc.listCalls)
	require.Equal(t, [][]int64{{558}, {558}}, cache.requests)

	for _, body := range []string{
		`{"platform":"openai"}`,
		`{"name":"fixture","platform":"openai","type":"apikey","credentials":{},"proxy_mode":"random"}`,
		`{"name":"fixture","platform":"openai","type":"apikey","credentials":{}} {}`,
	} {
		require.Equal(t, 400, do("POST", "/accounts", body, true).Code)
	}
	require.Nil(t, svc.created)
	w = do("POST", "/accounts", `{"name":"fixture","platform":"openai","type":"apikey","credentials":{"base_url":"https://fixture.test","api_key":"synthetic"},"group_ids":[7]}`, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, []int64{7}, svc.created.GroupIDs)
	w = do("PUT", "/accounts/558", `{"name":"updated","credentials":{"base_url":"https://fixture.test","openai_capabilities":["media_multi_endpoint","videos","chat_completions"],"openai_videos":{"resolutions":["480p"],"min_seconds":5,"max_seconds":40,"default_seconds":5}},"group_ids":[8]}`, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.True(t, svc.updated.OrdinaryVideoForm)
	require.Equal(t, []int64{8}, *svc.updated.GroupIDs)
	require.Contains(t, svc.updated.Credentials, "openai_videos")
	require.Contains(t, svc.updated.Credentials, "openai_capabilities")
	w = do("POST", "/accounts/bulk-update", `{"account_ids":[558],"priority":8}`, true)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 8, *svc.bulk.Priority)
	require.Equal(t, 200, do("DELETE", "/accounts/558", "", true).Code)
	require.Equal(t, int64(558), svc.deleted)

	keys.item.Enabled = false
	require.Equal(t, 401, do("GET", "/accounts/558", "", true).Code)
	keys.item.Enabled = true
	keys.item.Policy.Rules = nil
	require.Equal(t, 403, do("GET", "/future-account-action/558", "", true).Code)
	require.Equal(t, 403, do("GET", "/accounts/558", "", true).Code)
}

func TestAccountFullAccessRouteRegistrationHasExplicitDomain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	auth := middleware.AdminAuthMiddleware(func(c *gin.Context) {
		if adminaccess.IsAccountDomain(c.Request.Context()) {
			c.Header("Test-Account-Domain", "yes")
		}
		c.AbortWithStatus(204)
	})
	RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{}}, auth,
		middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	for _, want := range []struct {
		method, path string
		account      bool
	}{
		{"GET", "/accounts", true}, {"POST", "/accounts/1/test", true},
		{"GET", "/accounts/1/scheduled-test-plans", true}, {"POST", "/scheduled-test-plans", true},
		{"GET", "/accounts/1/whitelist-test-run", true}, {"POST", "/accounts/1/whitelist-test-run", true}, {"POST", "/accounts/1/whitelist-test-run/cancel", true},
		{"POST", "/openai/accounts/1/referrals/invite", true}, {"GET", "/openai/accounts/1/quota", true},
		{"POST", "/gemini/oauth/auth-url", true}, {"POST", "/antigravity/oauth/refresh-token", true},
		{"POST", "/grok/accounts/1/refresh", true}, {"GET", "/cn-providers/accounts/1/balance", true},
		{"GET", "/grok/runtime-sanity", false}, {"GET", "/accounts/data", false}, {"POST", "/accounts/data", false},
		{"PUT", "/accounts/upstream-billing-probe/settings", false}, {"GET", "/accounts/ollama-cloud-usage/settings", false},
		{"PUT", "/accounts/opencode-go-usage/settings", false}, {"GET", "/groups", false},
		{"GET", "/proxies", false}, {"GET", "/settings", false}, {"GET", "/users", false},
		{"GET", "/video-tasks", true}, {"GET", "/settings/admin-api-keys", false},
		{"PATCH", "/accounts/1/video-settings", true}, {"GET", "/usage/running", true}, {"GET", "/usage/cache-hit-rate", true},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(want.method, "/api/v1/admin"+want.path, nil))
		require.Equal(t, 204, w.Code, want.path)
		require.Equal(t, want.account, w.Header().Get("Test-Account-Domain") == "yes", want.path)
	}
}
