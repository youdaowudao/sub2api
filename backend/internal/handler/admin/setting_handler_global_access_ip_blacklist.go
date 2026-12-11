package admin

import (
	"encoding/json"
	"net"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

type GlobalAccessIPBlacklistResponse struct {
	IPs      []string `json:"ips"`
	ClientIP string   `json:"client_ip"`
}

// globalAccessClientIP uses the same strict trusted-proxy chain as the global
// middleware, not the legacy forwarded-header compatibility mode.
func globalAccessClientIP(c *gin.Context) string {
	address := ip.GetTrustedClientIP(c)
	if parsed := net.ParseIP(address); parsed != nil {
		return parsed.String()
	}
	return ""
}

func (h *SettingHandler) GetGlobalAccessIPBlacklist(c *gin.Context) {
	ips, err := h.opsService.GetGlobalAccessIPBlacklist(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, GlobalAccessIPBlacklistResponse{IPs: ips, ClientIP: globalAccessClientIP(c)})
}

func (h *SettingHandler) UpdateGlobalAccessIPBlacklist(c *gin.Context) {
	var req struct {
		IPs json.RawMessage `json:"ips"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.ErrorFrom(c, infraerrors.BadRequest("GLOBAL_ACCESS_IP_BLACKLIST_INVALID", "Request must contain an ips array"))
		return
	}
	saved, err := h.opsService.SetGlobalAccessIPBlacklist(c.Request.Context(), string(req.IPs), globalAccessClientIP(c))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"ips": saved})
}
