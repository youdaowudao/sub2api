package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func registerEnterpriseRoutes(group *gin.RouterGroup, h *handler.UserHandler) {
	enterprise := group.Group("/enterprise")
	enterprise.GET("/summary", h.EnterpriseSummary)
	enterprise.GET("/usage", h.EnterpriseUsage)
	enterprise.GET("/finance", h.EnterpriseFinance)
	enterprise.PUT("/name", h.RenameEnterprise)
	enterprise.GET("/members", h.EnterpriseMembers)
	enterprise.PUT("/member-defaults", h.SaveEnterpriseMemberDefaults)
	enterprise.GET("/groups", h.EnterpriseGroups)
	enterprise.PUT("/members/:id", h.SaveEnterpriseMember)
	enterprise.PUT("/members/:id/role", h.ChangeEnterpriseRole)
	enterprise.PUT("/members/:id/status", h.SetEnterpriseMemberStatus)
	enterprise.GET("/invitations", h.EnterpriseInvitations)
	enterprise.PUT("/invitations/defaults", h.SaveEnterpriseInvitation)
	enterprise.POST("/invitations", h.SaveEnterpriseInvitation)
	enterprise.DELETE("/invitations/:id", h.RevokeEnterpriseInvitation)
}

// Only the owner may act on the company wallet for refunds, check-ins and
// notification addresses. Purchases and redemptions use their own scopes.
func walletFeatures(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	if subject.EnterpriseID != 0 && subject.EnterpriseRole != service.EnterpriseOwner {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		c.Abort()
		return
	}
	c.Next()
}

func personalFeatures(c *gin.Context) {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	if subject.EnterpriseID != 0 {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		c.Abort()
		return
	}
	c.Next()
}
