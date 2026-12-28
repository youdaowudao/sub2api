package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *UserHandler) GetPartner(c *gin.Context)    { h.partnerWorkspace(c, false) }
func (h *UserHandler) CreatePartner(c *gin.Context) { h.partnerWorkspace(c, true) }

func (h *UserHandler) partnerWorkspace(c *gin.Context, create bool) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	ctx := service.WithPartnerClientIP(c.Request.Context(), c.ClientIP())
	if subject.EnterpriseID != 0 && !enterpriseActor(c).Owner() {
		response.ErrorFrom(c, service.ErrEnterpriseForbidden)
		return
	}
	workspace, err := h.partner.Workspace(ctx, subject.UserID, create)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, workspace)
}

// Site and owner IDs are deliberately not accepted from the browser.
func (h *UserHandler) SavePartnerBrand(c *gin.Context) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	var req struct {
		Name          *string                `json:"name"`
		Logo          *string                `json:"logo"`
		Requested     *service.SiteAddresses `json:"requested_addresses"`
		Brand         *service.SiteBrand     `json:"site_brand"`
		OnlinePayment *bool                  `json:"online_payment"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Name == nil || req.Logo == nil || req.Brand == nil {
		response.BadRequest(c, "Expected name, logo and site_brand")
		return
	}
	ctx := service.WithPartnerClientIP(c.Request.Context(), c.ClientIP())
	site, err := h.partner.SaveBrand(ctx, subject.UserID, *req.Name, *req.Logo, req.Brand, req.OnlinePayment, req.Requested)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, site)
}

// ResolvePartner runs before auth and the embedded SPA. A positive main-site
// match and a failed tenant lookup must remain distinguishable.
func (h *UserHandler) ResolvePartner(c *gin.Context) {
	// The container probes the process over loopback, even when the website
	// and the model gateway use separate public names. Keep the drain response.
	if c.FullPath() == "/health" && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
		name := c.Request.Host
		if bare, _, err := net.SplitHostPort(name); err == nil {
			name = bare
		}
		if ip := net.ParseIP(name); strings.EqualFold(name, "localhost") || ip.IsLoopback() {
			return
		}
	}
	host, preview := service.PartnerPreviewHost(c.Request.Host)
	var profile *service.ToolSite
	if !preview {
		if h == nil || h.partner == nil {
			return
		}
		d := h.partner.ToolDirectory.Recover(c.Request.Context())
		if d == nil {
			return
		}
		if d.Failed {
			c.AbortWithStatus(http.StatusServiceUnavailable)
			return
		}
		if !d.Strict {
			// Single-site bootstrap before domain registration. Lookup is never
			// available until the main administrator registers a trusted origin.
			if c.Request.URL.Path == "/api/v1/tools/site" {
				c.AbortWithStatus(http.StatusNotFound)
			}
			return
		}
		var found bool
		profile, found = d.ResolveRequest(host, c.Request.URL.Path)
		if !found {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if profile.SiteID == "main" {
			return
		}
		if c.Request.URL.Path == "/api/v1/tools/site" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if !profile.Managed {
			host = "partner-" + profile.SiteID + ".localhost"
		}
	}
	path := c.Request.URL.Path
	if (strings.HasPrefix(path, "/assets/") || path == "/logo.svg" || path == "/brand/qq-penguin.png") && c.FullPath() == "" {
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if h == nil || h.partner == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	site, err := h.partner.ResolveSite(c.Request.Context(), host)
	if err != nil {
		if errors.Is(err, service.ErrPartnerSiteNotFound) {
			c.AbortWithStatus(http.StatusNotFound)
		} else {
			c.AbortWithStatus(http.StatusServiceUnavailable)
		}
		return
	}
	if preview {
		site.SetPreviewOrigin(c.Request.Host, c.Request.TLS != nil)
	}
	if profile != nil {
		if !site.AcceptsAddress(profile, c.Request.Host, c.Request.URL.Path) {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		site.Host, _ = service.PartnerPreviewHost(c.Request.Host)
		site.RequestHost = site.Host
		if !site.ToolProfile.ServesPage(site.Host) && site.ToolProfile.WebOrigin != "" {
			site.Host = strings.TrimPrefix(site.ToolProfile.WebOrigin, "https://")
		}
	}
	if !site.Enabled {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	}
	c.Request = c.Request.WithContext(service.WithPartnerHost(c.Request.Context(), site))
	// Only expose routes that already consume the bound site. Do not send a
	// customer to a main-site mutation handler while its scope is being wired.
	// Only the already registered compatibility routes have API-key
	// middleware. Owner-only, store, shared upstream assets and management
	// endpoints are not reachable through a partner host.
	pattern := c.FullPath()
	if strings.HasPrefix(pattern, "/v1/") && !strings.HasPrefix(pattern, "/v1/custom-voices") ||
		strings.HasPrefix(pattern, "/v1beta/") || strings.HasPrefix(pattern, "/videos/") ||
		strings.HasPrefix(pattern, "/backend-api/codex/") || strings.HasPrefix(pattern, "/antigravity/") {
		return
	}
	switch pattern {
	case "/alpha/search", "/api/event_logging/batch", "/api/v1/usage",
		"/api/v1/usage/:id", "/api/v1/usage/cache-hit-rate", "/api/v1/usage/dashboard/models",
		"/api/v1/usage/dashboard/snapshot-v2", "/api/v1/usage/dashboard/stats", "/api/v1/usage/dashboard/trend",
		"/api/v1/usage/errors", "/api/v1/usage/errors/:id", "/api/v1/usage/stats",
		"/api/v1/user/api-keys/:id/usage/daily", "/api/v1/user/platform-quotas", "/api/v3/contents/generations/tasks",
		"/api/v3/contents/generations/tasks/:task_id", "/audio/speech", "/chat/completions",
		"/contents/generations/tasks", "/contents/generations/tasks/:task_id", "/embeddings",
		"/files", "/files/:file_id", "/images/edits",
		"/images/edits/async", "/images/generations", "/images/generations/async",
		"/images/tasks/:task_id", "/messages/count_tokens", "/models",
		"/models/*model", "/realtime", "/responses",
		"/responses/*subpath", "/stt", "/tts",
		"/v3/contents/generations/tasks", "/v3/contents/generations/tasks/:task_id", "/videos",
		"/web_search", "/x_search":
		return
	case "":
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead || strings.HasPrefix(path, "/api/") {
			c.AbortWithStatus(http.StatusNotFound)
		}
	case "/api/v1/auth/oauth/wechat/payment/start", "/api/v1/auth/oauth/wechat/payment/callback", "/api/v1/payment/checkout-info", "/api/v1/payment/limits",
		"/api/v1/payment/orders", "/api/v1/payment/orders/my", "/api/v1/payment/orders/:id",
		"/api/v1/payment/orders/verify", "/api/v1/payment/orders/:id/cancel", "/api/v1/payment/orders/:id/refund-request",
		"/api/v1/payment/orders/refund-eligible-providers", "/api/v1/payment/public/orders/verify", "/api/v1/payment/public/orders/resolve":
		return
	case "/api/v1/user/tickets", "/api/v1/user/tickets/:id", "/api/v1/user/tickets/:id/read",
		"/api/v1/user/tickets/:id/messages/:messageID/images/:imageID", "/api/v1/user/tickets/:id/actions":
		return
	case "/api/v1/settings/public", "/api/v1/settings/email-unsubscribe", "/api/v1/auth/me",
		"/api/v1/auth/register", "/api/v1/auth/login", "/api/v1/auth/logout", "/api/v1/auth/refresh", "/api/v1/auth/login/2fa",
		"/api/v1/auth/send-verify-code", "/api/v1/auth/validate-invitation-code",
		"/api/v1/auth/forgot-password", "/api/v1/auth/reset-password",
		"/api/v1/user/account-bindings/email/send-code", "/api/v1/user/account-bindings/email",
		"/api/v1/user/profile", "/api/v1/user/password", "/api/v1/user",
		"/api/v1/user/totp/status", "/api/v1/user/totp/verification-method",
		"/api/v1/user/totp/setup", "/api/v1/user/totp/enable", "/api/v1/user/totp/disable", "/api/v1/user/totp/step-up",
		"/api/v1/redeem", "/api/v1/redeem/history",
		"/api/v1/keys", "/api/v1/keys/:id", "/api/v1/groups/available", "/api/v1/groups/rates",
		"/api/v1/usage/dashboard/api-keys-usage":
	default:
		c.AbortWithStatus(http.StatusNotFound)
	}
}

func partnerScope(c *gin.Context, admin bool) (service.PartnerScope, bool) {
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		response.Unauthorized(c, "User not authenticated")
		return service.PartnerScope{}, false
	}
	scope := service.PartnerScope{ActorID: subject.UserID, Admin: admin}
	if admin {
		role, _ := middleware2.GetUserRoleFromContext(c)
		if role != service.RoleAdmin {
			response.Forbidden(c, "Admin access required")
			return scope, false
		}
		id, err := strconv.ParseInt(c.Param("siteID"), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid site")
			return scope, false
		}
		scope.SiteID = id
	}
	c.Request = c.Request.WithContext(service.WithPartnerClientIP(c.Request.Context(), c.ClientIP()))
	return scope, true
}

func (h *UserHandler) ListAdminPartners(c *gin.Context) {
	role, _ := middleware2.GetUserRoleFromContext(c)
	if role != service.RoleAdmin {
		response.Forbidden(c, "Admin access required")
		return
	}
	page, size := response.ParsePagination(c)
	data, err := h.partner.Directory(c.Request.Context(), service.PartnerDirectoryQuery{Search: strings.TrimSpace(c.Query("search")), Offset: (page - 1) * size, Limit: size})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

type partnerStateRequest struct {
	Active *bool  `json:"active"`
	Reason string `json:"reason"`
}

func (h *UserHandler) SetPartnerState(c *gin.Context) {
	h.changePartnerState(c, true)
}

func (h *UserHandler) SetOwnedPartnerState(c *gin.Context) {
	h.changePartnerState(c, false)
}

func (h *UserHandler) changePartnerState(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	var req partnerStateRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Active == nil {
		response.BadRequest(c, "Expected active")
		return
	}
	result, err := h.partner.SetState(c.Request.Context(), scope, *req.Active, strings.TrimSpace(req.Reason))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

func (h *UserHandler) PartnerEvents(c *gin.Context)      { h.listPartnerEvents(c, false) }
func (h *UserHandler) AdminPartnerEvents(c *gin.Context) { h.listPartnerEvents(c, true) }

func (h *UserHandler) listPartnerEvents(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	rows, total, err := h.partner.Events(c.Request.Context(), scope, (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, rows, total, page, size)
}

func (h *UserHandler) PartnerCustomers(c *gin.Context)      { h.listPartnerCustomers(c, false) }
func (h *UserHandler) AdminPartnerCustomers(c *gin.Context) { h.listPartnerCustomers(c, true) }

func (h *UserHandler) listPartnerCustomers(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	rows, total, err := h.partner.Customers(c.Request.Context(), scope, strings.TrimSpace(c.Query("search")), (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, rows, total, page, size)
}

func (h *UserHandler) SetPartnerCustomerState(c *gin.Context)      { h.changePartnerCustomer(c, false) }
func (h *UserHandler) SetAdminPartnerCustomerState(c *gin.Context) { h.changePartnerCustomer(c, true) }

func (h *UserHandler) changePartnerCustomer(c *gin.Context, admin bool) {
	scope, ok := partnerScope(c, admin)
	if !ok {
		return
	}
	userID, err := strconv.ParseInt(c.Param("customerID"), 10, 64)
	if err != nil || userID <= 0 {
		response.BadRequest(c, "Invalid customer")
		return
	}
	var req struct {
		partnerStateRequest
		SiteID int64 `json:"site_id"`
	}
	if err = c.ShouldBindJSON(&req); err != nil || req.Active == nil {
		response.BadRequest(c, "Expected active")
		return
	}
	if !admin {
		scope.SiteID = req.SiteID
	}
	err = h.userService.ChangePartnerCustomerStatus(c.Request.Context(), h.partner, scope, userID, *req.Active, strings.TrimSpace(req.Reason))
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"active": *req.Active})
}

func (h *UserHandler) PartnerGroups(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	cfg, err := h.partner.PartnerGroups(c.Request.Context(), scope.ActorID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	// Cached clients expect a numeric legacy field when previewing a quote.
	response.Success(c, gin.H{"groups": cfg.Groups, "owner_fee": "0", "assistant_groups": cfg.AssistantGroups})
}

func (h *UserHandler) UpdatePartnerGroups(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		Assistant *service.AssistantGroupEdit `json:"assistant"`
		Groups    []service.PartnerGroupEdit  `json:"groups"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid group edits")
		return
	}
	cfg, err := h.partner.SavePartnerGroups(c.Request.Context(), scope.ActorID, req.Groups, req.Assistant)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}

func (h *UserHandler) PartnerRegistration(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	cfg, err := h.partner.Registration(c.Request.Context(), scope.ActorID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}

func (h *UserHandler) CheckPartnerSender(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		Form      service.PartnerSenderTest `json:"verification" binding:"required"`
		Recipient string                    `json:"email" binding:"omitempty,email"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid sender settings")
		return
	}
	if err := h.partner.CheckSender(c.Request.Context(), scope.ActorID, h.emailService, req.Form, strings.TrimSpace(req.Recipient)); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"ok": true})
}

func (h *UserHandler) UpdatePartnerRegistration(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req service.PartnerRegistration
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid registration settings")
		return
	}
	cfg, err := h.partner.SaveRegistration(c.Request.Context(), scope.ActorID, req)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, cfg)
}

func (h *UserHandler) PartnerInvitations(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	page, size := response.ParsePagination(c)
	if c.Query("export") == "true" {
		page, size = 1, 0
	}
	items, total, err := h.partner.Invitations(c.Request.Context(), scope.ActorID, (page-1)*size, size)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	if size == 0 {
		response.Success(c, items)
		return
	}
	response.Paginated(c, items, total, page, size)
}

func (h *UserHandler) IssuePartnerInvitations(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		Count int `json:"count"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	codes, err := h.partner.IssueInvitations(c.Request.Context(), scope.ActorID, req.Count)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	out := make([]service.PartnerInvitation, 0, len(codes))
	for _, code := range codes {
		out = append(out, service.PartnerInvitation{ID: code.ID, Code: code.Code, Status: code.Status, CreatedAt: code.CreatedAt})
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, out)
}

func (h *UserHandler) VoidPartnerInvitations(c *gin.Context) {
	scope, ok := partnerScope(c, false)
	if !ok {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if c.ShouldBindJSON(&req) != nil {
		response.BadRequest(c, "Invalid request")
		return
	}
	affected, err := h.partner.VoidInvitations(c.Request.Context(), scope.ActorID, req.IDs)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"count": affected})
}

func (h *UserHandler) FrameOriginsAndSites(ctx context.Context, settings *service.SettingService) ([]string, error) {
	var partner *service.PartnerService
	if h != nil {
		partner = h.partner
	}
	if partner != nil {
		partner.DirectorySource(settings)
	}
	origins, err := settings.GetFrameSrcOrigins(ctx, partner)
	if err != nil && partner != nil {
		partner.InstallDirectory(nil, err)
	}
	return origins, err
}

func (h *UserHandler) ToolSite(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.partner == nil {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	d := h.partner.ToolDirectory.Load()
	if match, ok := d.ResolveRequest(c.Request.Host, "/"); !ok || match.SiteID != "main" {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	v := c.Request.URL.Query()
	if len(v) != 1 || (len(v["site_id"]) != 1 && len(v["host"]) != 1) || (v.Get("host") == "" && v.Get("site_id") == "") {
		c.AbortWithStatus(http.StatusBadRequest)
		return
	}
	row, err := h.partner.LookupToolSite(c.Request.Context(), d, v.Get("host"), v.Get("site_id"))
	if err != nil {
		if errors.Is(err, service.ErrPartnerSiteNotFound) {
			c.AbortWithStatus(http.StatusNotFound)
		} else {
			c.AbortWithStatus(http.StatusServiceUnavailable)
		}
		return
	}
	c.JSON(http.StatusOK, row)
}
