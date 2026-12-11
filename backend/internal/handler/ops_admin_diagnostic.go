package handler

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	opsAdminDiagnosticKey  = "ops_admin_terminal_diagnostic"
	opsAdminRoutingMessage = "Service temporarily unavailable（服务暂时不可用，请稍后重试）"
	opsAdminForwardMessage = "Upstream request failed"
)

func setOpsAdminRoutingDiagnostic(c *gin.Context, err error, cls noAccountErrorClassification) {
	if c == nil || cls.Status != http.StatusServiceUnavailable || cls.ModelNotFound || cls.Message != opsAdminRoutingMessage {
		return
	}
	if diagnostic := service.OpsAdminRoutingDiagnostic(err); diagnostic != "" {
		c.Set(opsAdminDiagnosticKey, diagnostic)
	}
}

func setOpsAdminForwardDiagnostic(c *gin.Context, err error, wroteFallback bool) {
	if c == nil || !wroteFallback {
		return
	}
	if diagnostic := service.OpsAdminForwardDiagnostic(err); diagnostic != "" {
		c.Set(opsAdminDiagnosticKey, diagnostic)
	}
}

// Only the already-recorded terminal row receives the diagnostic. A regular
// wire-200 in-band mark, a recovered attempt, or a different final error never
// borrows the diagnostic or changes the original status/SLA classification.
func applyOpsAdminDiagnostic(c *gin.Context, entry *service.OpsInsertErrorLogInput) {
	if c == nil || entry == nil || (entry.RequestType != nil && service.RequestType(*entry.RequestType) == service.RequestTypeWSV2) {
		return
	}
	if entry.UpstreamStatusCode != nil && (*entry.UpstreamStatusCode == 499 || *entry.UpstreamStatusCode == 524) {
		return
	}
	raw := c.GetString(opsAdminDiagnosticKey)
	if raw == "" {
		return
	}
	d := service.DecodeOpsAdminDiagnostic(raw)
	if d == nil {
		return
	}
	if d.Kind == "routing_selection" {
		if entry.StatusCode != http.StatusServiceUnavailable || entry.ErrorPhase != "routing" || entry.ErrorMessage != opsAdminRoutingMessage {
			return
		}
	} else if entry.StatusCode != http.StatusBadGateway || entry.ErrorPhase != "upstream" || entry.ErrorOwner != "provider" || entry.ErrorMessage != opsAdminForwardMessage {
		return
	}
	entry.AdminDiagnostic = raw
}
