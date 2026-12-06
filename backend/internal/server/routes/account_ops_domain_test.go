//go:build unit

package routes

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountFullProfileResponseKeepsSecretsRedacted(t *testing.T) {
	keys, repo, call := setupStandardAccountScopeRoute(t)
	keys.item.Policy = adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, GroupIDs: []int64{7}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}
	repo.accounts[1].Credentials = map[string]any{
		"api_key": "PRIVATE_CREDENTIAL_SENTINEL", "base_url": "https://fixture.test",
		service.VideoRelayEvidenceProfileKey: map[string]any{
			"id": "newapi_token_log_v1", "expected_version": "synthetic-v1", "initial_reference_seconds_final": true,
			"finality": "completed_bill_final", "models": map[string][]string{"base-video": {"720p"}}, "quota_source": "fixed", "expected_qpu": "500000", "unit_factor": "1",
			"proof_note": "synthetic contract", "verified_config_hash": "PRIVATE_BINDING_SENTINEL", "verified_route_fingerprint": "PRIVATE_ROUTE_SENTINEL",
		},
	}
	w := call("GET", "/accounts/1", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), service.VideoRelayEvidenceProfileKey)
	require.Contains(t, w.Body.String(), `"expected_version":"synthetic-v1"`)
	require.NotContains(t, w.Body.String(), "PRIVATE_")
	require.NotContains(t, w.Body.String(), "verified_config_hash")
	require.NotContains(t, w.Body.String(), "verified_route_fingerprint")
}

// Exercise real registration and the pre-auth domain marker without executing
// a business action. Unclassified new account routes must fail this inventory.
func TestAccountOpsRegisteredDomainInventory(t *testing.T) {
	r := gin.New()
	var domain bool
	auth := middleware.AdminAuthMiddleware(func(c *gin.Context) {
		domain = adminaccess.IsAccountDomain(c.Request.Context())
		c.AbortWithStatus(204)
	})
	h := &handler.Handlers{Admin: &handler.AdminHandlers{}, ModelPlaza: handler.NewModelPlazaHandler(nil, nil, nil)}
	RegisterAdminRoutes(r.Group("/api/v1"), h, auth, nil, nil, nil, nil)
	independent := map[string]string{
		"/proxies/:id/accounts":                     "independent proxy associations across groups and account types",
		"/accounts/data":                            "raw credential backup and cross-resource import",
		"/accounts/upstream-billing-probe/settings": "site settings",
		"/accounts/ollama-cloud-usage/settings":     "site settings",
		"/accounts/opencode-go-usage/settings":      "site settings",
	}
	seen := make(map[string]bool)
	for _, route := range r.Routes() {
		path := strings.TrimPrefix(route.Path, "/api/v1/admin")
		accountRoute := strings.Contains(path, "/accounts") || strings.HasPrefix(path, "/video-models") || strings.HasPrefix(path, "/video-tasks") || strings.HasPrefix(path, "/scheduled-test-plans") || path == "/usage/running" || path == "/usage/cache-hit-rate"
		if !accountRoute {
			continue
		}
		concrete := route.Path
		for _, part := range strings.Split(concrete, "/") {
			if strings.HasPrefix(part, ":") {
				concrete = strings.ReplaceAll(concrete, part, "1")
			}
		}
		w := httptest.NewRecorder()
		domain = false
		r.ServeHTTP(w, httptest.NewRequest(route.Method, concrete, nil))
		require.Equal(t, 204, w.Code, route.Path)
		seen[route.Method+" "+path] = true
		_, exception := independent[path]
		require.Equal(t, !exception, domain, route.Method+" "+route.Path+" must declare its scope or a fixed independent resource")
	}
	for _, path := range []string{"GET /video-models", "GET /video-models/repair-accounts", "PATCH /accounts/:id/video-settings", "GET /usage/running", "GET /usage/cache-hit-rate"} {
		require.True(t, seen[path], "required operational route disappeared: "+path)
	}
}
