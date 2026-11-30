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
	if h.isSimpleMode() || adminaccess.RestrictedFromContext(ctx) != nil {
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
