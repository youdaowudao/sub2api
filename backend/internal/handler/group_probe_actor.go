package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// gatewayTextActor keeps the public API key entry and an administrative
// fixed-text probe separate. Public HTTP handlers always construct a customer
// actor after their original key authentication. No request-header switch can
// construct an administrative actor.
type gatewayTextActor struct {
	key     *service.APIKey
	subject middleware2.AuthSubject
	group   *service.Group
	groupID *int64
	probe   *groupProbeRun
}

type groupProbeRun struct {
	adminID int64
	trace   *service.GroupProbeTrace
	session string
}

func customerTextActor(key *service.APIKey, subject middleware2.AuthSubject) gatewayTextActor {
	return gatewayTextActor{key: key, subject: subject, group: key.Group, groupID: key.GroupID}
}

func (a gatewayTextActor) logFields() []zap.Field {
	if a.probe != nil {
		return []zap.Field{zap.Int64("admin_actor_id", a.probe.adminID), zap.Any("group_id", a.groupID)}
	}
	return []zap.Field{zap.Int64("user_id", a.subject.UserID), zap.Int64("api_key_id", a.key.ID), zap.Any("group_id", a.groupID)}
}

func (a gatewayTextActor) checkProbeAudit(c *gin.Context, coordinator *securityaudit.Coordinator, legacy *service.ContentModerationService, model string) bool {
	if a.probe == nil {
		return true
	}
	model = clientRequestedModel(c, model)
	var allowed bool
	reason := service.GroupProbeAuditUnavailableMessage
	if coordinator != nil {
		allowed, reason = coordinator.GroupProbeAuditNotApplicable(c.Request.Context(), a.groupID, model)
	} else if legacy != nil {
		// Without the coordinator the existing route uses only Legacy moderation.
		allowed, reason = legacy.GroupProbeAuditNotApplicable(c.Request.Context(), a.groupID, model)
	}
	if !allowed {
		if reason == "" {
			reason = service.GroupProbeAuditUnavailableMessage
		}
		a.probe.trace.RejectDispatch(reason)
	}
	return allowed
}

const groupProbeAuditUnavailableMessage = "Customer security audit applies or could not be confirmed; no upstream request was made"

func (a gatewayTextActor) probeAccountSupported(account *service.Account) bool {
	if a.probe == nil {
		return true
	}
	allowed := account != nil && !account.GroupProbeRequiresCustomerIdentity()
	if !allowed {
		a.probe.trace.RejectDispatch("The selected account requires customer identity or an unsupported client; request not sent")
	}
	return allowed
}

func (a gatewayTextActor) checkProbeModel(c *gin.Context, models ...string) bool {
	if a.probe == nil {
		return true
	}
	for _, model := range models {
		if model != "" && service.GroupProbeModelReason(a.group.Platform, model) != "" {
			a.probe.trace.RejectDispatch("The selected model is not an ordinary text model; request not sent")
			return false
		}
	}
	return true
}

func (a gatewayTextActor) rejectProbeAccount(c *gin.Context) {
	c.JSON(http.StatusForbidden, gin.H{"error": gin.H{"type": "permission_error", "message": "The selected account requires customer identity or an unsupported client; no upstream request was made"}})
}

// The scheduler may legitimately route a ClaudeCode-only group to its
// configured fallback. Re-evaluate applicability on the already-loaded
// effective group, not a separate query or a customer identity.
func (a gatewayTextActor) checkProbeDispatchGroup(c *gin.Context, coordinator *securityaudit.Coordinator, legacy *service.ContentModerationService, model string) bool {
	if a.probe == nil {
		return true
	}
	group := a.probe.trace.CurrentGroup()
	if group == nil || !group.IsActive() {
		a.probe.trace.RejectDispatch("The selected group is not active; request not sent")
		return false
	}
	if a.groupID != nil && group.ID == *a.groupID {
		return true
	}
	fallback := a
	fallback.group, fallback.groupID = group, &group.ID
	return fallback.checkProbeAudit(c, coordinator, legacy, model)
}

// A locally blocked management-only request is inapplicable, not a failed
// upstream account. Its trace retains any earlier real physical attempts.
func (a gatewayTextActor) handleProbeLocalGuard(c *gin.Context, err error) bool {
	if a.probe == nil {
		return false
	}
	reason := a.probe.trace.BlockedReason()
	if reason == "" && !service.IsGroupProbeLocalGuard(err) {
		return false
	}
	if reason == "" {
		reason = "The actual request was blocked before dispatch"
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"type": "invalid_request_error", "message": reason}})
	return true
}
