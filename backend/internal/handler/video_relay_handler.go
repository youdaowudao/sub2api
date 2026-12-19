package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"sync"

	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type VideoRelayHandler struct {
	relay   *service.VideoRelayService
	gateway *OpenAIGatewayHandler
}

func NewVideoRelayHandler(relay *service.VideoRelayService, gateway *OpenAIGatewayHandler) *VideoRelayHandler {
	return &VideoRelayHandler{relay: relay, gateway: gateway}
}

func (h *VideoRelayHandler) requestKey(c *gin.Context) (*service.APIKey, bool) {
	if h == nil || h.relay == nil || h.gateway == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "api_error", "message": "Video relay is temporarily unavailable. 视频服务暂时不可用，请稍后重试。"}})
		return nil, false
	}
	key, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || key == nil {
		h.gateway.errorResponse(c, http.StatusUnauthorized, "authentication_error", "Invalid API key")
		return nil, false
	}
	if h.gateway.errorPassthroughService != nil {
		service.BindErrorPassthroughService(c, h.gateway.errorPassthroughService)
	}
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))
	return key, true
}

func (h *VideoRelayHandler) Submit(c *gin.Context) {
	key, ok := h.requestKey(c)
	if !ok {
		return
	}
	gateway := h.gateway
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		gateway.errorResponse(c, http.StatusInternalServerError, "api_error", "User context not found")
		return
	}
	reqLog := requestLogger(c, "handler.video_relay")
	if !gateway.ensureResponsesDependencies(c, reqLog) {
		return
	}
	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		if !handleRequestBodyReadError(c, reqLog, err) {
			status, message := requestBodyReadFailure(reqLog, c.Request, err)
			if limit := pkghttputil.VideoRelayBodyLimit(c.Request.Context()); limit > 0 && status == http.StatusRequestEntityTooLarge {
				message = pkghttputil.VideoRelayBodySizeMessage(limit)
			}
			gateway.errorResponse(c, status, "invalid_request_error", message)
		}
		return
	}
	parseScope, releaseParse := pkghttputil.WithRequestBodyMemoryScope(c.Request.Context())
	defer releaseParse()
	if err := pkghttputil.ReserveRequestBodyMemory(parseScope, 4*int64(len(body))+64*1024); err != nil {
		middleware2.RejectRequestBodyMemoryOverload(c, err)
		return
	}
	input, inputError := service.ParseVideoRelayRequest(c.GetHeader("Content-Type"), body)
	if inputError != nil {
		h.writeError(c, inputError)
		return
	}
	setOpsRequestContext(c, input.Model, false)
	if failure := h.relay.CheckSubmitMode(key); failure != nil {
		h.writeError(c, failure)
		return
	}
	if !service.GroupAllowsImageGeneration(key.Group) {
		gateway.errorResponse(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	if key.Group.VideoPaused(input.Model) {
		h.writeError(c, service.VideoPausedError())
		return
	}
	prepared, failure := service.PrepareVideoRelayAdmission(c.Request.Context(), key, input, subject.Concurrency, nil)
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	c.Request = c.Request.WithContext(prepared)
	// The durable manifest owns the only retained inline representation.
	// Selection and moderation require only the small verified summary/text.
	input.Images = nil
	input.Videos = nil
	input.Audios = nil
	input.FirstFrame = ""
	input.LastFrame = ""
	input.PreviousVideo = ""
	input.MuteVoice = nil
	releaseParse()
	decision := gateway.checkSecurityAudit(c, reqLog, key, subject, service.ContentModerationProtocolOpenAIImages, input.Model, input.ModerationBody())
	if decision != nil && !decision.AllowNextStage {
		gateway.openAISecurityAuditError(c, decision)
		return
	}
	streamStarted := false
	imageRelease, ok := gateway.acquireImageGenerationSlot(c, streamStarted)
	if !ok {
		return
	}
	var imageOnce sync.Once
	releaseImage := func() {
		imageOnce.Do(func() {
			if imageRelease != nil {
				imageRelease()
			}
		})
	}
	defer releaseImage()
	userRelease, ok := gateway.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, reqLog)
	if !ok {
		return
	}
	var userOnce sync.Once
	releaseUser := func() {
		userOnce.Do(func() {
			if userRelease != nil {
				userRelease()
			}
		})
	}
	defer releaseUser()
	ctx := c.Request.Context()
	if err := gateway.billingCacheService.CheckBillingEligibility(ctx, key.User, key, key.Group, nil, service.QuotaPlatform(ctx, key)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		if errors.Is(err, service.ErrInsufficientBalance) {
			message += " This request was not priced, submitted, or charged. 当前余额不满足提交资格，本次尚未报价、未提交、未扣费。"
		}
		gateway.errorResponse(c, status, code, message)
		return
	}
	c.Request = c.Request.WithContext(service.WithVideoRelayAdmissionRelease(ctx, func() { releaseImage(); releaseUser() }))
	task, failure := h.relay.Submit(c, key, input)
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	result := videoRelayTaskObject(task)
	warnings := []gin.H{}
	if input.References.InlineCount > 0 {
		warnings = append(warnings, gin.H{"code": "prefer_image_urls", "message": "Consider image URLs for faster and more stable submissions. 建议下次改用图片链接，提交更快、更稳定。"})
	}
	warnings = append(warnings, gin.H{"code": "generation_may_take_time", "message": "Generation time depends on the model and upstream queue. It usually takes minutes and may sometimes take longer. 生成时间取决于模型和上游排队，通常几分钟，繁忙时可能几十分钟。"})
	result["warnings"] = warnings
	c.JSON(http.StatusOK, result)
}

func (h *VideoRelayHandler) Lookup(c *gin.Context) {
	key, ok := h.requestKey(c)
	if !ok {
		return
	}
	task, failure := h.relay.Lookup(c, key, c.Param("request_id"))
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	setOpsRequestContext(c, task.Model, false)
	writeVideoRelayTask(c, task)
}

func (h *VideoRelayHandler) Download(c *gin.Context) {
	key, ok := h.requestKey(c)
	if !ok {
		return
	}
	download, failure := h.relay.Download(c, key, c.Param("request_id"), c.Request.Header.Values("Range"))
	if failure != nil {
		h.writeError(c, failure)
		return
	}
	if failure := writeVideoRelayDownload(c, download); failure != nil {
		h.writeError(c, failure)
	}
}

func writeVideoRelayDownload(c *gin.Context, download *service.VideoRelayDownload) *service.VideoRelayError {
	defer download.Close()
	if download.RetentionExpired() {
		return service.VideoRelayRetentionError()
	}
	c.Header("Content-Type", "video/mp4")
	c.Header("Accept-Ranges", "bytes")
	c.Header("Content-Disposition", `attachment; filename="`+download.TaskID+`.mp4"`)
	c.Header("Cache-Control", "private, no-store")
	if download.ContentRange != "" {
		c.Header("Content-Range", download.ContentRange)
	}
	if download.Length >= 0 {
		c.Header("Content-Length", strconv.FormatInt(download.Length, 10))
	}
	if download.RetentionExpired() {
		// Do not leave video response headers on the error response.
		for _, name := range []string{"Content-Type", "Accept-Ranges", "Content-Disposition", "Cache-Control", "Content-Range", "Content-Length"} {
			c.Writer.Header().Del(name)
		}
		return service.VideoRelayRetentionError()
	}
	c.Status(download.Status)
	c.Writer.WriteHeaderNow()
	var err error
	if download.Length >= 0 {
		_, err = io.CopyN(c.Writer, download.Reader, download.Length)
	} else {
		_, err = io.Copy(c.Writer, download.Reader)
	}
	if err != nil && c.Request.Context().Err() == nil {
		middleware2.AbortHTTPResponse(c)
	}
	return nil
}

func (h *VideoRelayHandler) writeError(c *gin.Context, failure *service.VideoRelayError) {
	status, code := failure.Status, failure.Code
	if failure.Message == pkghttputil.VideoRelayBodyBusyMessage {
		c.Header("Retry-After", "1")
	}
	if failure.UpstreamStatus != 0 {
		status, code, _ = h.gateway.mapUpstreamError(failure.UpstreamStatus)
	}
	if failure.ContentRange != "" {
		c.Header("Content-Range", failure.ContentRange)
	}
	if failure.BillingDetail != nil && status == http.StatusPaymentRequired && code == "insufficient_balance" && failure.UpstreamStatus == 0 {
		c.JSON(status, gin.H{"error": gin.H{"type": code, "message": failure.Message, "billing_detail": failure.BillingDetail}})
		return
	}
	h.gateway.errorResponse(c, status, code, failure.Message)
}

func videoRelayTaskObject(task *service.VideoRelayTask) gin.H {
	type failure struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	status := task.Status
	var message *failure
	var completedAt *int64
	switch task.BillingState {
	case service.VideoRelayCharged:
		status = service.VideoRelayStatusCompleted
	case service.VideoRelayRefunded:
		status = service.VideoRelayStatusFailed
		message = &failure{Code: "video_generation_failed", Message: service.VideoRelayTaskFailureMessage(task)}
	default:
		if status != service.VideoRelayStatusInProgress {
			status = service.VideoRelayStatusQueued
		}
	}
	if task.SettledAt != nil && (task.BillingState == service.VideoRelayCharged || task.BillingState == service.VideoRelayRefunded) {
		at := task.SettledAt.Unix()
		completedAt = &at
	}
	return gin.H{
		"id": task.TaskID, "object": "video", "model": task.Model, "status": status,
		"progress": task.Progress, "created_at": task.CreatedAt.Unix(), "completed_at": completedAt,
		"seconds": strconv.Itoa(task.Seconds), "resolution": task.Resolution, "error": message, "billing": service.VideoRelayCustomerBilling(task),
	}
}

func writeVideoRelayTask(c *gin.Context, task *service.VideoRelayTask) {
	c.JSON(http.StatusOK, videoRelayTaskObject(task))
}
