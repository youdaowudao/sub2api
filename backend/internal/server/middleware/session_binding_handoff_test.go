//go:build !red_old

package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type handoffIPSettingsRepo struct {
	service.SettingRepository
	values map[string]string
	reads  int
	err    error
}

func (r *handoffIPSettingsRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	values := make(map[string]string)
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			values[key] = value
		}
	}
	return values, nil
}

func (r *handoffIPSettingsRepo) SetMultiple(_ context.Context, values map[string]string) error {
	for key, value := range values {
		r.values[key] = value
	}
	return nil
}

func TestSupervisedSessionBindingUsesMemoryUntilHandoff(t *testing.T) {
	t.Setenv("SUB2API_WORKER", "1")
	gin.SetMode(gin.TestMode)
	repo := &handoffIPSettingsRepo{values: map[string]string{
		service.SettingKeyAPIKeyACLTrustForwardedIP: "true",
		service.SettingKeyForwardedClientIPHeaders:  `["X-Original-IP"]`,
	}}
	blueCfg, greenCfg := &config.Config{}, &config.Config{}
	blueCfg.SetForwardedClientIPSettings(true, []string{"X-Original-IP"})
	greenCfg.SetForwardedClientIPSettings(true, []string{"X-Original-IP"})
	blue, green := service.NewSettingService(repo, blueCfg), service.NewSettingService(repo, greenCfg)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	r.Use(SessionBindingContext(greenCfg))
	r.GET("/business", func(c *gin.Context) {
		binding := service.SessionBindingFromContext(c.Request.Context())
		require.NotNil(t, binding)
		c.String(http.StatusOK, binding.IP)
	})
	request := func(want string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/business", nil)
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Original-IP", "203.0.113.7")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, want, w.Body.String())
	}
	request("203.0.113.7")
	require.Zero(t, repo.reads)
	require.NoError(t, blue.UpdateSettings(context.Background(), &service.SystemSettings{
		APIKeyACLTrustForwardedIP: false, ForwardedClientIPHeaders: []string{"X-Original-IP"},
	}))
	before := repo.reads
	request("203.0.113.7")
	require.Equal(t, before, repo.reads)
	repo.err = errors.New("synthetic settings read failure")
	require.Error(t, green.ReloadAfterPredecessors(context.Background()))
	request("203.0.113.7")
	require.Equal(t, before+1, repo.reads)
	repo.err = nil
	require.NoError(t, green.ReloadAfterPredecessors(context.Background()))
	request("127.0.0.1")
	repo.err = errors.New("synthetic settings read failure")
	request("127.0.0.1")
	require.Equal(t, before+2, repo.reads)
}
