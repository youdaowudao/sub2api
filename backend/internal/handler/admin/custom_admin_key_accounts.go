package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func scopedAdminAccountDTO(a *service.Account, p adminaccess.Policy) gin.H {
	resource := adminaccess.Account{ID: a.ID, Type: a.Type, Platform: a.Platform, GroupIDs: a.GroupIDs}
	groups := []int64{}
	for _, g := range a.GroupIDs {
		if p.AllowsGroup("accounts.read", resource, g) {
			groups = append(groups, g)
		}
	}
	result := gin.H{"id": a.ID, "name": a.Name, "notes": a.Notes, "platform": a.Platform, "type": a.Type, "status": a.Status, "schedulable": a.Schedulable, "concurrency": a.Concurrency, "priority": a.Priority, "group_ids": groups, "expires_at": a.ExpiresAt, "rate_limit_reset_at": a.RateLimitResetAt, "overload_until": a.OverloadUntil, "temp_unschedulable_until": a.TempUnschedulableUntil}
	// 兼容原账户读取结构，仅返回模型映射，凭证及扩展字段继续脱敏。
	if p.AllowsAccount("accounts.read", resource) {
		mapping := map[string]string{}
		switch raw := a.Credentials["model_mapping"].(type) {
		case map[string]string:
			for source, target := range raw {
				mapping[source] = target
			}
		case map[string]any:
			for source, target := range raw {
				if value, ok := target.(string); ok {
					mapping[source] = value
				}
			}
		}
		result["credentials"] = gin.H{"model_mapping": mapping}
	}
	if p.AllowsAccount("accounts.identity.read", resource) {
		credentials, _ := result["credentials"].(gin.H)
		if credentials == nil {
			credentials = gin.H{}
		}
		for _, key := range []string{"email", "plan_type", "subscription_expires_at"} {
			if value, ok := a.Credentials[key].(string); ok {
				credentials[key] = value
			}
		}
		result["credentials"] = credentials
		// 保留两处邮箱供调用方检查一致性，禁止回传其他扩展字段。
		extra := gin.H{}
		if value, ok := a.Extra["email"].(string); ok {
			extra["email"] = value
		}
		result["extra"] = extra
		result["created_at"] = a.CreatedAt
	}
	if p.AllowsAccount("accounts.usage.read", resource) {
		extra, _ := result["extra"].(gin.H)
		if extra == nil {
			extra = gin.H{}
		}
		for _, key := range []string{"codex_usage_updated_at", "codex_7d_used_percent", "codex_7d_reset_at"} {
			if value, ok := a.Extra[key]; ok {
				extra[key] = value
			}
		}
		result["extra"] = extra
	}
	return result
}

func scopedAdminAccountConfigDTO(a *service.Account, p adminaccess.Policy, detail bool, simpleMode ...bool) (gin.H, bool) {
	resource := adminaccess.Account{ID: a.ID, Type: a.Type, Platform: a.Platform, GroupIDs: a.GroupIDs}
	old := p.AllowsAccount("accounts.read", resource)
	config := p.AllowsAccount("accounts.config.read", resource)
	if !old && !config {
		return nil, false
	}
	var out gin.H
	if old {
		out = scopedAdminAccountDTO(a, p)
		if detail && p.MayChangeAllGroups(a.GroupIDs) {
			if rpm, ok := a.Extra["base_rpm"]; ok {
				extra, _ := out["extra"].(gin.H)
				if extra == nil {
					extra = gin.H{}
				}
				extra["base_rpm"] = rpm
				out["extra"] = extra
			}
		}
	} else {
		out = gin.H{"id": a.ID, "name": a.Name, "platform": a.Platform, "type": a.Type, "status": a.Status, "schedulable": a.Schedulable}
	}
	if !config {
		return out, true
	}
	groups := []int64{}
	for _, g := range a.GroupIDs {
		if p.AllowsGroup("accounts.config.read", resource, g) || p.AllowsGroup("accounts.read", resource, g) {
			groups = append(groups, g)
		}
	}
	out["group_ids"] = groups
	credentials, _ := out["credentials"].(gin.H)
	if credentials == nil {
		credentials = gin.H{}
	}
	groupDetail := detail && slices.ContainsFunc(a.GroupIDs, p.HasGroupFull)
	for _, key := range []string{"model_mapping", "compact_model_mapping"} {
		if key == "compact_model_mapping" && !detail {
			continue
		}
		if groupDetail {
			mapping, order := service.ScopedGroupModelMapping(a.Credentials[key], a.Credentials[key+"_order"])
			if mapping != nil {
				credentials[key] = mapping
			} else {
				delete(credentials, key)
			}
			if order != nil {
				credentials[key+"_order"] = order
			}
			continue
		}
		mapping := map[string]string{}
		switch raw := a.Credentials[key].(type) {
		case map[string]string:
			for src, dst := range raw {
				mapping[src] = dst
			}
		case map[string]any:
			for src, dst := range raw {
				if v, ok := dst.(string); ok {
					mapping[src] = v
				} else if detail {
					return nil, false
				}
			}
		default:
			if detail && a.Credentials[key] != nil {
				return nil, false
			}
		}
		credentials[key] = mapping
		if detail {
			if value, present := a.Credentials[key+"_order"]; present {
				b, e := json.Marshal(value)
				var order []string
				if e != nil || adminaccess.DecodeStrictJSON(b, &order) != nil {
					return nil, false
				}
				credentials[key+"_order"] = order
			}
		}
	}
	if detail {
		for key, value := range map[string]any{"concurrency": a.Concurrency, "priority": a.Priority, "load_factor": a.LoadFactor, "expires_at": a.ExpiresAt, "auto_pause_on_expired": a.AutoPauseOnExpired, "rate_limit_reset_at": a.RateLimitResetAt, "overload_until": a.OverloadUntil, "temp_unschedulable_until": a.TempUnschedulableUntil} {
			out[key] = value
		}
		out["rate_multiplier"] = a.BillingRateMultiplier()
		out["openai_passthrough_model_filter"] = a.IsOpenAIPassthroughModelFilterEnabled()
		if a.Platform == service.PlatformOpenAI && a.Type == service.AccountTypeAPIKey {
			simple := len(simpleMode) > 0 && simpleMode[0]
			out["video_dedicated"] = a.HasOpenAIVideoRelaySettings()
			_, valid := a.OpenAIVideoRelaySettings()
			if groupDetail {
				cfg, safe := service.ScopedGroupVideoConfig(a, simple)
				endpoints, endpointsSafe := service.ScopedGroupVideoCapabilities(a)
				if safe || len(cfg) > 0 {
					credentials["openai_videos"] = cfg
				}
				if endpointsSafe {
					credentials["openai_capabilities"] = endpoints
				}
				valid = valid && safe && endpointsSafe
				out["video_dedicated"] = a.IsOpenAIVideoRelayDedicated()
			} else {
				cfg, safe := service.ScopedVideoConfigMode(a, simple)
				if !safe {
					return nil, false
				}
				credentials["openai_videos"] = cfg
				endpoints := []string{}
				if service.ScopedVideoEnabled(a) {
					endpoints = append(endpoints, "videos")
				}
				credentials["openai_capabilities"] = endpoints
			}
			out["video_settings_valid"] = valid
			out["video_supported"] = a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos)
			out["video_base_url_configured"] = strings.TrimSpace(a.GetCredential("base_url")) != ""
		}
	}
	out["credentials"] = credentials
	return out, true
}

// ScopedAdminKeyAccounts 在原处理器前完成独立授权和安全输出。
func (h *AccountHandler) ScopedAdminKeyAccounts(c *gin.Context) {
	ctx := c.Request.Context()
	if p := adminaccess.RestrictedFromContext(ctx); p != nil && adminaccess.IsAccountDomain(ctx) && adminaccess.Domain(ctx) == 0 {
		if !h.selectOperationsContract(c, p.Policy) {
			return
		}
	}
	principal := adminaccess.AccountRestrictedFromContext(c.Request.Context())
	if principal == nil {
		return
	}
	if adminaccess.Domain(c.Request.Context()) == adminaccess.VideoResource && adminaccess.VideoOperator(c.Request.Context()) {
		return
	}
	path := c.FullPath()
	if !strings.HasPrefix(path, "/api/v1/admin/accounts") {
		return
	}
	c.Abort()
	base := "/api/v1/admin/accounts"
	if path == base && c.Request.Method == "GET" && c.Query("include_window_stats") == "1" && !requireAdminStatsWindowAccess(c) {
		return
	}
	if path == base+"/video-pricing-preview" && c.Request.Method == "POST" {
		h.previewScopedVideoPricing(c)
		return
	}
	// 静态默认映射不读取任何账户；权限独立于账户查看及凭证写入。
	if path == base+"/antigravity/default-model-mapping" && c.Request.Method == "GET" {
		if !adminaccess.RouteAllowed(principal.Policy, c.Request.Method, path) {
			response.Error(c, 403, "默认模型读取未授权")
			return
		}
		h.GetAntigravityDefaultModelMapping(c)
		return
	}
	if path == base+"/import/codex-session" && c.Request.Method == "POST" {
		h.scopedAdminImportCodexSession(c)
		return
	}
	if h.scopedAdminStatistics(c) {
		return
	}
	api, ok := h.adminService.(service.ScopedAdminAccounts)
	if !ok {
		response.Error(c, 503, "受限账户服务不可用")
		return
	}
	ctx = c.Request.Context()
	if path == base && c.Request.Method == "GET" {
		page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
		size, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
		if page < 1 {
			page = 1
		}
		if size < 1 || size > 100 {
			size = 20
		}
		groupID := int64(0)
		// 空分组筛选与省略参数均表示不按分组筛选。
		if raw := c.Query("group"); raw != "" {
			var err error
			groupID, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || groupID < -1 {
				response.BadRequest(c, "分组筛选无效")
				return
			}
		}
		accounts, total, err := api.ScopedAdminList(ctx, pagination.PaginationParams{Page: page, PageSize: size}, c.Query("platform"), c.Query("type"), c.Query("status"), c.Query("search"), groupID)
		if err != nil {
			response.Error(c, 503, "账户查询失败")
			return
		}
		items := make([]gin.H, 0, len(accounts))
		for i := range accounts {
			if item, ok := scopedAdminAccountConfigDTO(&accounts[i], principal.Policy, false); ok {
				items = append(items, item)
			}
		}
		response.Paginated(c, items, total, page, size)
		return
	}
	id, _ := strconv.ParseInt(c.Param("id"), 10, 64)

	if (path == base+"/:id" || path == base+"/:id/models") && c.Request.Method == "GET" {
		a, err := h.adminService.GetAccount(ctx, id)
		resource := adminaccess.Account{ID: id, GroupIDs: accountGroupIDs(a), Type: accountType(a), Platform: accountPlatform(a)}
		old := principal.Policy.AllowsAccount("accounts.read", resource)
		config := path == base+"/:id" && principal.Policy.AllowsAccount("accounts.config.read", resource)
		if err == nil && a != nil && path == base+"/:id" && !config && principal.Policy.HasVideoFull() && service.VideoCostAccount(a) {
			var out gin.H
			if old {
				out = scopedAdminAccountDTO(a, principal.Policy)
			}
			writeVideoCostAccount(c, a, out, h.isSimpleMode())
			return
		}
		if err != nil || a == nil || (!old && !config) {
			response.Error(c, 404, "账户不存在")
			return
		}
		if path == base+"/:id/models" {
			h.respondAvailableModels(c, a)
			return
		}
		item, safe := scopedAdminAccountConfigDTO(a, principal.Policy, true, h.isSimpleMode())
		if !safe {
			response.Error(c, 409, "现有视频配置无法安全读取，请由管理员修正后重试")
			return
		}
		response.Success(c, item)
		return
	}
	if path == base+"/bulk-update" && c.Request.Method == "POST" {
		h.scopedAdminBulkUpdate(c, api)
		return
	}

	fields := map[string]json.RawMessage{}
	action := ""
	var run func(context.Context, *service.Account) (*service.Account, error)
	switch {
	case path == base && c.Request.Method == "POST":
		id = 0
		if raw, err := c.GetRawData(); err != nil || adminaccess.DecodeStrictJSON(raw, &fields) != nil || fields == nil {
			response.Error(c, 400, "请求格式无效")
			return
		}
	case path == base+"/:id" && c.Request.Method == "PUT":
		raw, err := c.GetRawData()
		if err != nil || json.NewDecoder(bytes.NewReader(raw)).Decode(&fields) != nil || len(fields) == 0 ||
			((fields["model_mapping_patch"] != nil || fields["compact_model_mapping_patch"] != nil || fields["video_settings_patch"] != nil) && adminaccess.DecodeStrictJSON(raw, &fields) != nil) {
			response.Error(c, 400, "请求格式无效")
			return
		}
	case path == base+"/:id" && c.Request.Method == "DELETE":
		action = "accounts.delete"
	case path == base+"/:id/schedulable" && c.Request.Method == "POST":
		if c.ShouldBindJSON(&fields) != nil || len(fields) != 1 || fields["schedulable"] == nil {
			response.Error(c, 400, "仅支持 schedulable 字段")
			return
		}
	case path == base+"/:id/clear-error" && c.Request.Method == "POST":
		action = "accounts.recover"
	case path == base+"/:id/refresh" && c.Request.Method == "POST":
		action = "accounts.refresh"
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		a, err := h.adminService.GetAccount(ctx, id)
		if err != nil || a == nil || !principal.Policy.AllowsAccount(action, adminaccess.Account{ID: id, GroupIDs: accountGroupIDs(a), Type: accountType(a), Platform: accountPlatform(a)}) {
			response.Error(c, 404, "账户不存在")
			return
		}

		run = func(txctx context.Context, a *service.Account) (*service.Account, error) {
			updated, _, err := h.refreshSingleAccount(txctx, a)
			if err != nil {
				code := infraerrors.Code(err)
				if code != 400 && code != 403 && code != 404 && code != 409 && code != 503 {
					return nil, infraerrors.New(502, "SCOPED_REFRESH_FAILED", "上游刷新失败")
				}
			}
			return updated, err
		}
	default:
		response.Error(c, 403, "此账户操作未开放给受限管理密钥")
		return
	}
	if id <= 0 && path != base {
		response.Error(c, 400, "账户 ID 无效")
		return
	}
	a, err := api.ScopedAdminWrite(ctx, id, action, fields, run)
	if err != nil {
		scopedAdminAccountError(c, err)
		return
	}
	if id > 0 && (fields["credentials"] != nil || fields["model_mapping_patch"] != nil || fields["compact_model_mapping_patch"] != nil || fields["video_settings_patch"] != nil) {
		h.invalidateScopedAccountToken(ctx, a)
	}
	response.Success(c, gin.H{"id": a.ID, "status": a.Status})
}
func accountGroupIDs(a *service.Account) []int64 {
	if a == nil {
		return nil
	}
	return a.GroupIDs
}
func accountType(a *service.Account) string {
	if a == nil {
		return ""
	}
	return a.Type
}
func accountPlatform(a *service.Account) string {
	if a == nil {
		return ""
	}
	return a.Platform
}

func scopedAdminAccountError(c *gin.Context, err error) {
	code, message := scopedAdminAccountErrorDetails(err)
	response.Error(c, code, message)
}

func scopedAdminAccountErrorDetails(err error) (int, string) {
	code := infraerrors.Code(err)
	message := "账户服务暂不可用"
	switch code {
	case 400:
		message = "请求参数无效"
		switch infraerrors.Reason(err) {
		case "SCOPED_ACCOUNT_CONFIG_INVALID":
			message = "模型或视频配置无效；请核对提交字段，本次未保存"
		case "INVALID_OPENAI_VIDEO_SETTINGS":
			message = "视频规格无效或成本规则无效，请核对规格、继承关系及价格区间；本次未保存"
		case "INVALID_OPENAI_VIDEO_ACCOUNT":
			message = "视频端点仅适用于已配置接入地址的 OpenAI API Key 账号；本次未保存"
		case "VIDEO_SETTINGS_UNSUPPORTED_MODE":
			message = "当前运行模式不支持修改多端点视频配置，本次未保存"
		}
	case 403:
		message = "操作未授权"
	case 404:
		message = "账户不存在"
	case 409:
		message = "账户正在处理，请稍后重试"
		if infraerrors.Reason(err) == "SCOPED_ACCOUNT_CONFIG_STORED" {
			message = "现有配置包含无法安全保留的字段，本次未保存。请由管理员修正后重试"
		}
	case 502:
		message = "上游刷新失败"
	default:
		code = 503
	}
	return code, message
}

// scopedAdminBulkUpdate 沿用旧批量接口与结果结构，每个账户仍走锁内逐字段验权。
func (h *AccountHandler) scopedAdminBulkUpdate(c *gin.Context, api service.ScopedAdminAccounts) {
	var fields map[string]json.RawMessage
	if c.ShouldBindJSON(&fields) != nil || fields == nil {
		response.Error(c, 400, "请求格式无效")
		return
	}
	var ids []int64
	if json.Unmarshal(fields["account_ids"], &ids) != nil || len(ids) == 0 || len(ids) > 100 {
		response.Error(c, 400, "请明确指定 1 至 100 个账户 ID")
		return
	}
	delete(fields, "account_ids")
	for _, key := range []string{"model_mapping_patch", "compact_model_mapping_patch", "video_settings_patch"} {
		if fields[key] != nil {
			response.BadRequest(c, "模型及视频配置补丁仅支持单个账户")
			return
		}
	}
	// 不把全站筛选条件传给原批量服务，以免绕开账户范围。
	if _, exists := fields["filters"]; exists || len(fields) == 0 {
		response.Error(c, 400, "受限批量更新须明确指定账户及修改字段")
		return
	}
	uniqueIDs := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			response.Error(c, 400, "账户 ID 无效")
			return
		}
		if !slices.Contains(uniqueIDs, id) {
			uniqueIDs = append(uniqueIDs, id)
		}
	}
	result := service.BulkUpdateAccountsResult{SuccessIDs: []int64{}, FailedIDs: []int64{}, Results: []service.BulkUpdateAccountResult{}}
	for _, id := range uniqueIDs {
		account, err := api.ScopedAdminWrite(c.Request.Context(), id, "", fields, nil)
		item := service.BulkUpdateAccountResult{AccountID: id, Success: err == nil}
		if err != nil {
			_, item.Error = scopedAdminAccountErrorDetails(err)
			service.RecordScopedConfigFailure(c.Request.Context(), id)
			result.Failed++
			result.FailedIDs = append(result.FailedIDs, id)
		} else {
			if fields["credentials"] != nil {
				h.invalidateScopedAccountToken(c.Request.Context(), account)
			}
			result.Success++
			result.SuccessIDs = append(result.SuccessIDs, id)
		}
		result.Results = append(result.Results, item)
	}
	response.Success(c, result)
}

// 凭证写入必须在数据库提交成功后清理令牌缓存，回滚不能发布旧状态。
func (h *AccountHandler) invalidateScopedAccountToken(ctx context.Context, account *service.Account) {
	if h.tokenCacheInvalidator == nil || account == nil {
		return
	}
	service.AfterAccountCommit(ctx, func(committed context.Context) {
		_ = h.tokenCacheInvalidator.InvalidateToken(committed, account)
	})
}

// Decide the contract before Abort. A group-only key may use either the
// ordinary form or the legacy partial patch without changing request headers.
func (h *AccountHandler) selectOperationsContract(c *gin.Context, p adminaccess.Policy) bool {
	ctx := c.Request.Context()
	const base = "/api/v1/admin/accounts"
	path := c.FullPath()
	if !p.HasGroups() && !p.HasVideoFull() {
		return true
	}
	if path == base+"/video-pricing-preview" && adminaccess.AccountFullAccessFromContext(ctx) {
		raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, videoPricingPreviewBodyLimit))
		if err != nil {
			c.Abort()
			response.Error(c, 413, "无法读取视频价格预览，请减少型号后重试")
			return false
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(raw))
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil && fields["account_id"] != nil {
			c.Request = c.Request.WithContext(adminaccess.WithoutStandardAccountContract(ctx))
		}
		return true
	}
	if path != base+"/:id" || c.Request.Method != "PUT" {
		if p.HasGroups() && path == base && c.Request.Method == "POST" && !adminaccess.AccountFullAccessFromContext(ctx) {
			return h.selectCreateContract(c, p)
		}
		return true
	}
	raw, err := c.GetRawData()
	var fields map[string]json.RawMessage
	if err != nil || adminaccess.DecodeStrictJSON(raw, &fields) != nil || len(fields) == 0 {
		c.Abort()
		response.BadRequest(c, "账号参数无效，本次未保存")
		return false
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	if len(fields) == 1 && fields["group_ids"] != nil && p.HasGroups() && adminaccess.AccountFullAccessFromContext(ctx) {
		c.Request = c.Request.WithContext(service.WithGroupBindingOnly(ctx))
		return true
	}
	if fields["video_settings_patch"] != nil || fields["model_mapping_patch"] != nil || fields["compact_model_mapping_patch"] != nil || fields["proxy_mode"] != nil || fields["random_proxy"] != nil || fields["schedulable"] != nil || len(fields) == 1 && fields["group_ids"] != nil && !adminaccess.AccountFullAccessFromContext(ctx) {
		c.Request = c.Request.WithContext(adminaccess.WithoutStandardAccountContract(ctx))
		return true
	}
	if !p.HasGroups() || adminaccess.AccountFullAccessFromContext(ctx) {
		return true
	}
	if c.GetHeader("X-Admin-Account-Contract") == "standard" || ordinaryAccountForm(fields) {
		c.Request = c.Request.WithContext(adminaccess.WithGroupAccountContract(ctx))
	}
	return true
}

func ordinaryAccountForm(fields map[string]json.RawMessage) bool {
	for _, name := range []string{"type", "extra", "preserve_model_mapping", "confirm_mixed_channel_risk", "upstream_billing_probe_enabled", "upstream_billing_group_sync_enabled", "upstream_billing_rate_sync_enabled"} {
		if fields[name] != nil {
			return true
		}
	}
	return false
}

func (h *AccountHandler) selectCreateContract(c *gin.Context, p adminaccess.Policy) bool {
	raw, err := c.GetRawData()
	var fields map[string]json.RawMessage
	if err != nil || adminaccess.DecodeStrictJSON(raw, &fields) != nil || len(fields) == 0 {
		c.Abort()
		response.BadRequest(c, "账号参数无效，本次未保存")
		return false
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(raw))
	var targets []int64
	if json.Unmarshal(fields["group_ids"], &targets) != nil || !p.MayChangeAllGroups(targets) {
		return true
	}
	if fields["video_settings_patch"] == nil && fields["model_mapping_patch"] == nil && fields["compact_model_mapping_patch"] == nil && fields["schedulable"] == nil && fields["proxy_mode"] == nil && fields["random_proxy"] == nil {
		c.Request = c.Request.WithContext(adminaccess.WithGroupAccountContract(c.Request.Context()))
	}
	return true
}

func writeVideoCostAccount(c *gin.Context, a *service.Account, out gin.H, simple bool) {
	cfg, safe := service.ScopedVideoConfigMode(a, simple)
	if !safe {
		response.Error(c, 409, "现有视频配置无法安全读取")
		return
	}
	if out == nil {
		out = gin.H{"id": a.ID}
	}
	credentials, _ := out["credentials"].(gin.H)
	if credentials == nil {
		credentials = gin.H{}
		out["credentials"] = credentials
	}
	credentials["openai_videos"] = cfg
	response.Success(c, out)
}
