//go:build unit

package admin

import (
	"context"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type usageSortAdminService struct {
	service.AdminService
	sortBy, sortOrder string
}

func (s *usageSortAdminService) ListUsers(_ context.Context, _, _ int, _ service.UserListFilters, sortBy, sortOrder string) ([]service.User, int64, error) {
	s.sortBy, s.sortOrder = sortBy, sortOrder
	return []service.User{}, 0, nil
}

func TestUserListUsageSortRequiresDashboardRead(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, policy := range []struct {
		name      string
		principal *adminaccess.Principal
		allowed   bool
	}{
		{"ordinary admin", nil, true},
		{"full access", &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}, true},
		{"users only", &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read"}}}, false},
		{"users and dashboard", &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"users.read", "dashboard.read"}}}, true},
	} {
		t.Run(policy.name, func(t *testing.T) {
			for _, sortBy := range []string{"usage_today", "usage_total", "usage_anthropic_today", "usage_openai_total", "usage_gemini_today", "usage_antigravity_total", " Usage_Unknown "} {
				for _, order := range []string{"asc", "desc"} {
					svc := &usageSortAdminService{}
					h := NewUserHandler(svc, nil, nil, nil, nil, nil, nil)
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest("GET", "/users?sort_by="+url.QueryEscape(sortBy)+"&sort_order="+order, nil)
					if policy.principal != nil {
						c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), policy.principal))
					}
					h.List(c)
					require.Equal(t, 200, rec.Code)
					want := sortBy
					if !policy.allowed {
						want = "id"
					}
					require.Equal(t, want, svc.sortBy)
					require.Equal(t, order, svc.sortOrder)
				}
			}
		})
	}
}
