//go:build unit

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type wsIngressAdminRepo struct {
	*settingHandlerRepoStub
	writes int
	fail   bool
}

func (r *wsIngressAdminRepo) Set(_ context.Context, key, value string) error {
	if key != service.SettingKeyWSIngressSettings || r.fail {
		return errors.New("fixture write refused")
	}
	r.writes++
	r.values[key] = value
	return nil
}

func TestWSIngressAdminHTTPContract(t *testing.T) {
	setting, baseRepo := newStepUpSwitchTestHandler(t, map[string]string{})
	repo := &wsIngressAdminRepo{settingHandlerRepoStub: baseRepo}
	cfg := &config.Config{}
	cfg.Gateway.RequestBodyMemoryBudgetBytes = 3 << 30
	cfg.Gateway.RequestBodyMemoryDetectedLimitBytes = 12 << 30
	cfg.Gateway.RequestBodyMemoryAutoBudgetBytes = 3 << 30
	cfg.Gateway.RequestBodyMemoryBudgetAuto = true
	cfg.Gateway.OpenAIWS.ClientReadLimitBytes = 64 << 20
	cfg.Gateway.OpenAIWS.ClientFirstMessageTimeoutSeconds = 120
	cfg.Gateway.OpenAIWS.MaxIngressConnectionsPerAPIKey = 64
	gateway := service.NewOpenAIGatewayService(nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	ops := service.NewOpsService(nil, repo, cfg, nil, nil, nil, nil, gateway, nil, nil, nil)
	setting.opsService = ops
	router := gin.New()
	router.GET("/api/v1/admin/settings", setting.GetSettings)
	router.PUT("/api/v1/admin/settings/ws-ingress", setting.UpdateWSIngressSettings)
	router.GET("/api/v1/admin/dashboard/ws-ingress-runtime", NewOpsHandler(ops).GetWSIngressRuntime)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	configURL := "/api/v1/admin/settings"
	putURL := configURL + "/ws-ingress"
	statusURL := "/api/v1/admin/dashboard/ws-ingress-runtime"
	r := call("GET", configURL, "")
	require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	require.Contains(t, r.Body.String(), `"ws_ingress_config"`)
	require.Contains(t, r.Body.String(), `"first_message_timeout_seconds":120`)
	r = call("PUT", putURL, `{}`)
	require.Equal(t, http.StatusBadRequest, r.Code)
	require.Zero(t, repo.writes)
	raw := `{"enabled":false,"budget_mode":"inherit","budget_bytes":null,"first_message_timeout_seconds":null,"client_read_limit_bytes":null,"max_ingress_connections_per_api_key":null}`
	for _, tail := range []string{" garbage", " {}", " null"} {
		r = call("PUT", putURL, raw+tail)
		require.Equal(t, http.StatusBadRequest, r.Code)
		require.Zero(t, repo.writes)
	}
	r = call("PUT", putURL, raw)
	require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	require.Equal(t, 1, repo.writes)
	saved := repo.values[service.SettingKeyWSIngressSettings]
	r = call("GET", statusURL, "")
	require.Equal(t, http.StatusOK, r.Code)
	require.Equal(t, "no-store", r.Header().Get("Cache-Control"))
	var result struct {
		Data service.WSIngressRuntimeStatus `json:"data"`
	}
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &result))
	require.False(t, result.Data.Enabled)
	require.Equal(t, int64(3<<30), result.Data.BudgetTotalBytes)
	require.Zero(t, result.Data.OpenConnections)
	r = doUpdateSettings(t, setting, map[string]any{"site_name": "Fixture site", "ws_ingress_config": map[string]any{"enabled": true}}, nil)
	require.Equal(t, http.StatusOK, r.Code, r.Body.String())
	require.Equal(t, saved, repo.values[service.SettingKeyWSIngressSettings])
	require.NotContains(t, repo.lastUpdates, service.SettingKeyWSIngressSettings)
	require.Equal(t, 1, repo.writes)
	repo.fail = true
	r = call("PUT", putURL, strings.Replace(raw, `"enabled":false`, `"enabled":true`, 1))
	require.Equal(t, http.StatusInternalServerError, r.Code)
	require.False(t, gateway.WSIngressAdmissionConfig(cfg).Enabled)
	require.Equal(t, saved, repo.values[service.SettingKeyWSIngressSettings])
}
