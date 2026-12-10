//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestScopedAdminAccountDTORedactsSecretsAndForeignGroups(t *testing.T) {
	p := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.read"}, GroupIDs: []int64{1}, AccountTypes: []string{"oauth"}}}}
	a := &service.Account{ID: 9, Type: "oauth", GroupIDs: []int64{1, 2}, Credentials: map[string]any{"access_token": "TOP_SECRET", "refresh_token": "REFRESH_SECRET", "base_url": "URL_SECRET", "model_mapping": map[string]any{"alias": "target", "invalid": map[string]any{"token": "NESTED_SECRET"}}}, Extra: map[string]any{"private": "EXTRA_SECRET"}}
	body, _ := json.Marshal(scopedAdminAccountDTO(a, p))
	s := string(body)
	if strings.Contains(s, "SECRET") || strings.Contains(s, "extra") {
		t.Fatalf("泄漏敏感字段: %s", s)
	}
	require.Contains(t, s, `"credentials":{"model_mapping":{"alias":"target"}}`)
	if !strings.Contains(s, `"group_ids":[1]`) {
		t.Fatalf("泄漏越权组: %s", s)
	}
}

func TestScopedAdminAccountErrorsAreClassifiedAndRedacted(t *testing.T) {
	for _, code := range []int{400, 403, 404, 409, 502, 503, 500} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		scopedAdminAccountError(c, infraerrors.New(code, "secret", "TOP_SECRET"))
		want := code
		if code == 500 {
			want = 503
		}
		if w.Code != want || strings.Contains(w.Body.String(), "TOP_SECRET") {
			t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	scopedAdminAccountError(c, errors.New("TOP_SECRET"))
	if w.Code != 503 || strings.Contains(w.Body.String(), "TOP_SECRET") {
		t.Fatal(w.Body.String())
	}
}
func TestScopedAdminAccountMiddlewareKeepsJWTAndDeniesUnavailableService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, restricted := range []bool{false, true} {
		r := gin.New()
		h := &AccountHandler{}
		r.Use(func(c *gin.Context) {
			if restricted {
				c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
			}
		})
		r.Use(h.ScopedAdminKeyAccounts)
		r.GET("/api/v1/admin/accounts", func(c *gin.Context) { c.Status(204) })
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts", nil))
		want := 204
		if restricted {
			want = 503
		}
		if w.Code != want {
			t.Fatalf("restricted=%v status=%d", restricted, w.Code)
		}
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts?include_window_stats=1", nil))
		if restricted {
			want = http.StatusForbidden
		}
		if w.Code != want {
			t.Fatalf("restricted=%v window statistics status=%d", restricted, w.Code)
		}
	}
}

// 批量入口必须使用受限服务，不得回落到嵌入的全权 BulkUpdateAccounts。
type scopedBulkAccountService struct {
	service.AdminService
	calls  []int64
	fields map[string]json.RawMessage
}

func (s *scopedBulkAccountService) ScopedAdminList(context.Context, pagination.PaginationParams, string, string, string, string, int64) ([]service.Account, int64, error) {
	panic("不应读取全站账户")
}
func (s *scopedBulkAccountService) ScopedAdminWrite(_ context.Context, id int64, _ string, fields map[string]json.RawMessage, _ func(context.Context, *service.Account) (*service.Account, error)) (*service.Account, error) {
	s.calls = append(s.calls, id)
	s.fields = fields
	switch id {
	case 2:
		return nil, infraerrors.NotFound("SECRET", "TOP_SECRET")
	case 3:
		return nil, infraerrors.Forbidden("SECRET", "TOP_SECRET")
	case 4:
		return nil, errors.New("TOP_SECRET")
	}
	return &service.Account{ID: id}, nil
}

func TestScopedAdminBulkUpdateValidatesTargetsAndRedactsResults(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		body   string
		status int
		ids    []int64
	}{
		{`{"account_ids":[1,2,1,3,4],"credentials":{"model_mapping":{"alias":"target"}}}`, 200, []int64{1, 2, 3, 4}},
		{`null`, 400, nil},
		{`{"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[],"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[1,0],"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[1,-1],"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[1]}`, 400, nil},
		{`{"account_ids":[1],"filters":{},"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[1.5],"credentials":{"model_mapping":{}}}`, 400, nil},
		{`{"account_ids":[` + strings.Repeat("1,", 100) + `1],"credentials":{"model_mapping":{}}}`, 400, nil},
	} {
		t.Run(tc.body, func(t *testing.T) {
			svc := &scopedBulkAccountService{}
			h := &AccountHandler{adminService: svc}
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("POST", "/api/v1/admin/accounts/bulk-update", strings.NewReader(tc.body))
			h.scopedAdminBulkUpdate(c, svc)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.ids, svc.calls)
			require.NotContains(t, w.Body.String(), "SECRET")
			if tc.status == 200 {
				body, err := json.Marshal(svc.fields)
				require.NoError(t, err)
				require.JSONEq(t, `{"credentials":{"model_mapping":{"alias":"target"}}}`, string(body))
				var result struct {
					Data service.BulkUpdateAccountsResult `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, 1, result.Data.Success)
				require.Equal(t, 3, result.Data.Failed)
				require.Equal(t, []int64{1}, result.Data.SuccessIDs)
				require.Equal(t, []int64{2, 3, 4}, result.Data.FailedIDs)
				require.Equal(t, "账户不存在", result.Data.Results[1].Error)
				require.Equal(t, "操作未授权", result.Data.Results[2].Error)
				require.Equal(t, "账户服务暂不可用", result.Data.Results[3].Error)
			}
		})
	}
}

func TestScopedConfigReadDoesNotGrantLegacyIdentityOrUsage(t *testing.T) {
	p := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.config.read", "accounts.identity.read", "accounts.usage.read"}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}}}}
	a := &service.Account{ID: 5, Platform: "openai", Type: "apikey", GroupIDs: []int64{7, 8}, Credentials: map[string]any{
		"api_key": "FAKE_SECRET_MARKER", "access_token": "FAKE_TOKEN_MARKER", "base_url": "https://private.example.invalid",
		"email": "not-visible@example.invalid", "model_mapping": map[string]any{"example": "upstream"},
		"compact_model_mapping": map[string]any{"example": "compact"}, "openai_capabilities": []string{"videos"},
		"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 2, "max_seconds": 5, "default_seconds": 3},
	}, Extra: map[string]any{"email": "not-visible@example.invalid", "codex_7d_used_percent": 42}}
	r := gin.New()
	h := &AccountHandler{adminService: &scopedConfigReadFixture{account: a}}
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: p}))
		c.Next()
	})
	r.GET("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.GetByID)
	r.PUT("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.Update)
	read := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/admin/accounts/5", nil))
		return w
	}
	w := read()
	require.Equal(t, 200, w.Code)
	raw := w.Body.Bytes()
	for _, sentinel := range []string{"FAKE_SECRET_MARKER", "FAKE_TOKEN_MARKER", "private.example.invalid", "not-visible@example.invalid", "codex_7d_used_percent", "extra"} {
		require.NotContains(t, string(raw), sentinel)
	}
	require.Contains(t, string(raw), `"group_ids":[7]`)
	require.Contains(t, string(raw), `"compact_model_mapping":{"example":"compact"}`)
	require.Contains(t, string(raw), `"video_supported":true`)
	a.Credentials["openai_videos"] = map[string]any{"cost_rules": map[string]any{"secret": "FAKE_SECRET_MARKER"}}
	w = read()
	require.Equal(t, 409, w.Code)
	require.NotContains(t, w.Body.String(), "FAKE_SECRET_MARKER")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/admin/accounts/5", strings.NewReader(`{"video_settings_patch":{"overrides":{}}}`)))
	require.Equal(t, 400, w.Code)
	require.Contains(t, w.Body.String(), "配置无效")
}

type scopedConfigReadFixture struct {
	service.AdminService
	account *service.Account
}

func (f *scopedConfigReadFixture) GetAccount(context.Context, int64) (*service.Account, error) {
	return f.account, nil
}
func (f *scopedConfigReadFixture) ScopedAdminList(context.Context, pagination.PaginationParams, string, string, string, string, int64) ([]service.Account, int64, error) {
	return []service.Account{*f.account}, 1, nil
}
func (f *scopedConfigReadFixture) ScopedAdminWrite(context.Context, int64, string, map[string]json.RawMessage, func(context.Context, *service.Account) (*service.Account, error)) (*service.Account, error) {
	return nil, infraerrors.BadRequest("SCOPED_ACCOUNT_CONFIG_INVALID", "safe")
}

type scopedMappingTokenCacheSpy struct{ ids []int64 }

func (s *scopedMappingTokenCacheSpy) InvalidateToken(_ context.Context, a *service.Account) error {
	s.ids = append(s.ids, a.ID)
	return nil
}

func TestScopedNewMappingUsesExistingTokenInvalidationAfterSuccess(t *testing.T) {
	svc := &scopedBulkAccountService{}
	cache := &scopedMappingTokenCacheSpy{}
	h := &AccountHandler{adminService: svc, tokenCacheInvalidator: cache}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		p := adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.model_config.write"}, AllGroups: true, AccountTypes: []string{"oauth"}}}}
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: p}))
		c.Next()
	})
	r.PUT("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.Update)
	for _, tc := range []struct{ id, code string }{{"1", "200"}, {"2", "404"}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/admin/accounts/"+tc.id, strings.NewReader(`{"compact_model_mapping_patch":{"upsert":{"example":"target"}}}`)))
		require.Equal(t, tc.code, fmt.Sprint(w.Code))
	}
	require.Equal(t, []int64{1}, cache.ids)
}
