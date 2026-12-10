package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type globalAccessIPBlacklistRepo struct {
	service.SettingRepository
	data   string
	reads  int
	writes int
}

func (r *globalAccessIPBlacklistRepo) GetMultiple(context.Context, []string) (map[string]string, error) {
	r.reads++
	return map[string]string{service.SettingKeyGlobalAccessIPBlacklist: r.data}, nil
}
func (r *globalAccessIPBlacklistRepo) GetValue(context.Context, string) (string, error) {
	r.reads++
	return "", errors.New("fixture does not load unrelated log settings")
}
func (r *globalAccessIPBlacklistRepo) Set(_ context.Context, key, raw string) error {
	if key != service.SettingKeyGlobalAccessIPBlacklist {
		return errors.New("unexpected setting write")
	}
	r.writes++
	r.data = raw
	return nil
}

func TestGlobalAccessIPBlacklistMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &globalAccessIPBlacklistRepo{data: `["192.0.2.1","198.51.100.0/24","2001:db8::2"]`}
	ops := service.NewOpsService(nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies([]string{"203.0.113.10/32"}))
	r.Use(GlobalAccessIPBlacklist(ops))
	hits := 0
	r.Use(func(c *gin.Context) { hits++; c.Next() })
	paths := []string{"/", "/assets/app.js", "/api/v1/auth/login", "/api/v1/auth/register", "/v1/responses", "/v1/messages", "/v1beta/models", "/api/v1/admin/settings", "/api/v1/mcp", "/api/v1/plugin-ui/example", "/health"}
	for _, path := range paths {
		r.Any(path, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	}
	r.NoRoute(func(c *gin.Context) { c.Status(http.StatusNotFound) })
	reads, writes := repo.reads, repo.writes
	request := func(path, remote, forwarded string, want int) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = remote
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		req.Header.Set("Upgrade", "websocket")
		req.Header.Set("Connection", "Upgrade")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, path)
		if want == http.StatusForbidden {
			require.Contains(t, rec.Body.String(), "GLOBAL_ACCESS_IP_BLOCKED")
		}
	}
	for _, path := range paths {
		request(path, "192.0.2.1:12345", "", http.StatusForbidden)
		request(path, "203.0.113.10:12345", "198.51.100.7", http.StatusForbidden)
		request(path, "[2001:db8::2]:12345", "", http.StatusForbidden)
	}
	request("/missing", "192.0.2.1:80", "", http.StatusForbidden)
	require.Zero(t, hits)
	// Strict proxy-chain resolution is unchanged by untrusted forwarded headers.
	request("/", "203.0.113.20:12345", "192.0.2.1", http.StatusNoContent)
	request("/", "192.0.2.1:12345", "203.0.113.20", http.StatusForbidden)
	request("/", "", "", http.StatusNoContent)
	require.Equal(t, 2, hits)
	require.Equal(t, reads, repo.reads)
	require.Equal(t, writes, repo.writes)
	_, err := ops.SetGlobalAccessIPBlacklist(context.Background(), `[]`, "")
	require.NoError(t, err)
	request("/", "192.0.2.1:12345", "", http.StatusNoContent)
	require.Equal(t, reads, repo.reads)
	require.Equal(t, writes+1, repo.writes)
}

func TestGlobalAccessIPBlacklistMiddlewareWithoutService(t *testing.T) {
	r := gin.New()
	r.Use(GlobalAccessIPBlacklist(nil))
	r.GET("/", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	require.Equal(t, http.StatusNoContent, w.Code)
}
