package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const videoPricingPreviewBodyLimit = 2 << 20

// PreviewVideoPricing reads public prices for the current, unsaved video draft.
// The ordinary account create/update handlers remain the only save path.
func (h *AccountHandler) PreviewVideoPricing(c *gin.Context) {
	ctx := c.Request.Context()
	if h.isSimpleMode() || adminaccess.AccountRestrictedFromContext(ctx) != nil {
		response.ErrorWithDetails(c, http.StatusForbidden, "Public cost preview requires a full administrator in standard mode.", "VIDEO_PRICING_FORBIDDEN", nil)
		return
	}
	var req service.VideoPricingPreviewRequest
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, videoPricingPreviewBodyLimit))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&req)
	if err == nil {
		var trailing any
		if err = decoder.Decode(&trailing); err == io.EOF {
			err = nil
		} else if err == nil {
			err = errors.New("multiple JSON values")
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			response.ErrorWithDetails(c, http.StatusRequestEntityTooLarge, "Select fewer models for a preview. No costs were changed.", "VIDEO_PRICING_PREVIEW_LIMIT", nil)
		} else {
			response.ErrorWithDetails(c, http.StatusBadRequest, "Invalid video pricing draft. No costs were changed.", "VIDEO_PRICING_INVALID_DRAFT", nil)
		}
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"requested_count": len(req.Models)})
	prepared, err := service.PrepareVideoPricingPreview(req)
	if err != nil {
		writeVideoPricingPreviewError(c, err)
		return
	}
	if h.accountTestService == nil {
		response.ErrorWithDetails(c, http.StatusServiceUnavailable, "Public price preview is unavailable.", "VIDEO_PRICING_UNAVAILABLE", nil)
		return
	}
	var proxyURL string
	if req.ProxyID != nil {
		proxy, err := h.adminService.GetProxy(ctx, *req.ProxyID)
		if err != nil || proxy == nil || !proxy.IsActive() || proxy.IsExpired(time.Now()) {
			response.ErrorWithDetails(c, http.StatusBadRequest, "The selected proxy is not available. No costs were changed.", "VIDEO_PRICING_PROXY_UNAVAILABLE", nil)
			return
		}
		proxyURL = proxy.URL()
	}
	result, err := h.accountTestService.PreviewVideoPricing(ctx, prepared, proxyURL)
	if err != nil {
		writeVideoPricingPreviewError(c, err)
		return
	}
	middleware.SetAuditExtra(c, map[string]any{"result": "previewed"})
	response.Success(c, result)
}

func writeVideoPricingPreviewError(c *gin.Context, err error) {
	status, detail := infraerrors.ToHTTP(err)
	// Only the service's fixed error reasons/messages are exposed, not transport errors.
	middleware.SetAuditExtra(c, map[string]any{"error_code": detail.Reason})
	response.ErrorWithDetails(c, status, detail.Message, detail.Reason, detail.Metadata)
}

func (h *AccountHandler) previewScopedVideoPricing(c *gin.Context) {
	ctx := c.Request.Context()
	p := adminaccess.AccountRestrictedFromContext(ctx)
	if p == nil || h.isSimpleMode() || !p.Policy.HasVideoFull() && len(p.Policy.RulesFor("accounts.video_cost.preview")) == 0 {
		response.Forbidden(c, "未授权或当前模式不支持视频成本预览")
		return
	}
	var req service.ScopedVideoPricingPreviewRequest
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, videoPricingPreviewBodyLimit))
	if err != nil || adminaccess.DecodeStrictJSON(raw, &req) != nil || req.AccountID <= 0 {
		response.BadRequest(c, "视频成本预览请求无效；未修改成本")
		return
	}
	account, err := h.adminService.GetAccount(ctx, req.AccountID)
	if err != nil || account == nil || (!p.Policy.HasVideoFull() || !service.VideoCostAccount(account)) && !p.Policy.AllowsAccount("accounts.video_cost.preview", adminaccess.Account{ID: account.ID, Type: account.Type, Platform: account.Platform, GroupIDs: account.GroupIDs}) {
		response.NotFound(c, "账户不存在")
		return
	}
	op := service.ScopedVideoOperationAudit{Action: "preview", AccountID: account.ID, ModelCount: len(req.Models), Outcome: "failed"}
	defer func() { service.RecordScopedVideoOperation(ctx, op) }()
	prepared, err := service.PrepareScopedVideoPricingPreview(account, req)
	if err != nil {
		code := infraerrors.Reason(err)
		op.Reason = code
		status := infraerrors.Code(err)
		if status < 400 || status > 599 {
			status = 400
		}
		response.ErrorWithDetails(c, status, "视频价格预览参数或账号配置无效；未修改成本", code, nil)
		return
	}
	if h.accountTestService == nil {
		op.Reason = "VIDEO_PRICING_UNAVAILABLE"
		response.Error(c, 503, "成本预览暂不可用；未修改成本")
		return
	}
	var proxyURL string
	if account.ProxyID != nil {
		if account.Proxy == nil || !account.Proxy.IsActive() || account.Proxy.IsExpired(time.Now()) {
			op.Reason = "VIDEO_PRICING_PROXY_UNAVAILABLE"
			response.BadRequest(c, "账号代理不可用；未修改成本")
			return
		}
		proxyURL = account.Proxy.URL()
	}
	result, err := h.accountTestService.PreviewVideoPricing(ctx, prepared, proxyURL)
	if err != nil {
		op.Reason = infraerrors.Reason(err)
		status := infraerrors.Code(err)
		if status < 400 || status > 599 {
			status = 503
		}
		response.ErrorWithDetails(c, status, "上游公开价格不可用或不受支持；未修改成本", op.Reason, nil)
		return
	}
	op.Outcome = "previewed"
	response.Success(c, result)
}
