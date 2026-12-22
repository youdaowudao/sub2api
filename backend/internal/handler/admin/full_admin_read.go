package admin

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// fullAdminKeyRead permits only the existing authenticated site-wide key
// identities to use explicitly enabled read-only operations.
func fullAdminKeyRead(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet || c.GetString("auth_method") != service.AuditAuthMethodAdminAPIKey {
		return false
	}
	subject, subjectOK := middleware.GetAuthSubjectFromContext(c)
	role, roleOK := middleware.GetUserRoleFromContext(c)
	return subjectOK && subject.UserID > 0 && roleOK && role == service.RoleAdmin &&
		adminaccess.RestrictedFromContext(c.Request.Context()) == nil
}
