//go:build unit && !red_old

package routes

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoPricingRouteFixture struct {
	service.HTTPUpstream
	calls int
}

func (f *videoPricingRouteFixture) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	f.calls++
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"base","billing_mode":"video_multi","quota_type":1,"video_pricing":{"per_request":0.5,"ref_video_per_second":0.15},"enable_groups":["default"]}]}`))}, nil
}

func TestVideoPricingPreviewRegisteredAdminRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const path = "/api/v1/admin/accounts/video-pricing-preview"
	const body = `{"base_url":"https://pricing.example.com/v1","models":["base"],"conversion_factor":"2","openai_videos":{"resolutions":["720p"],"min_seconds":5,"default_seconds":5,"max_seconds":10}}`
	for _, tc := range []struct {
		name                             string
		full, authenticated, accountFull bool
		standardContract                 bool
		status, calls                    int
	}{
		{name: "full administrator", full: true, authenticated: true, status: http.StatusOK, calls: 1},
		{name: "standard account contract", authenticated: true, accountFull: true, standardContract: true, status: http.StatusOK, calls: 1},
		{name: "account permission without standard contract", authenticated: true, accountFull: true, status: http.StatusForbidden},
		{name: "restricted administrator", authenticated: true, standardContract: true, status: http.StatusForbidden},
		{name: "not signed in", status: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys := &scopedRouteKeys{}
			settings := service.NewSettingService(nil, nil)
			settings.SetScopedAdminKeyRepository(keys)
			policy := adminaccess.Policy{FullAccess: tc.full}
			switch {
			case tc.accountFull:
				policy.Rules = []adminaccess.Rule{{GroupIDs: []int64{1}, Permissions: []string{"accounts.full"}, AccountTypes: []string{"apikey"}}}
			case !tc.full:
				policy.Rules = []adminaccess.Rule{{GroupIDs: []int64{1}, Permissions: []string{"accounts.read"}}}
			}
			key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{
				Name: "Pricing preview fixture", Enabled: true, ConfirmFullAccess: tc.full, ConfirmAccountFullAccess: tc.accountFull, Policy: policy,
			}, 9)
			require.NoError(t, err)
			cfg := &config.Config{RunMode: config.RunModeStandard}
			transport := &videoPricingRouteFixture{}
			testService := service.NewAccountTestService(nil, nil, nil, nil, nil, transport, cfg, nil)
			svc := &scopedRouteAccounts{t: t}
			account := adminhandler.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, testService, nil, nil, nil, nil, nil, nil)
			auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(&scopedRouteUsers{}, nil, nil, nil), settings, nil)
			r := gin.New()
			RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: account}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if tc.authenticated {
				req.Header.Set("x-api-key", key)
			}
			if tc.standardContract {
				req.Header.Set("X-Admin-Account-Contract", "standard")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Equal(t, tc.calls, transport.calls)
			if tc.status == http.StatusOK {
				require.Contains(t, w.Body.String(), `"cost_rules"`)
				var envelope struct {
					Data map[string]json.RawMessage
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
				require.Contains(t, envelope.Data, "rows")
				require.JSONEq(t, `{"base":{"720p":"0.15"}}`, string(envelope.Data["upstream_reference_video_prices"]))
			}
		})
	}
}
