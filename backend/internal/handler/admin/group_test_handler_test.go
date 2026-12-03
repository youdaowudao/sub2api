package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type groupTestAdminStub struct {
	service.AdminService
	reads int
}

func (s *groupTestAdminStub) GetGroupForTest(_ context.Context, id int64) (*service.Group, error) {
	s.reads++
	return &service.Group{ID: id, Name: "group", Platform: service.PlatformOpenAI, Status: service.StatusActive}, nil
}

func TestGroupTestRequiresRealAdminJWTEvenWithForgedInput(t *testing.T) {
	for _, method := range []string{"", service.AuditAuthMethodAdminAPIKey, service.AuditAuthMethodMCPOAuth} {
		t.Run(method, func(t *testing.T) {
			stub := &groupTestAdminStub{}
			h := &GroupHandler{adminService: stub}
			engine := gin.New()
			engine.POST("/groups/:id/test", func(c *gin.Context) {
				c.Set("auth_method", method)
				c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
				c.Next()
			}, h.GroupTest(func(context.Context, *service.Group, int64, string, string, func(service.GroupProbeAttempt)) GroupTestComplete {
				t.Fatal("unauthorized test invoked executor")
				return GroupTestComplete{}
			}))
			req := httptest.NewRequest(http.MethodPost, "/groups/1/test", strings.NewReader(`{"model":"hi","protocol":"responses","auth_method":"jwt"}`))
			req.Header.Set("auth_method", "jwt")
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			require.Equal(t, http.StatusForbidden, w.Code)
			require.Zero(t, stub.reads)
		})
	}
}

func TestGroupTestRealAdminRejectsArbitraryForwardingFields(t *testing.T) {
	stub := &groupTestAdminStub{}
	h := &GroupHandler{adminService: stub}
	engine := gin.New()
	engine.POST("/groups/:id/test", func(c *gin.Context) {
		c.Set("auth_method", service.AuditAuthMethodJWT)
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 42})
		c.Next()
	}, h.GroupTest(func(context.Context, *service.Group, int64, string, string, func(service.GroupProbeAttempt)) GroupTestComplete {
		t.Fatal("malformed test invoked executor")
		return GroupTestComplete{}
	}))
	req := httptest.NewRequest(http.MethodPost, "/groups/1/test", strings.NewReader(`{"model":"hi","protocol":"responses","url":"https://example.invalid"}`))
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Equal(t, 1, stub.reads)
}
