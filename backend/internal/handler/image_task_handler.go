package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/util/logredact"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type AsyncImageHandler struct {
	tasks   *service.ImageTaskService
	openAI  *OpenAIGatewayHandler
	execute func(platform string, c *gin.Context)
}

func NewAsyncImageHandler(tasks *service.ImageTaskService, openAI *OpenAIGatewayHandler) *AsyncImageHandler {
	h := &AsyncImageHandler{tasks: tasks, openAI: openAI}
	h.execute = h.executeWithGateway
	return h
}

// pollable reports whether task lookups can be served. It is deliberately weaker
// than enabled(): results already written to Redis stay readable after the
// feature is switched off, so an in-flight task is never stranded.
func (h *AsyncImageHandler) pollable() bool {
	return h != nil && h.tasks != nil && h.tasks.Pollable()
}

// Submit accepts the same payload as the synchronous Images endpoint and
// returns before the upstream image generation begins.
func (h *AsyncImageHandler) Submit(c *gin.Context) {
	h.SubmitWithFrontendURL(c, "")
}

func (h *AsyncImageHandler) SubmitWithFrontendURL(c *gin.Context, frontendURL string) {
	if h == nil {
		imageTaskError(c, service.ErrImageTasksDisabled)
		return
	}
	binding, err := h.tasks.ResolveForSubmit()
	if err != nil {
		imageTaskError(c, err)
		return
	}
	handedOff := false
	defer func() {
		if !handedOff {
			binding.Release()
		}
	}()
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.UserID <= 0 || apiKey.ID <= 0 {
		imageTaskError(c, service.ErrImageTaskForbidden)
		return
	}
	platform := effectiveAPIKeyPlatform(c, apiKey)
	if platform != service.PlatformOpenAI && platform != service.PlatformGrok {
		imageTaskJSONError(c, http.StatusNotFound, "not_found_error", "Images API is not supported for this platform")
		return
	}
	if !service.GroupAllowsImageGeneration(apiKey.Group) {
		imageTaskJSONError(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	if h.execute == nil {
		imageTaskError(c, service.ErrImageTaskUnavailable)
		return
	}

	body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
	if err != nil {
		bodyLog := requestLogger(c, "handler.image_task.create")
		if handleRequestBodyReadError(c, bodyLog, err) {
			return
		}
		status, message := requestBodyReadFailure(bodyLog, c.Request, err)
		imageTaskJSONError(c, status, "invalid_request_error", message)
		return
	}
	if len(body) == 0 {
		imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", "Request body is empty")
		return
	}
	owner := service.ImageTaskOwner{UserID: apiKey.UserID, APIKeyID: apiKey.ID}
	hasSources := imagetaskref.MediaType(c.GetHeader("Content-Type")) == imagetaskref.Multipart
	var releaseWorkspace func()
	if hasSources {
		body, ok = h.restoreImageTaskBody(c, body, owner, platform)
		if !ok {
			return
		}
		releaseWorkspace, err = reserveImageTaskReferenceWorkspace(c.Request.Context(), int64(len(body)), 10)
		if err != nil {
			writeImageTaskReferenceFailure(c, err)
			return
		}
		defer releaseWorkspace()
	}
	if asyncImageRequestStreams(c.GetHeader("Content-Type"), body) {
		imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", "streaming image requests cannot be submitted as asynchronous tasks")
		return
	}
	if err := h.validateRequest(c, platform, body); err != nil {
		imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if !h.checkSecurityAuditBeforeSubmit(c, apiKey, platform, body, hasSources) {
		return
	}

	if releaseWorkspace != nil {
		releaseWorkspace()
	}
	binding = binding.ForOriginalDelivery(c.Request.Host, frontendURL)
	handedOff = h.startTask(c, body, owner, binding, hasSources,
		func(id string, taskCtx *gin.Context, recorder *httptest.ResponseRecorder, cancel context.CancelFunc) {
			h.run(id, platform, taskCtx, recorder, cancel, binding)
		})
}

func (h *AsyncImageHandler) startTask(c *gin.Context, body []byte, owner service.ImageTaskOwner, binding service.ImageTaskBinding, hasSources bool,
	run func(string, *gin.Context, *httptest.ResponseRecorder, context.CancelFunc),
) bool {
	taskCtx, recorder, cancel, err := newAsyncImageContext(c, body, h.tasks.ExecutionTimeout())
	if err != nil {
		if hasSources && errors.Is(err, pkghttputil.ErrRequestBodyMemoryBudget) {
			writeImageTaskReferenceFailure(c, err)
		} else if !middleware2.RejectRequestBodyMemoryOverload(c, err) {
			imageTaskError(c, service.ErrImageTaskUnavailable)
		}
		return false
	}
	taskCtx.Request = taskCtx.Request.WithContext(binding.WithOriginalDeliveryContext(taskCtx.Request.Context()))
	if hasSources && c.Request.Context().Err() != nil {
		cancel()
		writeImageTaskReferenceFailure(c, c.Request.Context().Err())
		return false
	}
	task, err := h.tasks.CreateBound(c.Request.Context(), owner, binding)
	if err != nil {
		cancel()
		imageTaskError(c, err)
		return false
	}

	pollURL := imageTaskPollURL(c.Request.URL.Path, task.ID)
	if binding.IsGemini() {
		pollURL = "/v1/images/tasks/" + task.ID
	}
	c.Header("Cache-Control", "no-store")
	c.Header("Location", pollURL)
	c.Header("Retry-After", "3")
	c.JSON(http.StatusAccepted, gin.H{
		"id":         task.ID,
		"task_id":    task.TaskID,
		"object":     task.Object,
		"status":     task.Status,
		"created_at": task.CreatedAt,
		"expires_at": task.ExpiresAt,
		"poll_url":   pollURL,
	})

	h.attachTaskOps(c, taskCtx, task)
	go run(task.ID, taskCtx, recorder, cancel)
	return true
}

func (h *AsyncImageHandler) checkSecurityAuditBeforeSubmit(c *gin.Context, apiKey *service.APIKey, platform string, body []byte, hasSources bool) bool {
	if h == nil || h.openAI == nil {
		return true
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		imageTaskJSONError(c, http.StatusInternalServerError, "api_error", "User context not found")
		return false
	}
	model := ""
	moderationBody := body
	if platform == service.PlatformGrok {
		parsed := service.ParseGrokMediaRequest(c.GetHeader("Content-Type"), body)
		release, ok := reserveImageTaskReferenceAudit(c, hasSources, parsed.Prompt, parsed.InputImageURLs, parsed.MaskImageURL)
		if !ok {
			return false
		}
		defer release()
		model, moderationBody = parsed.Model, parsed.ModerationBody()
	} else if h.openAI.gatewayService != nil {
		parsed, err := h.openAI.gatewayService.ParseOpenAIImagesRequest(c, body)
		if err != nil {
			imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return false
		}
		release, ok := reserveImageTaskReferenceAudit(c, hasSources, parsed.Prompt, parsed.InputImageURLs, parsed.MaskImageURL, parsed.MarkupImageURL)
		if !ok {
			return false
		}
		defer release()
		model, moderationBody = parsed.Model, parsed.ModerationBody()
	}
	if len(moderationBody) == 0 {
		c.Set(securityAuditCompletedContextKey, true)
		return true
	}
	auditMemory, restore := trackImageTaskAuditWorkspace(c, hasSources)
	defer restore()
	reqLog := requestLogger(c, "handler.async_image.security_audit",
		zap.Int64("user_id", subject.UserID), zap.Int64("api_key_id", apiKey.ID), zap.String("model", model))
	decision := h.openAI.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, model, moderationBody)
	if rejectImageTaskAuditOverload(c, auditMemory, decision) {
		return false
	}
	if decision != nil && !decision.AllowNextStage {
		h.openAI.openAISecurityAuditError(c, decision)
		return false
	}
	return true
}

func (h *AsyncImageHandler) Get(c *gin.Context) {
	// Polling deliberately does not require the feature to be enabled, only that
	// the task store is reachable. Turning the switch off in the admin UI must not
	// strand tasks that were already accepted — their results are still in Redis
	// and their submitters are still polling.
	if !h.pollable() {
		imageTaskJSONError(c, http.StatusNotFound, "not_found_error", "async image tasks are not enabled")
		return
	}
	apiKey, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || apiKey == nil || apiKey.UserID <= 0 || apiKey.ID <= 0 {
		imageTaskError(c, service.ErrImageTaskForbidden)
		return
	}
	task, err := h.tasks.Get(c.Request.Context(), service.ImageTaskOwner{UserID: apiKey.UserID, APIKeyID: apiKey.ID}, c.Param("task_id"))
	if err != nil {
		imageTaskError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	if task.Status == service.ImageTaskStatusProcessing {
		c.Header("Retry-After", "3")
	}
	c.JSON(http.StatusOK, task)
}

func (h *AsyncImageHandler) validateRequest(c *gin.Context, platform string, body []byte) error {
	if h.openAI == nil || h.openAI.gatewayService == nil {
		return nil
	}
	if platform == service.PlatformGrok {
		parsed := service.ParseGrokMediaRequest(c.GetHeader("Content-Type"), body)
		if strings.TrimSpace(parsed.Model) == "" {
			return errors.New("model is required")
		}
		return nil
	}
	parsed, err := h.openAI.gatewayService.ParseOpenAIImagesRequest(c, body)
	if err != nil {
		return err
	}
	if parsed.Stream {
		return errors.New("streaming image requests cannot be submitted as asynchronous tasks")
	}
	return nil
}

func (h *AsyncImageHandler) executeWithGateway(platform string, c *gin.Context) {
	if h.openAI == nil {
		imageTaskJSONError(c, http.StatusServiceUnavailable, "api_error", "image gateway is unavailable")
		return
	}
	if platform == service.PlatformGrok {
		h.openAI.GrokImages(c)
		return
	}
	h.openAI.Images(c)
}

func (h *AsyncImageHandler) run(taskID, platform string, taskCtx *gin.Context, recorder *httptest.ResponseRecorder, cancel context.CancelFunc, binding service.ImageTaskBinding) {
	defer cancel()
	defer binding.Release()
	generationReturned := false
	defer func() {
		if recovered := recover(); recovered != nil {
			if binding.IsLocal() {
				logger.L().Error("image_task.local_execution_panicked", zap.String("task_id", taskID))
				if generationReturned {
					reportImageTaskStatePanic(context.WithoutCancel(taskCtx.Request.Context()), taskID)
					// A write may already have committed; do not replace an
					// uncertain final record with a second outcome.
					return
				}
				ctx, finishCancel := context.WithTimeout(context.WithoutCancel(taskCtx.Request.Context()), 5*time.Minute)
				defer finishCancel()
				if err := h.tasks.FailBound(ctx, taskID, http.StatusInternalServerError, imageTaskErrorPayload("result_unknown", "The final result of the original task is unknown; do not resubmit."), binding); err != nil {
					logger.L().Error("image_task.local_failure_store_failed", zap.String("task_id", taskID))
				}
				return
			}
			logger.L().Error("image_task.execution_panicked", zap.String("task_id", taskID), zap.Any("panic", recovered))
			h.failTask(context.WithoutCancel(taskCtx.Request.Context()), taskID, http.StatusInternalServerError, imageTaskErrorPayload("api_error", "image generation task panicked"))
		}
	}()

	h.execute(platform, taskCtx)
	generationReturned = true
	body := bytes.TrimSpace(recorder.Body.Bytes())
	if binding.IsLocal() {
		h.finishLocal(taskCtx.Request.Context(), taskID, recorder.Code, body, taskCtx.Request.Context().Err(), binding)
		return
	}
	if err := taskCtx.Request.Context().Err(); err != nil && len(body) == 0 {
		h.failTask(context.WithoutCancel(taskCtx.Request.Context()), taskID, http.StatusGatewayTimeout, imageTaskErrorPayload("timeout_error", "image generation task timed out"))
		return
	}
	statusCode := recorder.Code
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	if statusCode >= http.StatusOK && statusCode < http.StatusMultipleChoices {
		if len(body) == 0 || !json.Valid(body) {
			h.failTask(context.WithoutCancel(taskCtx.Request.Context()), taskID, http.StatusBadGateway, imageTaskErrorPayload("api_error", "upstream returned an invalid image response"))
			return
		}
		if err := h.tasks.CompleteBound(context.WithoutCancel(taskCtx.Request.Context()), taskID, statusCode, json.RawMessage(body), binding); err != nil {
			logger.L().Error("image_task.complete_store_failed", zap.String("task_id", taskID), zap.Error(err))
		}
		return
	}
	h.failTask(context.WithoutCancel(taskCtx.Request.Context()), taskID, statusCode, extractImageTaskError(body))
}

// Local persistence has its own completion budget, separate from the
// accepted generation's deadline and from both client connections.
func (h *AsyncImageHandler) finishLocal(parent context.Context, taskID string, status int, body []byte, executionErr error, binding service.ImageTaskBinding) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Minute)
	defer cancel()
	if status == 0 {
		status = http.StatusOK
	}
	fail := func(status int, payload json.RawMessage) {
		if err := h.tasks.FailBound(ctx, taskID, status, payload, binding); err != nil {
			logger.L().Error("image_task.local_failure_store_failed", zap.String("task_id", taskID))
		}
	}
	if len(body) == 0 && executionErr != nil {
		fail(http.StatusGatewayTimeout, imageTaskErrorPayload("result_unknown", "The original task did not return an image: "+executionErr.Error()+"; do not resubmit."))
		return
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	valid := json.Unmarshal(body, &envelope) == nil
	hasError := valid && len(envelope.Error) != 0 && string(envelope.Error) != "null"
	if status < 200 || status >= 300 || hasError {
		direct := "upstream returned HTTP " + strconv.Itoa(status) + " without a usable image"
		if status >= 200 && status < 300 {
			direct = "upstream returned HTTP " + strconv.Itoa(status) + " with an error object instead of a usable image"
			status = http.StatusBadGateway
		}
		var upstream struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		}
		if hasError && json.Unmarshal(extractImageTaskError(body), &upstream) == nil {
			if upstream.Message != "" {
				direct = redactLocalImageError(upstream.Message)
			}
			switch upstream.Type {
			case "", "upstream_error", "api_error", "timeout_error":
			default:
				fail(status, imageTaskErrorPayload(redactLocalImageError(upstream.Type), direct))
				return
			}
		} else if message := service.ExtractUpstreamErrorMessage(body); message != "" {
			direct = redactLocalImageError(message)
		}
		fail(status, imageTaskErrorPayload("result_unknown", "The original task did not return a confirmed image: "+direct+"; do not resubmit."))
		return
	}
	if len(body) == 0 || !valid {
		fail(http.StatusBadGateway, imageTaskErrorPayload("result_unknown", "The original task returned an empty or invalid image response; do not resubmit."))
		return
	}
	if err := h.tasks.CompleteBound(ctx, taskID, status, json.RawMessage(body), binding); err != nil {
		logger.L().Error("image_task.local_complete_store_failed", zap.String("task_id", taskID))
	}
}

func redactLocalImageError(message string) string {
	return logredact.RedactText(service.SanitizeUpstreamErrorMessage(message), "token", "api_key", "authorization", "secret_access_key")
}

// DownloadLocal serves an already completed image using its short-lived link.
// This endpoint uses no generation, routing or billing middleware.
func (h *AsyncImageHandler) DownloadLocal(c *gin.Context) {
	if h == nil {
		imageTaskError(c, service.ErrImageResultUnavailable)
		return
	}
	download, err := h.tasks.OpenLocalResult(c.Request.Context(), c.Param("task_id"), c.Param("index"), c.Query("token"))
	if err != nil {
		imageTaskError(c, err)
		return
	}
	writeLocalImageDownload(c, download)
}

func writeLocalImageDownload(c *gin.Context, download *service.LocalImageDownload) {
	defer func() { _ = download.Reader.Close() }()
	if download.Expired() {
		imageTaskError(c, service.ErrImageResultExpired)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Type", download.ContentType)
	c.Header("Content-Length", strconv.FormatInt(download.SizeBytes, 10))
	if download.ContentType == service.ImageSVGContentType {
		c.Header("Content-Disposition", `attachment; filename="image.svg"`)
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	if download.Expired() {
		c.Writer.Header().Del("Content-Length")
		c.Writer.Header().Del("Content-Type")
		c.Writer.Header().Del("Content-Disposition")
		c.Writer.Header().Del("Content-Security-Policy")
		imageTaskError(c, service.ErrImageResultExpired)
		return
	}
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	if _, err := io.CopyN(c.Writer, download.Reader, download.SizeBytes); err != nil {
		middleware2.AbortHTTPResponse(c)
	}
}

func (h *AsyncImageHandler) failTask(ctx context.Context, taskID string, statusCode int, taskErr json.RawMessage) {
	if err := h.tasks.Fail(ctx, taskID, statusCode, taskErr); err != nil {
		logger.L().Error("image_task.failure_store_failed", zap.String("task_id", taskID), zap.Error(err))
	}
}

func newAsyncImageContext(c *gin.Context, body []byte, timeoutDuration time.Duration) (*gin.Context, *httptest.ResponseRecorder, context.CancelFunc, error) {
	// The task keeps body after Submit returns and the ingress reservation is
	// released, so it holds the body, and whatever it buffers, on its own one.
	retained, releaseBody, err := pkghttputil.DetachRequestBodyMemory(c.Request.Context(), int64(len(body)))
	if err != nil {
		return nil, nil, nil, err
	}
	base := context.WithoutCancel(retained)
	executionCtx, cancelExecution := context.WithTimeout(base, timeoutDuration)
	cancel := func() {
		cancelExecution()
		releaseBody()
	}
	request := c.Request.Clone(executionCtx)
	request.Body = pkghttputil.NewPrereadBody(body)
	request.GetBody = func() (io.ReadCloser, error) {
		return pkghttputil.NewPrereadBody(body), nil
	}
	request.ContentLength = int64(len(body))
	request.URL.Path = strings.TrimSuffix(request.URL.Path, "/async")

	taskCtx := c.Copy()
	recorder := httptest.NewRecorder()
	recorderCtx, _ := gin.CreateTestContext(recorder)
	taskCtx.Writer = recorderCtx.Writer
	taskCtx.Request = request
	return taskCtx, recorder, cancel, nil
}

func asyncImageRequestStreams(contentType string, body []byte) bool {
	if isMultipartImagesContentType(contentType) {
		return false
	}
	var envelope struct {
		Stream bool `json:"stream"`
	}
	return json.Unmarshal(body, &envelope) == nil && envelope.Stream
}

func imageTaskPollURL(submitPath, taskID string) string {
	if strings.HasPrefix(submitPath, "/v1/") {
		return "/v1/images/tasks/" + taskID
	}
	return "/images/tasks/" + taskID
}

func extractImageTaskError(body []byte) json.RawMessage {
	if json.Valid(body) {
		var envelope struct {
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(body, &envelope) == nil && len(envelope.Error) > 0 && json.Valid(envelope.Error) {
			return envelope.Error
		}
		return json.RawMessage(body)
	}
	return imageTaskErrorPayload("api_error", "image generation failed")
}

func imageTaskErrorPayload(errorType, message string) json.RawMessage {
	data, _ := json.Marshal(gin.H{"type": errorType, "message": message})
	return data
}

func imageTaskError(c *gin.Context, err error) {
	status := infraerrors.Code(err)
	code := infraerrors.Reason(err)
	message := infraerrors.Message(err)
	if status <= 0 {
		status = http.StatusInternalServerError
	}
	if strings.TrimSpace(code) == "" {
		code = "IMAGE_TASK_ERROR"
	}
	imageTaskJSONError(c, status, code, message)
}

func imageTaskJSONError(c *gin.Context, status int, code, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": gin.H{"type": code, "code": code, "message": message}})
}
