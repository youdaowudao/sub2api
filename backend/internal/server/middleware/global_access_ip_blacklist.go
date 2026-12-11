package middleware

import (
	"net"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ip"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// GlobalAccessIPBlacklist rejects blocked sources before authentication,
// frontend serving, request logging and all other business middleware.
func GlobalAccessIPBlacklist(opsService *service.OpsService) gin.HandlerFunc {
	return func(c *gin.Context) {
		rules := opsService.GlobalAccessIPBlacklistRules()
		if rules == nil || rules.PatternCount == 0 {
			c.Next()
			return
		}
		clientIP := ip.GetTrustedClientIP(c)
		// Unknown sources do not match a pure blacklist.
		if net.ParseIP(clientIP) != nil {
			if allowed, _ := ip.CheckIPRestrictionWithCompiledRules(clientIP, nil, rules); !allowed {
				AbortWithError(c, http.StatusForbidden, "GLOBAL_ACCESS_IP_BLOCKED", "Access denied. Your IP is blocked. Contact the site administrator.（当前 IP 已被全站封禁，请联系管理员。）")
				return
			}
		}
		c.Next()
	}
}
