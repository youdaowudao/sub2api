//go:build unit && !red_old

package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountFullAccessAuditAndOtherPermissionsStayIndependent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &adminAuthKeyRepo{}
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(repo)
	key, item, err := settings.CreateScopedAdminKey(context.Background(), service.ScopedAdminKeyInput{
		Name: "fixture", Enabled: true, ConfirmAccountFullAccess: true,
		Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}, GlobalPermissions: []string{"users.read"}},
	}, 9)
	require.NoError(t, err)
	capture := &auditCaptureRepository{}
	audit := service.NewAuditLogService(capture, nil)
	audit.Start()
	defer audit.Stop()
	isAdmin := true
	users := service.NewUserService(&stubUserRepo{
		getByID: func(context.Context, int64) (*service.User, error) {
			role := service.RoleAdmin
			if !isAdmin {
				role = "user"
			}
			return &service.User{ID: 9, Role: role, Status: service.StatusActive}, nil
		},
	}, nil, nil, nil)
	auth := gin.HandlerFunc(NewAdminAuthMiddleware(nil, users, settings, audit))
	r := gin.New()
	r.GET("/api/v1/admin/future-account", func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithAccountDomain(c.Request.Context()))
		c.Next()
	}, auth, func(c *gin.Context) {
		require.True(t, adminaccess.AccountFullAccessFromContext(c.Request.Context()))
		require.Equal(t, item.ID, adminaccess.FromContext(c.Request.Context()).KeyID)
		require.Equal(t, service.AuditAuthMethodAdminAPIKey, c.GetString("auth_method"))
		c.Status(204)
	})
	r.GET("/api/v1/admin/users", auth, func(c *gin.Context) {
		require.False(t, adminaccess.AccountFullAccessFromContext(c.Request.Context()))
		c.Status(204)
	})
	r.GET("/api/v1/admin/other", auth, func(c *gin.Context) { t.Fatal("ungranted domain reached") })
	do := func(path string, status int) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("x-api-key", key)
		req.Header.Set("X-Admin-Account-Contract", "standard")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, status, w.Code)
	}
	do("/api/v1/admin/future-account", 204)
	do("/api/v1/admin/users", 204)
	do("/api/v1/admin/other", 403)
	isAdmin = false
	do("/api/v1/admin/future-account", 401)
	audit.Stop()

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.logs, 4)
	for i, entry := range capture.logs {
		require.Equal(t, service.AuditAuthMethodAdminAPIKey, entry.AuthMethod)
		require.Equal(t, item.ID, entry.Extra["admin_key_id"])
		require.Equal(t, i == 0, entry.Extra["account_full_access"])
		require.Equal(t, false, entry.Extra["full_access"])
	}
}
