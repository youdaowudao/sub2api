package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountDetailAPIKeySuffix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const fixture = "synthetic-fixture-a8F2"
	for _, tc := range []struct {
		name, kind, auth, path string
		key                    any
		restricted             bool
		want                   string
	}{
		{"ordinary", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, false, "a8F2"},
		{"upstream", service.AccountTypeUpstream, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, false, "a8F2"},
		{"replacement", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", "synthetic-fixture-zX91", false, "zX91"},
		{"no request", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3", fixture, false, ""},
		{"list", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts?include_api_key_suffix=1", fixture, false, ""},
		{"admin api key", service.AccountTypeAPIKey, service.AuditAuthMethodAdminAPIKey, "/accounts/3?include_api_key_suffix=1", fixture, false, ""},
		{"mcp", service.AccountTypeAPIKey, service.AuditAuthMethodMCPOAuth, "/accounts/3?include_api_key_suffix=1", fixture, false, ""},
		{"restricted", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, true, ""},
		{"bedrock", service.AccountTypeBedrock, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, false, ""},
		{"vertex", service.AccountTypeServiceAccount, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, false, ""},
		{"oauth", service.AccountTypeOAuth, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", fixture, false, ""},
		{"short", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", "short-123456", false, ""},
		{"missing", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", nil, false, ""},
		{"nonstring", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", 1234, false, ""},
		{"invalid utf8", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", "synthetic-fixture-\xff", false, ""},
		{"control", service.AccountTypeAPIKey, service.AuditAuthMethodJWT, "/accounts/3?include_api_key_suffix=1", "synthetic-fixture-a\nF2", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := service.Account{ID: 3, Name: "fixture", Platform: service.PlatformAnthropic, Type: tc.kind, Status: service.StatusActive, Credentials: map[string]any{"access_token": "synthetic-token-only"}}
			if tc.key != nil {
				account.Credentials["api_key"] = tc.key
			}
			svc := &simpleModeAccountService{stubAdminService: newStubAdminService(), account: account}
			svc.accounts = []service.Account{account}
			h := NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set("auth_method", tc.auth)
				if tc.restricted {
					c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
				}
			})
			router.GET("/accounts", h.List)
			router.GET("/accounts/:id", h.GetByID)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			body := rec.Body.String()
			if key, ok := tc.key.(string); ok {
				require.NotContains(t, body, key)
			}
			require.NotContains(t, body, "synthetic-token-only")
			if tc.want == "" {
				require.NotContains(t, body, `"api_key_suffix"`)
			} else {
				require.Contains(t, body, `"api_key_suffix":"`+tc.want+`"`)
			}
		})
	}
}
