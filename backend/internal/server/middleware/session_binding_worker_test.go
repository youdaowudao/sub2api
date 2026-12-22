package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type workerIPSettingsRepo struct {
	service.SettingRepository
	values map[string]string
	reads  int
	err    error
}

func (r *workerIPSettingsRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	out := make(map[string]string)
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
func (r *workerIPSettingsRepo) SetMultiple(_ context.Context, values map[string]string) error {
	for k, v := range values {
		r.values[k] = v
	}
	return nil
}

func TestSupervisedSessionBindingReadsConfirmedPeerPolicy(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	gin.SetMode(gin.TestMode)
	repo := &workerIPSettingsRepo{values: map[string]string{service.SettingKeyAPIKeyACLTrustForwardedIP: "true", service.SettingKeyForwardedClientIPHeaders: `["X-Original-IP"]`}}
	blueCfg, greenCfg := &config.Config{}, &config.Config{}
	blueCfg.SetForwardedClientIPSettings(true, []string{"X-Original-IP"})
	greenCfg.SetForwardedClientIPSettings(true, []string{"X-Original-IP"})
	blue, green := service.NewSettingService(repo, blueCfg), service.NewSettingService(repo, greenCfg)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	r.Use(supervisedSessionBindingForTest(greenCfg, green))
	r.GET("/business", func(c *gin.Context) {
		binding := service.SessionBindingFromContext(c.Request.Context())
		require.NotNil(t, binding)
		require.Equal(t, binding.IP, ip.GetSecurityClientIP(c, greenCfg.TrustForwardedIPForAPIKeyACL()))
		c.String(http.StatusOK, binding.IP)
	})
	r.GET("/health", func(c *gin.Context) { c.Status(http.StatusOK) })
	request := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Original-IP", "203.0.113.7")
		r.ServeHTTP(w, req)
		return w
	}
	first := request("/business")
	require.Equal(t, http.StatusOK, first.Code)
	require.Equal(t, "203.0.113.7", first.Body.String())
	require.NoError(t, blue.UpdateSettings(context.Background(), &service.SystemSettings{APIKeyACLTrustForwardedIP: false, ForwardedClientIPHeaders: []string{"X-Original-IP"}}))
	require.True(t, greenCfg.ForwardedClientIPSettings().TrustForwardedIP, "the peer's startup memory is intentionally still old")
	next := request("/business")
	require.Equal(t, http.StatusOK, next.Code)
	require.Equal(t, "127.0.0.1", next.Body.String())
	before := repo.reads
	require.Equal(t, http.StatusOK, request("/health").Code)
	require.Equal(t, http.StatusNotFound, request("/assets/missing.js").Code)
	require.Equal(t, before, repo.reads)
	repo.err = errors.New("synthetic settings read failure")
	require.Equal(t, http.StatusServiceUnavailable, request("/business").Code)
	require.Equal(t, http.StatusOK, request("/health").Code)
	repo.err = nil
	require.Equal(t, "127.0.0.1", request("/business").Body.String())
	// A malformed but successfully read persisted header list must use the
	// trusted-proxy fallback, leaving the administrator able to repair it.
	repo.values[service.SettingKeyAPIKeyACLTrustForwardedIP] = "true"
	repo.values[service.SettingKeyForwardedClientIPHeaders] = "{invalid"
	bad := request("/business")
	require.Equal(t, http.StatusOK, bad.Code)
	require.Equal(t, "127.0.0.1", bad.Body.String())
	require.NoError(t, blue.UpdateSettings(context.Background(), &service.SystemSettings{APIKeyACLTrustForwardedIP: true, ForwardedClientIPHeaders: []string{"X-Original-IP"}}))
	require.Equal(t, "203.0.113.7", request("/business").Body.String())
}
