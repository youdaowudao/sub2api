//go:build unit

package routes

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountFullAccessRoutesService struct {
	scopedRouteAccounts
	reads int
}

func (s *accountFullAccessRoutesService) GetAccount(_ context.Context, id int64) (*service.Account, error) {
	s.reads++
	return &service.Account{
		ID: id, Name: "合成多接口账号", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		GroupIDs: []int64{2, 3}, Status: service.StatusActive,
		Credentials: map[string]any{
			"api_key":                     "synthetic-only",
			"base_url":                    "https://fixture.test",
			"openai_capabilities":         []string{"media_multi_endpoint", "videos", "chat_completions", "images"},
			"openai_videos":               map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5},
			"model_mapping":               map[string]any{"model": "upstream"},
			"compact_model_mapping":       map[string]any{"compact": "upstream-compact"},
			"model_mapping_order":         []string{"model"},
			"compact_model_mapping_order": []string{"compact"},
		},
	}, nil
}

// The old handler returns 409 for this valid multi-endpoint configuration even
// when the fine-grained policy permits config.read. Use the existing policy JSON
// input and registered HTTP route so the test compiles and fails on old code.
func TestAccountFullAccessMultiEndpointDetail(t *testing.T) {
	gin.SetMode(gin.TestMode)
	keys := &scopedRouteKeys{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	var input service.ScopedAdminKeyInput
	require.NoError(t, json.Unmarshal([]byte(`{"name":"fixture","enabled":true,"confirm_account_full_access":true,"policy":{"rules":[{"permissions":["accounts.full","accounts.config.read"],"group_ids":[2],"account_types":["apikey"]}]}}`), &input))
	key, _, err := settings.CreateScopedAdminKey(context.Background(), input, 9)
	require.NoError(t, err)
	svc := &accountFullAccessRoutesService{scopedRouteAccounts: scopedRouteAccounts{t: t}}
	account := adminhandler.NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
	r := gin.New()
	RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account}}, auth,
		middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.AbortWithStatus(403) }), nil, nil)
	RegisterPaymentRoutes(r.Group("/api/v1"), &handler.PaymentHandler{}, &handler.PaymentWebhookHandler{}, &adminhandler.PaymentHandler{},
		middleware.JWTAuthMiddleware(func(c *gin.Context) { c.Next() }), auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), nil, nil, nil)
	do := func(method, path, body, contract string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		if contract != "" {
			req.Header.Set("X-Admin-Account-Contract", contract)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := do("GET", "/accounts/558", "", "standard")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "media_multi_endpoint")
	require.Contains(t, w.Body.String(), "chat_completions")
	require.Contains(t, w.Body.String(), "upstream-compact")
	require.Contains(t, w.Body.String(), `"group_ids":[2]`)
	require.Contains(t, w.Body.String(), `"has_api_key":true`)
	require.NotContains(t, w.Body.String(), "synthetic-only")
	require.Equal(t, 1, svc.reads)

	for _, path := range []string{"/users", "/groups", "/proxies", "/settings", "/settings/admin-api-keys",
		"/accounts/data", "/accounts/upstream-billing-probe/settings", "/accounts/ollama-cloud-usage/settings",
		"/accounts/opencode-go-usage/settings", "/grok/runtime-sanity", "/payment/orders"} {
		require.Equal(t, 403, do("GET", path, "", "").Code, path)
	}
	require.Equal(t, 403, do("POST", "/accounts/data", "{}", "").Code)
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/accounts", `{"name":"test","platform":"openai","type":"apikey","credentials":{}}`},
		{"PUT", "/accounts/558", `{"credentials":{"base_url":"https://fixture.test"}}`},
		{"POST", "/accounts/bulk-update", `{"account_ids":[558],"priority":1}`},
		{"POST", "/accounts/import/codex-session", `{"content":"fixture"}`},
	} {
		require.Equal(t, 403, do(tc.method, tc.path, tc.body, "").Code, tc.path)
	}
	require.Equal(t, 400, do("PUT", "/accounts/558", `{"model_mapping_patch":{}}`, "standard").Code)
	require.Equal(t, 400, do("POST", "/accounts/bulk-update", `{"account_ids":[558],"video_settings_patch":{}}`, "standard").Code)
	require.Equal(t, 400, do("POST", "/accounts/import/codex-session", `{"content":"fixture","proxy_mode":"random"}`, "standard").Code)
	require.Equal(t, 403, do("POST", "/accounts/sync/crs", `{"base_url":"https://fixture.test","username":"test","password":"fixture","sync_proxies":true}`, "standard").Code)
	require.Equal(t, 403, do("POST", "/accounts/sync/crs", `{"base_url":"https://fixture.test","username":"test","password":"fixture"}`, "standard").Code)
	require.Equal(t, 1, svc.reads, "拒绝合同误用不应读取账号")

	// Disable only the new mode; the same key resumes its old fine-grained
	// contract, including the previous 409 for this particular configuration.
	var oldInput service.ScopedAdminKeyInput
	require.NoError(t, json.Unmarshal([]byte(`{"name":"fixture","enabled":true,"policy":{"rules":[{"permissions":["accounts.config.read"],"group_ids":[2],"account_types":["apikey"]}]}}`), &oldInput))
	keys.item.Policy = oldInput.Policy
	require.Equal(t, 409, do("GET", "/accounts/558", "", "").Code)
	require.Equal(t, 2, svc.reads)
}
