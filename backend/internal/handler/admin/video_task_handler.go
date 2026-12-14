package admin

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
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
	include, hasInclude := c.GetQuery("include_upstream_diagnostic")
	if hasInclude {
		c.Header("Cache-Control", "no-store")
		if adminaccess.RestrictedFromContext(c.Request.Context()) != nil && !adminaccess.VideoOperator(c.Request.Context()) {
			response.Forbidden(c, "未授权读取上游异常详情")
			return
		}
		params := c.Request.URL.Query()
		valid := include == "true" && len(params["include_upstream_diagnostic"]) == 1 && len(params["task_id"]) == 1 && service.ValidVideoRelayTaskID(c.Query("task_id"))
		for key, values := range params {
			if len(values) != 1 {
				valid = false
			}
			switch key {
			case "include_upstream_diagnostic", "task_id", "timezone":
			case "page":
				valid = valid && values[0] == "1"
			case "page_size":
				valid = valid && values[0] == "20"
			default:
				valid = false
			}
		}
		if !valid {
			response.BadRequest(c, "上游异常详情需要单个有效任务号和第一页20条")
			return
		}
	}
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil && !adminaccess.GlobalVideo(c.Request.Context()) {
		h.listScoped(c)
		return
	}
	page, pageSize := response.ParsePagination(c)
	pageSize = min(pageSize, 200)
	filter := service.VideoRelayAdminFilter{
		IncludeUpstreamDiagnostic: hasInclude,
		Status:                    c.Query("status"),
		TaskID:                    c.Query("task_id"),
		HideChargeCheck:           h.cfg != nil && h.cfg.RunMode == config.RunModeSimple,
		BillingCheck:              c.Query("billing_check"),
	}
	if adminaccess.GlobalVideo(c.Request.Context()) {
		filter.SendState = c.Query("send_state")
		if filter.SendState != "" && filter.SendState != "pending" {
			response.BadRequest(c, "Invalid send_state")
			return
		}
	}
	if filter.HideChargeCheck && filter.BillingCheck != "" {
		response.Forbidden(c, "Billing verification is not available in simple mode.")
		return
	}
	if !service.ValidVideoRelayBillingCheckFilter(filter.BillingCheck) {
		response.BadRequest(c, "Invalid billing_check")
		return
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
	if err := parseVideoTaskFilters(c, &filter); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	tasks, total, err := h.repo.ListAdmin(c.Request.Context(), filter, (page-1)*pageSize, pageSize)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if h.cfg != nil && h.cfg.RunMode == config.RunModeSimple {
		for i := range tasks {
			tasks[i].UpstreamCost, tasks[i].Profit, tasks[i].UpstreamChargeCheck, tasks[i].BillingCheck = nil, nil, nil, nil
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
	principal := adminaccess.RestrictedFromContext(c.Request.Context())
	if principal != nil && !principal.Policy.HasVideoFull() && len(service.VideoTaskOperationRules(c.Request.Context(), "video_tasks.charge_check")) == 0 {
		response.Forbidden(c, "未授权核查视频任务")
		return
	}
	taskID := c.Param("task_id")
	if !service.ValidVideoRelayTaskID(taskID) {
		response.BadRequest(c, "Invalid task_id")
		return
	}
	kind := c.Query("kind")
	if kind != "" && kind != "net_v1" {
		response.BadRequest(c, "Invalid charge check kind")
		return
	}
	if h.relay == nil {
		response.Error(c, http.StatusServiceUnavailable, "Upstream charge verification is temporarily unavailable. Please retry later.")
		return
	}
	var result service.VideoRelayChargeCheckResult
	var err error
	action := "check"
	if kind == "net_v1" {
		result, err = h.relay.CheckUpstreamNetCharge(c.Request.Context(), taskID)
		action = "net_check"
	} else {
		result, err = h.relay.CheckUpstreamCharge(c.Request.Context(), taskID)
	}
	if principal != nil && err == nil {
		service.RecordScopedVideoOperation(c.Request.Context(), service.ScopedVideoOperationAudit{Action: action, TaskID: taskID, Outcome: result.Outcome, Reason: result.Reason, Charge: result.UpstreamChargeCheck})
	}
	switch {
	case errors.Is(err, service.ErrVideoRelayNotFound):
		if principal != nil {
			response.NotFound(c, "未找到授权范围内可核查的视频任务")
		} else {
			if kind == "net_v1" {
				response.NotFound(c, "No eligible settled video task with a verified billing contract was found. Refresh the list.")
			} else {
				response.NotFound(c, "No eligible refunded video task was found. Refresh the list.")
			}
		}
	case errors.Is(err, service.ErrVideoRelayChargeChanged):
		response.Error(c, http.StatusConflict, "Task or verification changed while checking. Refresh before retrying.")
	case err != nil:
		response.Error(c, http.StatusServiceUnavailable, "Upstream charge verification could not be saved or loaded. Please refresh and retry later.")
	default:
		response.Success(c, result)
	}
}

func (h *VideoTaskHandler) listScoped(c *gin.Context) {
	ctx := c.Request.Context()
	if (adminaccess.StandardAccountPrincipal(ctx) != nil || adminaccess.VideoOperator(ctx)) && (len(c.Request.URL.Query()) != 1 || len(c.Request.URL.Query()["task_id"]) != 1) {
		h.listAccountTasks(c)
		return
	}
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil || len(service.VideoTaskOperationRules(ctx, "video_tasks.read")) == 0 {
		response.Forbidden(c, "未授权读取视频任务")
		return
	}
	params := c.Request.URL.Query()
	if h.cfg != nil && h.cfg.RunMode == config.RunModeSimple && c.Query("billing_check") != "" {
		response.Forbidden(c, "Billing verification is not available in simple mode.")
		return
	}
	ids := params["task_id"]
	if len(params) != 1 || len(ids) != 1 || !service.ValidVideoRelayTaskID(ids[0]) {
		response.BadRequest(c, "必须提供单个有效的本站任务号 task_id")
		return
	}
	repo, ok := h.repo.(interface {
		GetScopedVideoTask(context.Context, string, bool) (*service.ScopedVideoTaskRow, error)
	})
	if !ok {
		response.Error(c, 503, "视频任务暂不可查询")
		return
	}
	row, err := repo.GetScopedVideoTask(ctx, ids[0], h.cfg != nil && h.cfg.RunMode == config.RunModeSimple)
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		response.NotFound(c, "视频任务不存在")
		return
	}
	if err != nil || row == nil {
		response.Error(c, 503, "视频任务查询失败")
		return
	}
	service.RecordScopedVideoOperation(ctx, service.ScopedVideoOperationAudit{Action: "read", TaskID: ids[0], Outcome: "read"})
	response.Paginated(c, []service.ScopedVideoTaskRow{*row}, 1, 1, 1)
}

func (h *VideoTaskHandler) listAccountTasks(c *gin.Context) {
	for key, values := range c.Request.URL.Query() {
		switch key {
		case "include_upstream_diagnostic", "task_id", "group_id", "account_id", "status", "billing_state", "billing_check", "model", "failure_reason", "start_date", "end_date", "start_time", "end_time", "timezone", "page", "page_size", "risk_only", "send_state":
		default:
			response.BadRequest(c, "Unsupported scoped video task filter: "+key)
			return
		}
		if len(values) != 1 {
			response.BadRequest(c, "Provide one value per filter")
			return
		}
	}
	page, size := response.ParsePagination(c)
	size = min(size, 200)
	f := service.VideoRelayAdminFilter{IncludeUpstreamDiagnostic: c.Query("include_upstream_diagnostic") == "true", TaskID: c.Query("task_id"), Status: c.Query("status"), BillingCheck: c.Query("billing_check"), SendState: c.Query("send_state"), HideChargeCheck: h.cfg != nil && h.cfg.RunMode == config.RunModeSimple}
	if f.TaskID != "" && !service.ValidVideoRelayTaskID(f.TaskID) {
		response.BadRequest(c, "Invalid task_id")
		return
	}
	switch f.Status {
	case "", "processing", "confirmation", "completed", "failed":
	default:
		response.BadRequest(c, "Invalid status; use send_state=pending for unsent tasks")
		return
	}
	if f.SendState != "" && f.SendState != "pending" {
		response.BadRequest(c, "Invalid send_state")
		return
	}
	if f.HideChargeCheck && f.BillingCheck != "" {
		response.Forbidden(c, "Billing verification is not available in simple mode.")
		return
	}
	if !service.ValidVideoRelayBillingCheckFilter(f.BillingCheck) {
		response.BadRequest(c, "Invalid billing_check")
		return
	}
	if v, ok := c.GetQuery("risk_only"); ok {
		if v != "true" && v != "false" {
			response.BadRequest(c, "Invalid risk_only")
			return
		}
		f.RiskOnly = v == "true"
	}
	if err := parseVideoTaskFilters(c, &f); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	repo, ok := h.repo.(interface {
		ListScopedVideoTasks(context.Context, service.VideoRelayAdminFilter, int, int) ([]service.ScopedVideoTaskRow, int64, error)
	})
	if !ok {
		response.Error(c, 503, "视频任务暂不可查询")
		return
	}
	rows, total, err := repo.ListScopedVideoTasks(c.Request.Context(), f, (page-1)*size, size)
	if err != nil {
		response.Error(c, 503, "视频任务查询失败，请刷新重试")
		return
	}
	response.Paginated(c, rows, total, page, size)
}
