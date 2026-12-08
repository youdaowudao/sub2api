//go:build unit

package routes

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type standardAccountRouteRepo struct {
	service.AdminAccountRepository
	accounts map[int64]*service.Account
	reads    []int64
	updated  []int64
	deleted  []int64
}

func (r *standardAccountRouteRepo) GetByID(ctx context.Context, id int64) (*service.Account, error) {
	r.reads = append(r.reads, id)
	recordStandardAccountRouteQuotes(ctx)
	if a := r.accounts[id]; a != nil {
		copy := *a
		return &copy, nil
	}
	return nil, service.ErrAccountNotFound
}

func (r *standardAccountRouteRepo) ListWithFilters(ctx context.Context, _ pagination.PaginationParams, _, _, _, _ string, _ int64, _ string, _ ...int64) ([]service.Account, *pagination.PaginationResult, error) {
	recordStandardAccountRouteQuotes(ctx)
	return []service.Account{*r.accounts[1]}, &pagination.PaginationResult{Total: 1}, nil
}

func recordStandardAccountRouteQuotes(ctx context.Context) {
	if state := service.VideoRelayComparisonFromContext(ctx); state != nil {
		state.Groups[7] = service.VideoRelayQuoteGroup{ID: 7, Name: "granted-price-group", Platform: service.PlatformOpenAI}
		state.Groups[9] = service.VideoRelayQuoteGroup{ID: 9, Name: "outside-price-group", Platform: service.PlatformOpenAI}
	}
}

func (r *standardAccountRouteRepo) AccountAccessResources(_ context.Context, ids []int64) ([]adminaccess.Account, error) {
	var resources []adminaccess.Account
	for _, id := range ids {
		if a := r.accounts[id]; a != nil {
			resources = append(resources, adminaccess.Account{ID: a.ID, GroupIDs: a.GroupIDs, Type: a.Type, Platform: a.Platform})
		}
	}
	return resources, nil
}

func (r *standardAccountRouteRepo) GetByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	accounts := make([]*service.Account, 0, len(ids))
	for _, id := range ids {
		if r.accounts[id] != nil {
			accounts = append(accounts, r.accounts[id])
		}
	}
	return accounts, nil
}

func (*standardAccountRouteRepo) ListShadowsByParent(context.Context, int64) ([]*service.Account, error) {
	return nil, nil
}

func (r *standardAccountRouteRepo) UpdateWithAccountBillingSettings(_ context.Context, a *service.Account, _ service.AccountBillingSettingsUpdate) error {
	r.updated = append(r.updated, a.ID)
	r.accounts[a.ID] = a
	return nil
}

func (r *standardAccountRouteRepo) Delete(_ context.Context, id int64) error {
	r.deleted = append(r.deleted, id)
	delete(r.accounts, id)
	return nil
}

func setupStandardAccountScopeRoute(t *testing.T) (*scopedRouteKeys, *standardAccountRouteRepo, func(string, string, string) *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	keys := &scopedRouteKeys{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "fixture", Enabled: true}, 9)
	require.NoError(t, err)
	repo := &standardAccountRouteRepo{accounts: map[int64]*service.Account{
		1: {ID: 1, Name: "shared", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, GroupIDs: []int64{7, 9}},
		2: {ID: 2, Name: "other group", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, GroupIDs: []int64{9}},
		3: {ID: 3, Name: "ungrouped", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey},
		4: {ID: 4, Name: "other type", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, GroupIDs: []int64{7}},
		5: {ID: 5, Name: "other platform", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, GroupIDs: []int64{7}},
	}}
	svc := newAdminServiceForTest(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	tests := service.NewAccountTestService(repo, nil, nil, nil, nil, nil, nil, nil)
	account := adminhandler.NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, tests, nil, nil, nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	r := gin.New()
	RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account}}, auth,
		middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	return keys, repo, func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Account-Contract", "standard")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
}

func TestLegacyAccountFullAccessCannotReadAnotherGroup(t *testing.T) {
	keys, repo, request := setupStandardAccountScopeRoute(t)
	// An existing stored key can still carry the old field after upgrade.
	keys.item.Policy = adminaccess.Policy{AccountFullAccess: true, Rules: []adminaccess.Rule{{GroupIDs: []int64{7}, AccountTypes: []string{service.AccountTypeAPIKey}}}}
	w := request(http.MethodGet, "/accounts/2", "")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Empty(t, repo.reads)
}

func TestAccountFullAccessOrdinaryRoutesHonorGroupScope(t *testing.T) {
	keys, repo, request := setupStandardAccountScopeRoute(t)
	keys.item.Policy = adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{7},
		AccountTypes: []string{service.AccountTypeAPIKey}, Platforms: []string{service.PlatformOpenAI},
	}}}
	for _, path := range []string{"/accounts/1", "/accounts"} {
		w := request(http.MethodGet, path+"?include_video_pricing_comparison=true", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.Contains(t, w.Body.String(), `"group_ids":[7]`)
		require.Contains(t, w.Body.String(), "granted-price-group")
		require.NotContains(t, w.Body.String(), "outside-price-group")
	}
	require.Equal(t, []int64{1}, repo.reads, "detail reuses the existing account read")
	for _, id := range []int64{2, 3, 4, 5} {
		path := fmt.Sprintf("/accounts/%d", id)
		w := request(http.MethodGet, path, "")
		require.Equal(t, http.StatusNotFound, w.Code, path)
		w = request(http.MethodPut, path, `{"name":"denied"}`)
		require.Equal(t, http.StatusNotFound, w.Code, path)
		w = request(http.MethodPost, path+"/test", "")
		require.Equal(t, http.StatusNotFound, w.Code, path)
		w = request(http.MethodDelete, path, "")
		require.Equal(t, http.StatusNotFound, w.Code, path)
	}
	require.Empty(t, repo.updated, "no out-of-scope update may reach the repository")
	w := request(http.MethodPut, "/accounts/1", `{"type":"oauth"}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	w = request(http.MethodPut, "/accounts/1", `{"name":"edited shared account"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []int64{1}, repo.updated)
	require.Equal(t, "edited shared account", repo.accounts[1].Name)
	w = request(http.MethodPost, "/accounts/batch-delete", `{"account_ids":[1,2]}`)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.Empty(t, repo.deleted, "no out-of-scope delete may reach the repository")
	w = request(http.MethodDelete, "/accounts/1", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, []int64{1}, repo.deleted, "the ordinary delete includes a shared account in scope")
}
