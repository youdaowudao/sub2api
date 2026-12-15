// Package middleware provides HTTP middleware for authentication, authorization, and request processing.
package middleware

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// NewAdminAuthMiddleware 创建管理员认证中间件
func NewAdminAuthMiddleware(
	authService *service.AuthService,
	userService *service.UserService,
	settingService *service.SettingService,
	auditService *service.AuditLogService,
) AdminAuthMiddleware {
	return AdminAuthMiddleware(adminAuth(authService, userService, settingService, auditService))
}

// adminAuth 管理员认证中间件实现
// 支持两种认证方式（通过不同的 header 区分）：
// 1. Admin API Key: x-api-key: <admin-api-key>
// 2. JWT Token: Authorization: Bearer <jwt-token> (需要管理员角色)
func adminAuth(
	authService *service.AuthService,
	userService *service.UserService,
	settingService *service.SettingService,
	auditService *service.AuditLogService,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		// WebSocket upgrade requests cannot set Authorization headers in browsers.
		// For admin WebSocket endpoints (e.g. Ops realtime), allow passing the JWT via
		// Sec-WebSocket-Protocol (subprotocol list) using a prefixed token item:
		//   Sec-WebSocket-Protocol: sub2api-admin, jwt.<token>
		if isWebSocketUpgradeRequest(c) {
			if token := extractJWTFromWebSocketSubprotocol(c); token != "" {
				if !validateJWTForAdmin(c, token, authService, userService, settingService, auditService) {
					return
				}
				c.Next()
				return
			}
		}

		// 检查 x-api-key header（Admin API Key 认证）
		apiKey := c.GetHeader("x-api-key")
		if apiKey != "" {
			if strings.HasPrefix(apiKey, "adm_sc_") {
				authenticateScopedAdminRequest(c, apiKey, settingService, userService, auditService)
				return
			}
			if strings.Contains(c.FullPath(), "/settings/admin-api-key") {
				AbortWithError(c, 403, "FORBIDDEN", "仅 JWT 管理员可管理密钥")
				recordAdminKeyRequest(c, auditService, nil)
				return
			}

			if !validateAdminAPIKey(c, apiKey, settingService, userService) {
				return
			}
			c.Next()
			return
		}

		// 检查 Authorization header（JWT 认证）
		authHeader := c.GetHeader("Authorization")
		if authHeader != "" {
			parts := strings.SplitN(authHeader, " ", 2)
			if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
				token := strings.TrimSpace(parts[1])
				if token == "" {
					AbortWithError(c, 401, "UNAUTHORIZED", "Authorization required")
					return
				}
				if !validateJWTForAdmin(c, token, authService, userService, settingService, auditService) {
					return
				}
				c.Next()
				return
			}
		}

		// 无有效认证信息
		AbortWithError(c, 401, "UNAUTHORIZED", "Authorization required")
	}
}

func isWebSocketUpgradeRequest(c *gin.Context) bool {
	if c == nil || c.Request == nil {
		return false
	}
	// RFC6455 handshake uses:
	//   Connection: Upgrade
	//   Upgrade: websocket
	upgrade := strings.ToLower(strings.TrimSpace(c.GetHeader("Upgrade")))
	if upgrade != "websocket" {
		return false
	}
	connection := strings.ToLower(c.GetHeader("Connection"))
	return strings.Contains(connection, "upgrade")
}

func extractJWTFromWebSocketSubprotocol(c *gin.Context) string {
	if c == nil {
		return ""
	}
	raw := strings.TrimSpace(c.GetHeader("Sec-WebSocket-Protocol"))
	if raw == "" {
		return ""
	}

	// The header is a comma-separated list of tokens. We reserve the prefix "jwt."
	// for carrying the admin JWT.
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if strings.HasPrefix(p, "jwt.") {
			token := strings.TrimSpace(strings.TrimPrefix(p, "jwt."))
			if token != "" {
				return token
			}
		}
	}
	return ""
}

func isVideoTaskListRequest(c *gin.Context) bool {
	return c.Request.Method == http.MethodGet && c.FullPath() == "/api/v1/admin/video-tasks"
}

// validateAdminAPIKey 验证管理员 API Key
func validateAdminAPIKey(
	c *gin.Context,
	key string,
	settingService *service.SettingService,
	userService *service.UserService,
) bool {
	storedKey, err := settingService.GetAdminAPIKey(c.Request.Context())
	if err != nil {
		AbortWithError(c, 500, "INTERNAL_ERROR", "Internal server error")
		return false
	}

	// 未配置或不匹配，统一返回相同错误（避免信息泄露）
	if storedKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(storedKey)) != 1 {
		AbortWithError(c, 401, "INVALID_ADMIN_KEY", "Invalid admin API key")
		return false
	}

	// 获取真实的管理员用户
	var admin *service.User
	if isVideoTaskListRequest(c) {
		admin, _, err = userService.GetVideoTaskAdmin(c.Request.Context(), nil, false)
	} else {
		admin, err = userService.GetFirstAdmin(c.Request.Context())
	}
	if err != nil {
		AbortWithError(c, 500, "INTERNAL_ERROR", "No admin user found")
		return false
	}

	c.Set(string(ContextKeyUser), AuthSubject{
		UserID:      admin.ID,
		Concurrency: admin.Concurrency,
	})
	c.Set(string(ContextKeyUserRole), admin.Role)
	c.Set(ContextKeyAuthEmail, admin.Email)
	c.Set("auth_method", "admin_api_key")
	return true
}

// validateJWTForAdmin 验证 JWT 并检查管理员权限
func validateJWTForAdmin(
	c *gin.Context,
	token string,
	authService *service.AuthService,
	userService *service.UserService,
	settingService *service.SettingService,
	auditService *service.AuditLogService,
) bool {
	// 验证 JWT token
	claims, err := authService.ValidateToken(token)
	if err != nil {
		if errors.Is(err, service.ErrTokenExpired) {
			AbortWithError(c, 401, "TOKEN_EXPIRED", "Token has expired")
			return false
		}
		AbortWithError(c, 401, "INVALID_TOKEN", "Invalid token")
		return false
	}

	// The video list only needs authorization fields and the existing
	// session option. Other admin routes keep using the profile lookup.
	var user *service.User
	var bindingEnabled bool
	videoList := isVideoTaskListRequest(c)
	if videoList {
		user, bindingEnabled, err = userService.GetVideoTaskAdmin(c.Request.Context(), &claims.UserID, true)
	} else {
		user, err = userService.GetByID(c.Request.Context(), claims.UserID)
	}
	if err != nil {
		if errors.Is(err, service.ErrUserNotFound) {
			AbortWithError(c, 401, "USER_NOT_FOUND", "User not found")
		} else {
			AbortWithError(c, 500, "INTERNAL_ERROR", "Failed to load user")
		}
		return false
	}

	// 检查用户状态
	if !user.IsActive() {
		AbortWithError(c, 401, "USER_INACTIVE", "User account is not active")
		return false
	}

	// 显式撤销或凭据变更后，旧版本令牌均不可继续使用。
	if claims.TokenVersion != user.TokenVersion {
		AbortWithError(c, 401, "TOKEN_REVOKED", "Token has been revoked")
		return false
	}

	// 会话绑定校验：IP/UA 任一变化即撤销会话（功能可在系统设置中关闭）
	if videoList {
		if bindingEnabled && settingService != nil && !enforceEnabledSessionBinding(c, authService, auditService, claims) {
			return false
		}
	} else if !enforceSessionBinding(c, authService, settingService, auditService, claims) {
		return false
	}

	// 检查管理员权限
	if !user.IsAdmin() {
		AbortWithError(c, 403, "FORBIDDEN", "Admin access required")
		return false
	}

	c.Set(string(ContextKeyUser), AuthSubject{
		UserID:      user.ID,
		Concurrency: user.Concurrency,
	})
	c.Set(string(ContextKeyUserRole), user.Role)
	c.Set(ContextKeyAuthEmail, user.Email)
	c.Set(ContextKeySessionID, claims.SessionID)
	c.Set(string(ContextKeyAccessTokenVersion), claims.TokenVersion)
	c.Set("auth_method", "jwt")

	return true
}

// 每次请求查库，未登记的管理动作默认拒绝。
func authenticateScopedAdminRequest(c *gin.Context, key string, settings *service.SettingService, users *service.UserService, audit *service.AuditLogService) {
	if settings == nil || users == nil {
		AbortWithError(c, 401, "INVALID_ADMIN_KEY", "Invalid admin API key")
		recordAdminKeyRequest(c, audit, nil)
		return
	}
	configAudit := &service.ScopedConfigAudit{}
	c.Set("scoped_config_audit", configAudit)
	c.Request = c.Request.WithContext(service.WithScopedConfigAudit(c.Request.Context(), configAudit))
	item, err := settings.AuthenticateScopedAdminKey(c.Request.Context(), key, SecurityClientIP(c))
	defer func() { recordAdminKeyRequest(c, audit, item) }()
	if err != nil {
		if item != nil {
			c.Set("admin_key_denial_reason", item.DenialReason)
		}
		AbortWithError(c, 401, "INVALID_ADMIN_KEY", "Invalid admin API key")
		return
	}
	var user *service.User
	if isVideoTaskListRequest(c) {
		user, _, err = users.GetVideoTaskAdmin(c.Request.Context(), &item.CreatedBy, false)
	} else {
		user, err = users.GetByID(c.Request.Context(), item.CreatedBy)
	}
	if err != nil || user == nil || !user.IsActive() || !user.IsAdmin() {
		AbortWithError(c, 401, "INVALID_ADMIN_KEY", "Invalid admin API key")
		return
	}
	principal := &adminaccess.Principal{KeyID: item.ID, KeyName: item.Name, CreatorID: item.CreatedBy, Policy: item.Policy}
	c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
	c.Set(string(ContextKeyUser), AuthSubject{UserID: user.ID, Concurrency: user.Concurrency})
	c.Set(string(ContextKeyUserRole), user.Role)
	c.Set(ContextKeyAuthEmail, user.Email)
	c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
	c.Set(auditCtxKeySkip, true)
	accountFullAccess := !item.Policy.FullAccess && item.Policy.HasAccountFullScope() && adminaccess.IsAccountDomain(c.Request.Context()) && c.GetHeader("X-Admin-Account-Contract") == "standard"
	domain := adminaccess.Domain(c.Request.Context())
	groupID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
	if parseErr != nil {
		groupID = 0
	}
	operationAccess := item.Policy.AllowsDomain(domain, groupID)
	routeAccess := adminaccess.RouteAllowed(item.Policy, c.Request.Method, c.FullPath())
	// A registered account operation must resolve an account, never a standalone
	// credential exchange. Keep existing granular handlers for their own routes.
	groupAccount := !routeAccess && !item.Policy.FullAccess && item.Policy.HasGroups() && adminaccess.IsAccountDomain(c.Request.Context()) && (domain == 0 && groupID > 0 || domain == adminaccess.AccountBatch)
	if groupAccount && !accountFullAccess {
		c.Request = c.Request.WithContext(adminaccess.WithGroupAccountContract(c.Request.Context()))
	}
	if strings.Contains(c.FullPath(), "/settings/admin-api-key") || (!operationAccess && !accountFullAccess && !groupAccount && !routeAccess) {
		c.Set("admin_key_denial_reason", "permission_denied")
		AbortWithError(c, 403, "FORBIDDEN", "管理密钥未获此操作权限")
		return
	}
	if accountFullAccess {
		c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(c.Request.Context()))
	}
	c.Next()
}
func recordAdminKeyRequest(c *gin.Context, audit *service.AuditLogService, item *service.ScopedAdminKey) {
	if audit == nil {
		return
	}
	entry := &service.AuditLog{CreatedAt: time.Now().UTC(), AuthMethod: service.AuditAuthMethodAdminAPIKey, Action: "admin.api_key.request", Method: c.Request.Method, Path: c.Request.URL.Path, StatusCode: c.Writer.Status(), ClientIP: SecurityClientIP(c), UserAgent: c.Request.UserAgent()}
	if item != nil {
		entry.Extra = map[string]any{"admin_key_id": item.ID, "admin_key_name": item.Name, "full_access": item.Policy.FullAccess, "account_full_access": adminaccess.AccountFullAccessFromContext(c.Request.Context())}
		uid := item.CreatedBy
		entry.ActorUserID = &uid
	}
	if reason := c.GetString("admin_key_denial_reason"); reason != "" {
		if entry.Extra == nil {
			entry.Extra = map[string]any{}
		}
		entry.Extra["denial_reason"] = reason
	}
	if value, ok := c.Get("scoped_config_audit"); ok {
		if summary, ok := value.(*service.ScopedConfigAudit); ok && (len(summary.Changes) > 0 || len(summary.FailedIDs) > 0 || summary.Operation != nil) {
			if entry.Extra == nil {
				entry.Extra = map[string]any{}
			}
			entry.Extra["configuration_changes"] = summary
		}
	}
	audit.Record(entry)
}
