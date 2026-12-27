package handler

import (
	"net"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

func (h *UserHandler) WatchSiteDirectory(rdb *redis.Client) {
	if h != nil && h.partner != nil {
		h.partner.WatchDirectory(rdb)
	}
}

func (h *UserHandler) EnablePartnerAddresses(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var req struct {
		Proof string `json:"proof"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Proof == "" {
		response.BadRequest(c, "请先保存要启用的域名")
		return
	}
	ctx := service.WithPartnerClientIP(c.Request.Context(), c.ClientIP())
	site, err := h.partner.BindPartnerDomains(ctx, subject.UserID, req.Proof)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, site)
}

// The permission endpoint is only for the local Caddy listener. The edge
// also excludes this route from its public proxy.
func (h *UserHandler) AllowPartnerCertificate(c *gin.Context) {
	ip, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil || !net.ParseIP(ip).IsLoopback() || h == nil || h.partner == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	result, err := h.partner.CertificateProbe(c.Request.Context(), strings.ToLower(c.Query("domain")))
	if err != nil || result == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *UserHandler) ConfirmPartnerRoute(c *gin.Context) {
	host, _ := service.PartnerPreviewHost(c.Request.Host)
	if h == nil || h.partner == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	code, err := h.partner.CertificateProbe(c.Request.Context(), host)
	if err != nil || code == "" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.String(http.StatusOK, "%s", code)
}
