package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// ScheduledTestHandler handles admin scheduled-test-plan management.
type ScheduledTestHandler struct {
	scheduledTestSvc *service.ScheduledTestService
}

// NewScheduledTestHandler creates a new ScheduledTestHandler.
func NewScheduledTestHandler(scheduledTestSvc *service.ScheduledTestService) *ScheduledTestHandler {
	return &ScheduledTestHandler{scheduledTestSvc: scheduledTestSvc}
}

type createScheduledTestPlanRequest struct {
	AccountID      int64  `json:"account_id" binding:"required"`
	ModelID        string `json:"model_id"`
	CronExpression string `json:"cron_expression" binding:"required"`
	Enabled        *bool  `json:"enabled"`
	MaxResults     int    `json:"max_results"`
	AutoRecover    *bool  `json:"auto_recover"`
	PlanKind       string `json:"plan_kind"`
}

type updateScheduledTestPlanRequest struct {
	ModelID        string  `json:"model_id"`
	CronExpression string  `json:"cron_expression"`
	Enabled        *bool   `json:"enabled"`
	MaxResults     int     `json:"max_results"`
	AutoRecover    *bool   `json:"auto_recover"`
	PlanKind       *string `json:"plan_kind"`
}

// scheduledTestRequestContext preserves legacy single-tests for management keys.
func scheduledTestRequestContext(c *gin.Context) context.Context {
	ctx := c.Request.Context()
	if adminaccess.StandardAccountPrincipal(ctx) == nil && (c.GetString("auth_method") != service.AuditAuthMethodJWT || adminaccess.RestrictedFromContext(ctx) != nil) {
		return service.WithSingleScheduledPlans(ctx)
	}
	return ctx
}

func scheduledTestReadContext(c *gin.Context) context.Context {
	ctx := scheduledTestRequestContext(c)
	if fullAdminKeyRead(c) {
		ctx = service.WithFullScheduledPlansRead(ctx)
	}
	return ctx
}

// ListByAccount GET /admin/accounts/:id/scheduled-test-plans
func (h *ScheduledTestHandler) ListByAccount(c *gin.Context) {
	accountID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid account id")
		return
	}

	plans, err := h.scheduledTestSvc.ListPlansByAccount(scheduledTestReadContext(c), accountID)
	if err != nil {
		if adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
			response.ErrorFrom(c, err)
		} else {
			response.InternalError(c, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, plans)
}

// Create POST /admin/scheduled-test-plans
func (h *ScheduledTestHandler) Create(c *gin.Context) {
	var req createScheduledTestPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	plan := &service.ScheduledTestPlan{
		AccountID:      req.AccountID,
		ModelID:        req.ModelID,
		CronExpression: req.CronExpression,
		Enabled:        true,
		MaxResults:     req.MaxResults,
		Kind:           req.PlanKind,
	}
	if req.Enabled != nil {
		plan.Enabled = *req.Enabled
	}
	if req.AutoRecover != nil {
		plan.AutoRecover = *req.AutoRecover
	}

	created, err := h.scheduledTestSvc.CreatePlan(scheduledTestRequestContext(c), plan)
	if err != nil {
		if req.PlanKind != "" && req.PlanKind != service.ScheduledTestSingle || adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
			response.ErrorFrom(c, err)
		} else {
			response.BadRequest(c, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, created)
}

// Update PUT /admin/scheduled-test-plans/:id
func (h *ScheduledTestHandler) Update(c *gin.Context) {
	planID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid plan id")
		return
	}

	existing, err := h.scheduledTestSvc.GetPlan(scheduledTestRequestContext(c), planID)
	if err != nil {
		if adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
			response.ErrorFrom(c, err)
		} else {
			response.NotFound(c, "plan not found")
		}
		return
	}

	var req updateScheduledTestPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, err.Error())
		return
	}

	kind := existing.Kind
	if kind == "" {
		kind = service.ScheduledTestSingle
	}
	if req.PlanKind != nil && *req.PlanKind != kind {
		response.BadRequest(c, "The test plan type cannot be changed")
		return
	}
	if existing.IsWhitelistBatch() && (req.ModelID != "" || req.AutoRecover != nil || req.MaxResults > 0) {
		response.BadRequest(c, "Only the interval and enabled status can be changed for a whitelist test plan")
		return
	}
	if req.ModelID != "" {
		existing.ModelID = req.ModelID
	}
	if req.CronExpression != "" {
		existing.CronExpression = req.CronExpression
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.MaxResults > 0 {
		existing.MaxResults = req.MaxResults
	}
	if req.AutoRecover != nil {
		existing.AutoRecover = *req.AutoRecover
	}

	updated, err := h.scheduledTestSvc.UpdatePlan(scheduledTestRequestContext(c), existing)
	if err != nil {
		if existing.IsWhitelistBatch() {
			response.ErrorFrom(c, err)
		} else {
			response.BadRequest(c, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, updated)
}

// Delete DELETE /admin/scheduled-test-plans/:id
func (h *ScheduledTestHandler) Delete(c *gin.Context) {
	planID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid plan id")
		return
	}

	if err := h.scheduledTestSvc.DeletePlan(scheduledTestRequestContext(c), planID); err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "deleted"})
}

// ListResults GET /admin/scheduled-test-plans/:id/results
func (h *ScheduledTestHandler) ListResults(c *gin.Context) {
	planID, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid plan id")
		return
	}

	limit := 50
	if l, err := strconv.Atoi(c.Query("limit")); err == nil && l > 0 {
		limit = l
	}

	results, err := h.scheduledTestSvc.ListResults(scheduledTestReadContext(c), planID, limit)
	if err != nil {
		if adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
			response.ErrorFrom(c, err)
		} else {
			response.InternalError(c, err.Error())
		}
		return
	}
	c.JSON(http.StatusOK, results)
}

// Ordinary scoped account operators inherit these account-local operations.
// Legacy machine identities retain their single-plan contract.
func manualWhitelistAccount(c *gin.Context) (context.Context, int64, bool) {
	ctx := scheduledTestReadContext(c)
	if service.SingleScheduledPlansOnly(ctx) && !fullAdminKeyRead(c) {
		response.Error(c, http.StatusForbidden, "Only signed-in administrators can manage whitelist tests")
		return ctx, 0, false
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "invalid account id")
		return ctx, 0, false
	}
	return ctx, id, true
}

func (h *ScheduledTestHandler) StartManualWhitelistRun(c *gin.Context) {
	h.startManualWhitelistRun(c, false)
}

func (h *ScheduledTestHandler) StartDraftManualWhitelistRun(c *gin.Context) {
	h.startManualWhitelistRun(c, true)
}

func (h *ScheduledTestHandler) startManualWhitelistRun(c *gin.Context, draft bool) {
	ctx, id, ok := manualWhitelistAccount(c)
	if !ok {
		return
	}
	options := service.ManualWhitelistStartOptions{Concurrency: service.ManualWhitelistDefaultConcurrency, Draft: draft}
	badRequest := func(message string) {
		if draft {
			response.ErrorFrom(c, infraerrors.BadRequest("INVALID_MANUAL_TEST", message))
			return
		}
		response.BadRequest(c, message)
	}
	var body map[string]json.RawMessage
	decoder := json.NewDecoder(c.Request.Body)
	if err := decoder.Decode(&body); err != nil && err != io.EOF {
		badRequest("测试参数必须为JSON对象")
		return
	} else if err == nil {
		var trailing any
		if body == nil || decoder.Decode(&trailing) != io.EOF {
			badRequest("测试参数必须为单个JSON对象")
			return
		}
	}
	if raw, exists := body["concurrency"]; exists {
		value, err := service.ParseAccountTestConcurrency(raw)
		if err != nil {
			badRequest(err.Error())
			return
		}
		options.Concurrency = value
	}
	if raw, exists := body["retry_run_id"]; exists {
		if json.Unmarshal(raw, &options.RetryRunID) != nil || strings.TrimSpace(options.RetryRunID) == "" {
			badRequest("重测需要原测试记录，请刷新后重试")
			return
		}
	}
	if draft {
		models, hasModels := body["models"]
		_, hasRetry := body["retry_run_id"]
		if hasModels == hasRetry || (hasModels && (json.Unmarshal(models, &options.Models) != nil || len(options.Models) == 0)) {
			badRequest("请选择当前名单，或指定要重测的原草稿轮次")
			return
		}
	}
	view, err := h.scheduledTestSvc.StartManualWhitelistRun(ctx, id, options)
	if response.ErrorFrom(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}

func (h *ScheduledTestHandler) GetManualWhitelistRun(c *gin.Context) {
	ctx, id, ok := manualWhitelistAccount(c)
	if !ok {
		return
	}
	view, err := h.scheduledTestSvc.GetManualWhitelistRun(ctx, id)
	if response.ErrorFrom(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}

func (h *ScheduledTestHandler) CancelManualWhitelistRun(c *gin.Context) {
	ctx, id, ok := manualWhitelistAccount(c)
	if !ok {
		return
	}
	var req struct {
		RunID string `json:"run_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "run_id is required")
		return
	}
	view, err := h.scheduledTestSvc.CancelManualWhitelistRun(ctx, id, req.RunID)
	if response.ErrorFrom(c, err) {
		return
	}
	c.JSON(http.StatusOK, view)
}
