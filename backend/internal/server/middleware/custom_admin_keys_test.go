//go:build unit

package middleware

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type adminAuthKeyRepo struct {
	service.ScopedAdminKeyRepository
	item *service.ScopedAdminKey
}

func (r *adminAuthKeyRepo) InsertScopedAdminKey(_ context.Context, k *service.ScopedAdminKey) error {
	r.item = k
	return nil
}
func (r *adminAuthKeyRepo) GetScopedAdminKey(context.Context, string) (*service.ScopedAdminKey, error) {
	return r.item, nil
}
func (r *adminAuthKeyRepo) TouchScopedAdminKey(context.Context, string, string, time.Time, string, time.Time) error {
	return nil
}
func TestScopedAdminKeyAuthDefaultDenyAndCreatorStatus(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &adminAuthKeyRepo{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "只读", Enabled: true, Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read"}}}, 9)
	require.NoError(t, err)
	active := true
	users := service.NewUserService(&stubUserRepo{getByID: func(context.Context, int64) (*service.User, error) {
		status := service.StatusActive
		if !active {
			status = "disabled"
		}
		return &service.User{ID: 9, Role: service.RoleAdmin, Status: status}, nil
	}}, nil, nil, nil)
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAdminAuthMiddleware(nil, users, settings, nil)))
	for _, path := range []string{"/api/v1/admin/users", "/api/v1/admin/unknown", "/api/v1/admin/settings/admin-api-keys"} {
		r.GET(path, func(c *gin.Context) { c.Status(204) })
	}
	r.GET("/api/v1/admin/audit-logs/ip-related-users", func(c *gin.Context) { t.Fatal("受限 key 不应进入 IP 排查 handler") })
	for _, method := range []string{"GET", "PUT"} {
		const path = "/api/v1/admin/settings/global-access-ip-blacklist"
		r.Handle(method, path, func(c *gin.Context) { t.Fatal("受限 key 不应进入全站 IP 黑名单 handler") })
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 403, w.Code)
	}
	for _, tc := range []struct {
		path   string
		status int
	}{{"/api/v1/admin/users", 204}, {"/api/v1/admin/unknown", 403}, {"/api/v1/admin/audit-logs/ip-related-users", 403}, {"/api/v1/admin/settings/admin-api-keys", 403}} {
		req := httptest.NewRequest("GET", tc.path, nil)
		req.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, tc.path)
	}
	active = false
	req := httptest.NewRequest("GET", "/api/v1/admin/users", nil)
	req.Header.Set("x-api-key", key)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 401, w.Code)
}
func TestLegacyAdminKeyCannotManageKeys(t *testing.T) {
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAdminAuthMiddleware(nil, nil, nil, nil)))
	r.POST("/api/v1/admin/settings/admin-api-key/regenerate", func(c *gin.Context) { t.Fatal("不应执行 handler") })
	req := httptest.NewRequest("POST", "/api/v1/admin/settings/admin-api-key/regenerate", nil)
	req.Header.Set("x-api-key", "admin-legacy")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 403, w.Code)
}

func TestScopedAdminKeyAuditDenialOmitsSecrets(t *testing.T) {
	repo := &auditCaptureRepository{}
	audit := service.NewAuditLogService(repo, nil)
	audit.Start()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/admin/accounts/123/forbidden?token=private-query", nil)
	c.Request.Header.Set("x-api-key", "adm_sc_private-secret")
	c.Status(403)
	c.Set("admin_key_denial_reason", "permission_denied")
	recordAdminKeyRequest(c, audit, &service.ScopedAdminKey{ID: "key-id", Hash: "private-hash", CreatedBy: 9, ScopedAdminKeyInput: service.ScopedAdminKeyInput{Name: "审计身份"}})
	audit.Stop()
	repo.mu.Lock()
	defer repo.mu.Unlock()
	require.Len(t, repo.logs, 1)
	entry := repo.logs[0]
	require.Equal(t, "/api/v1/admin/accounts/123/forbidden", entry.Path)
	require.Equal(t, "permission_denied", entry.Extra["denial_reason"])
	require.Equal(t, 403, entry.StatusCode)
	require.Equal(t, "key-id", entry.Extra["admin_key_id"])
	require.Equal(t, "审计身份", entry.Extra["admin_key_name"])
	data, err := json.Marshal(entry)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-secret")
	require.NotContains(t, string(data), "private-hash")
}

func TestScopedAdminKeyMissingDependenciesFailClosed(t *testing.T) {
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAdminAuthMiddleware(nil, nil, nil, nil)))
	r.GET("/api/v1/admin/users", func(c *gin.Context) { t.Fatal("不应执行") })
	req := httptest.NewRequest("GET", "/api/v1/admin/users", nil)
	req.Header.Set("x-api-key", "adm_sc_invalid")
	w := httptest.NewRecorder()
	require.NotPanics(t, func() { r.ServeHTTP(w, req) })
	require.Equal(t, 401, w.Code)
}

func TestAdminFullAccessKeepsIdentityAndJWTBoundary(t *testing.T) {
	repo := &adminAuthKeyRepo{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	key, _, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "兼容", Enabled: true, ConfirmFullAccess: true, Policy: adminaccess.Policy{FullAccess: true}}, 9)
	require.NoError(t, err)
	users := service.NewUserService(&stubUserRepo{getByID: func(context.Context, int64) (*service.User, error) {
		return &service.User{ID: 9, Role: service.RoleAdmin, Status: service.StatusActive}, nil
	}}, nil, nil, nil)
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAdminAuthMiddleware(nil, users, settings, nil)))
	fullHandler := func(c *gin.Context) {
		require.NotNil(t, adminaccess.FromContext(c.Request.Context()))
		require.Nil(t, adminaccess.RestrictedFromContext(c.Request.Context()))
		require.Equal(t, service.AuditAuthMethodAdminAPIKey, c.GetString("auth_method"))
		c.Status(204)
	}
	r.GET("/api/v1/admin/future", fullHandler)
	r.GET("/api/v1/admin/audit-logs/ip-related-users", fullHandler)
	r.GET("/api/v1/admin/settings/global-access-ip-blacklist", fullHandler)
	r.PUT("/api/v1/admin/settings/global-access-ip-blacklist", fullHandler)
	r.POST("/api/v1/admin/settings/admin-api-keys", func(c *gin.Context) { t.Fatal("全权key不能管理密钥") })
	r.GET("/api/v1/admin/interactive", func(c *gin.Context) {
		require.False(t, enforceStepUp(c, nil, nil, nil))
	})
	for _, tc := range []struct {
		method, path string
		status       int
	}{{"GET", "/api/v1/admin/future", 204}, {"GET", "/api/v1/admin/audit-logs/ip-related-users", 204}, {"GET", "/api/v1/admin/settings/global-access-ip-blacklist", 204}, {"PUT", "/api/v1/admin/settings/global-access-ip-blacklist", 204}, {"POST", "/api/v1/admin/settings/admin-api-keys", 403}, {"GET", "/api/v1/admin/interactive", 403}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("x-api-key", key)
		r.ServeHTTP(w, req)
		require.Equal(t, tc.status, w.Code, w.Body.String())
	}
}

func TestScopedAdminKeyWindowAuditOneDeniedEvent(t *testing.T) {
	repo := &adminAuthKeyRepo{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	key, item, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{Name: "window", Enabled: true, Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read"}}}, 9)
	require.NoError(t, err)
	past := time.Now().Add(-time.Minute)
	repo.item.EnabledUntil = &past
	capture := &auditCaptureRepository{}
	audit := service.NewAuditLogService(capture, nil)
	audit.Start()
	defer audit.Stop()
	users := service.NewUserService(&stubUserRepo{getByID: func(context.Context, int64) (*service.User, error) {
		t.Fatal("expired window must not load actor")
		return nil, nil
	}}, nil, nil, nil)
	r := gin.New()
	r.Use(gin.HandlerFunc(NewAdminAuthMiddleware(nil, users, settings, audit)))
	r.Use(gin.HandlerFunc(NewAuditLogMiddleware(audit)))
	r.GET("/api/v1/admin/users", func(c *gin.Context) { t.Fatal("expired window must not enter handler") })
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/admin/users", nil)
	req.Header.Set("x-api-key", key)
	r.ServeHTTP(w, req)
	require.Equal(t, 401, w.Code)
	audit.Stop()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.logs, 1)
	require.Equal(t, item.ID, capture.logs[0].Extra["admin_key_id"])
	require.Equal(t, "window_elapsed", capture.logs[0].Extra["denial_reason"])
}
