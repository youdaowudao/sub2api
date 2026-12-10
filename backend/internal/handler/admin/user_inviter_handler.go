package admin

import (
	"errors"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func requireInviterAdmin(c *gin.Context) bool {
	subject, subjectOK := middleware.GetAuthSubjectFromContext(c)
	role, roleOK := middleware.GetUserRoleFromContext(c)
	if c.GetString("auth_method") == service.AuditAuthMethodJWT && subjectOK && subject.UserID > 0 &&
		roleOK && role == service.RoleAdmin {
		return true
	}
	response.Forbidden(c, "Administrator login is required to manage inviters")
	return false
}

func (h *UserHandler) GetInviter(c *gin.Context) {
	if !requireInviterAdmin(c) {
		return
	}
	userID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || userID <= 0 {
		response.ErrorFrom(c, service.ErrInvalidInviterInput)
		return
	}
	inviter, err := h.adminService.GetUserInviter(c.Request.Context(), userID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"inviter": inviter})
}

type setUserInviterRequest struct {
	ExpectedID *int64 `json:"expected_inviter_id"`
	InviterID  *int64 `json:"inviter_id"`
}

func (h *UserHandler) SetInviter(c *gin.Context) {
	if !requireInviterAdmin(c) {
		return
	}
	userID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	var req setUserInviterRequest
	if err != nil || userID <= 0 || c.ShouldBindJSON(&req) != nil || req.ExpectedID == nil || req.InviterID == nil ||
		*req.ExpectedID < 0 || *req.InviterID < 0 {
		response.ErrorFrom(c, service.ErrInvalidInviterInput)
		return
	}
	change, err := h.adminService.SetUserInviter(c.Request.Context(), userID, *req.ExpectedID, *req.InviterID)
	if err != nil {
		auditInviterUnconfirmed(c, err)
		response.ErrorFrom(c, err)
		return
	}
	var inviterID int64
	if change.Inviter != nil {
		inviterID = change.Inviter.ID
	}
	auditInviterChange(c, "admin.users.inviter.update", userID, change.PreviousID, inviterID, change.Changed)
	response.Success(c, gin.H{"inviter": change.Inviter})
}

func auditInviterChange(c *gin.Context, action string, userID, previousID, inviterID int64, changed bool) {
	result := "unchanged"
	if changed {
		result = "committed"
	}
	middleware.SetAuditAction(c, action)
	middleware.SetAuditExtra(c, map[string]any{
		"target_user_id":      userID,
		"previous_inviter_id": previousID,
		"inviter_id":          inviterID,
		"result":              result,
	})
}

func auditInviterUnconfirmed(c *gin.Context, err error) {
	if errors.Is(err, service.ErrInviterNotConfirmed) {
		middleware.SetAuditExtra(c, map[string]any{"result": "unknown", "error_code": service.ErrInviterNotConfirmed.Reason})
	}
}
