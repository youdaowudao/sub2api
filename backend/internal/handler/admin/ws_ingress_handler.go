package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// UpdateWSIngressSettings only saves the dedicated WS settings row, using
// the existing authenticated administrator route and audit middleware.
func (h *SettingHandler) UpdateWSIngressSettings(c *gin.Context) {
	if h == nil || h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "WebSocket ingress settings unavailable")
		return
	}
	var raw, trailing json.RawMessage
	decoder := json.NewDecoder(c.Request.Body)
	if err := decoder.Decode(&raw); err != nil {
		response.BadRequest(c, "Invalid WebSocket ingress settings object")
		return
	}
	if err := decoder.Decode(&trailing); err != io.EOF {
		response.BadRequest(c, "Invalid WebSocket ingress settings object")
		return
	}
	overrides, err := service.DecodeWSIngressOverrides(raw, true)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.opsService.SaveWSIngressSettings(c.Request.Context(), overrides)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrWSIngressSettingsInvalid):
			response.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrWSIngressSettingsNotApplied):
			response.Error(c, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, service.ErrWSIngressSettingsUnavailable):
			response.Error(c, http.StatusServiceUnavailable, "WebSocket ingress settings unavailable")
		default:
			response.Error(c, http.StatusInternalServerError, "Could not save WebSocket ingress settings; settings were not changed")
		}
		return
	}
	response.Success(c, view)
}

// GetWSIngressRuntime reads only the local process, independently of the
// monitoring module's enable switch. It does not query usage or Redis.
func (h *OpsHandler) GetWSIngressRuntime(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if h == nil || h.opsService == nil {
		response.Error(c, http.StatusServiceUnavailable, "WebSocket ingress runtime unavailable")
		return
	}
	view, err := h.opsService.WSIngressRuntimeStatus()
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "WebSocket ingress runtime unavailable")
		return
	}
	response.Success(c, view)
}
