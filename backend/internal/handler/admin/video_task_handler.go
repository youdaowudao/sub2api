package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type VideoTaskHandler struct {
	repo  service.VideoRelayRepository
	relay *service.VideoRelayService
	cfg   *config.Config
}

func NewVideoTaskHandler(repo service.VideoRelayRepository, relay *service.VideoRelayService, cfg *config.Config) *VideoTaskHandler {
	return &VideoTaskHandler{repo: repo, relay: relay, cfg: cfg}
}

func (h *VideoTaskHandler) List(c *gin.Context) {
	page, pageSize := response.ParsePagination(c)
	pageSize = min(pageSize, 200)
	filter := service.VideoRelayAdminFilter{
		Status:          c.Query("status"),
		TaskID:          c.Query("task_id"),
		HideChargeCheck: h.cfg != nil && h.cfg.RunMode == config.RunModeSimple,
	}
	switch filter.Status {
	case "", "processing", "confirmation", "completed", "failed":
	default:
		response.BadRequest(c, "Invalid status")
		return
	}
	if filter.TaskID != "" && !service.ValidVideoRelayTaskID(filter.TaskID) {
		response.BadRequest(c, "Invalid task_id")
		return
	}
	if raw, present := c.GetQuery("user_id"); present {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		if err != nil || id <= 0 {
			response.BadRequest(c, "Invalid user_id")
			return
		}
		filter.UserID = id
	}
	if raw, present := c.GetQuery("risk_only"); present {
		switch raw {
		case "true":
			filter.RiskOnly = true
		case "false":
		default:
			response.BadRequest(c, "Invalid risk_only")
			return
		}
	}
	tasks, total, err := h.repo.ListAdmin(c.Request.Context(), filter, (page-1)*pageSize, pageSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if h.cfg != nil && h.cfg.RunMode == config.RunModeSimple {
		for i := range tasks {
			tasks[i].UpstreamCost, tasks[i].Profit, tasks[i].UpstreamChargeCheck = nil, nil, nil
		}
	}
	response.Paginated(c, tasks, total, page, pageSize)
}

// The POST is registered on the existing full administrator middleware chain;
// the special authentication/compliance exceptions are for the original GET only.
func (h *VideoTaskHandler) CheckUpstreamCharge(c *gin.Context) {
	if h.cfg == nil || h.cfg.RunMode != config.RunModeStandard {
		response.Forbidden(c, "Upstream charge verification is only available in standard mode.")
		return
	}
	taskID := c.Param("task_id")
	if !service.ValidVideoRelayTaskID(taskID) {
		response.BadRequest(c, "Invalid task_id")
		return
	}
	if h.relay == nil {
		response.Error(c, http.StatusServiceUnavailable, "Upstream charge verification is temporarily unavailable. Please retry later.")
		return
	}
	result, err := h.relay.CheckUpstreamCharge(c.Request.Context(), taskID)
	switch {
	case errors.Is(err, service.ErrVideoRelayNotFound):
		response.NotFound(c, "No eligible refunded video task was found. Refresh the list.")
	case errors.Is(err, service.ErrVideoRelayChargeChanged):
		response.Error(c, http.StatusConflict, "Task or verification changed while checking. Refresh before retrying.")
	case err != nil:
		response.Error(c, http.StatusServiceUnavailable, "Upstream charge verification could not be saved or loaded. Please refresh and retry later.")
	default:
		response.Success(c, result)
	}
}
