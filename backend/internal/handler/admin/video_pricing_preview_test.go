//go:build unit && !red_old

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type previewProxyService struct {
	service.AdminService
	calls int
	proxy *service.Proxy
}

func (s *previewProxyService) GetProxy(_ context.Context, id int64) (*service.Proxy, error) {
	s.calls++
	if s.proxy != nil && s.proxy.ID == id {
		return s.proxy, nil
	}
	return nil, nil
}

type previewPricingTransport struct {
	service.HTTPUpstream
	calls int
	proxy string
}

func (p *previewPricingTransport) Do(req *http.Request, proxyURL string, accountID int64, concurrency int) (*http.Response, error) {
	p.calls++
	p.proxy = proxyURL
	return &http.Response{StatusCode: http.StatusOK, Body: ioPricingFixture()}, nil
}

func ioPricingFixture() *pricingFixtureBody {
	return &pricingFixtureBody{strings.NewReader(`{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"base","billing_mode":"per_request","quota_type":1,"model_price":0.5,"enable_groups":["default"]}]}`)}
}

type pricingFixtureBody struct{ *strings.Reader }

func (*pricingFixtureBody) Close() error { return nil }

func TestVideoPricingPreviewHandlerSelectedDraftAndProxy(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const draft = `{"base_url":"https://pricing.example.com/tenant/v1","models":["base"],"conversion_factor":"2","openai_videos":{"resolutions":["720p"],"min_seconds":5,"default_seconds":5,"max_seconds":10,"model_overrides":{"base":{}}}`
	const route = "/api/v1/admin/accounts/video-pricing-preview"
	for _, tc := range []struct {
		name, suffix, mode                  string
		restricted                          bool
		expected, proxyCalls, upstreamCalls int
	}{
		{"ordinary_direct", "}", config.RunModeStandard, false, 200, 0, 1},
		{"standard_with_video", "}", config.RunModeStandard, false, 200, 0, 1},
		{"ordinary_proxy", `,"proxy_id":9}`, config.RunModeStandard, false, 200, 1, 1},
		{"invalid_address_before_proxy", `,"proxy_id":9}`, config.RunModeStandard, false, 400, 0, 0},
		{"invalid_settings_before_proxy", `,"proxy_id":9}`, config.RunModeStandard, false, 400, 0, 0},
		{"proxy_unavailable", `,"proxy_id":8}`, config.RunModeStandard, false, 400, 1, 0},
		{"unknown_request_field", `,"unexpected":true}`, config.RunModeStandard, false, 400, 0, 0},
		{"extra_json", "} {}", config.RunModeStandard, false, 400, 0, 0},
		{"simple_mode", "}", config.RunModeSimple, false, 403, 0, 0},
		{"restricted_mode", "}", config.RunModeStandard, true, 403, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{RunMode: tc.mode}
			admin := &previewProxyService{proxy: &service.Proxy{ID: 9, Protocol: "http", Host: "proxy.example.com", Port: 8080, Status: service.StatusActive}}
			transport := &previewPricingTransport{}
			h := &AccountHandler{cfg: cfg, adminService: admin, accountTestService: service.NewAccountTestService(nil, nil, nil, nil, nil, transport, cfg, nil)}
			r := gin.New()
			if tc.restricted {
				r.Use(func(c *gin.Context) {
					c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"accounts.read"}}}))
				})
			}
			if tc.name == "standard_with_video" {
				r.Use(func(c *gin.Context) {
					ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"video.full"}, Rules: []adminaccess.Rule{{GroupIDs: []int64{9}, AccountTypes: []string{"apikey"}, Permissions: []string{"accounts.full"}}}}})
					c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
				}, h.ScopedAdminKeyAccounts)
			}
			r.POST(route, h.PreviewVideoPricing)
			w := httptest.NewRecorder()
			input := draft + tc.suffix
			if tc.name == "invalid_address_before_proxy" {
				input = strings.Replace(input, "https://pricing.example.com/tenant/v1", "not-an-address", 1)
			}
			if tc.name == "invalid_settings_before_proxy" {
				input = strings.Replace(input, `"default_seconds":5`, `"default_seconds":11`, 1)
			}
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, route, strings.NewReader(input)))
			require.Equal(t, tc.expected, w.Code, w.Body.String())
			require.Equal(t, tc.proxyCalls, admin.calls)
			require.Equal(t, tc.upstreamCalls, transport.calls)
			if tc.expected == http.StatusOK {
				require.Contains(t, w.Body.String(), `"cost_rules"`)
				require.Contains(t, w.Body.String(), `"price":1`)
				if tc.proxyCalls > 0 {
					require.Equal(t, admin.proxy.URL(), transport.proxy)
				} else {
					require.Empty(t, transport.proxy)
				}
			}
		})
	}
}

func TestGroupAccountCreateContractUsesDestination(t *testing.T) {
	policy := adminaccess.Policy{Rules: []adminaccess.Rule{
		{Permissions: []string{"groups.full"}, GroupIDs: []int64{8}},
		{Permissions: []string{"accounts.create"}, GroupIDs: []int64{9}, AccountTypes: []string{"apikey"}},
	}}
	for body, want := range map[string]bool{
		`{"group_ids":[8],"extra":{"base_rpm":45}}`:                 true,
		`{"group_ids":[8],"video_settings_patch":{"enabled":true}}`: false,
		`{"group_ids":[9],"extra":{"base_rpm":45}}`:                 false,
		`{"group_ids":[8,9],"extra":{"base_rpm":45}}`:               false,
	} {
		r := gin.New()
		const path = "/api/v1/admin/accounts"
		r.POST(path, func(c *gin.Context) {
			ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: policy})
			c.Request = c.Request.WithContext(adminaccess.WithAccountDomain(ctx))
			require.True(t, (&AccountHandler{}).selectOperationsContract(c, policy))
			require.Equal(t, want, adminaccess.GroupAccountContract(c.Request.Context()))
			c.Status(204)
		})
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
		require.Equal(t, 204, w.Code)
	}
}
