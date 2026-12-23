package handler

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

func (h *AsyncImageHandler) SubmitGemini(c *gin.Context, gateway *GatewayHandler, frontendURL string) {
	if h == nil || gateway == nil {
		imageTaskError(c, service.ErrImageTasksDisabled)
		return
	}
	key, ok := middleware2.GetAPIKeyFromContext(c)
	if !ok || key == nil || key.UserID <= 0 || key.ID <= 0 {
		imageTaskError(c, service.ErrImageTaskForbidden)
		return
	}
	if key.Group == nil || key.Group.Platform != service.PlatformComposite || effectiveAPIKeyPlatform(c, key) != service.PlatformGemini {
		imageTaskJSONError(c, http.StatusNotFound, "not_found_error", "Gemini image tasks require a composite group with a Gemini route")
		return
	}
	if !service.GroupAllowsImageGeneration(key.Group) {
		imageTaskJSONError(c, http.StatusForbidden, "permission_error", service.ImageGenerationPermissionMessage())
		return
	}
	contentType, _, typeErr := mime.ParseMediaType(c.GetHeader("Content-Type"))
	hasSources := contentType == imagetaskref.JSON
	if typeErr != nil || (contentType != "application/json" && !hasSources) {
		imageTaskJSONError(c, http.StatusUnsupportedMediaType, "invalid_request_error", "Gemini image tasks require application/json")
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok {
		imageTaskJSONError(c, http.StatusInternalServerError, "api_error", "User context not found")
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
	actor := customerTextActor(key, subject)
	owner := service.ImageTaskOwner{UserID: key.UserID, APIKeyID: key.ID}
	var restore func([]byte) ([]byte, bool)
	if hasSources {
		restore = func(body []byte) ([]byte, bool) {
			return h.restoreImageTaskBody(c, body, owner, service.PlatformGemini)
		}
	}
	prepared := gateway.prepareGeminiRequest(c, actor, true, restore)
	if prepared == nil {
		return
	}
	binding, err = binding.ForGemini(c.Request.Context(), c.Request.Host, frontendURL, prepared.svg)
	if err != nil {
		imageTaskError(c, err)
		return
	}
	handedOff = h.startTask(c, prepared.body, owner, binding, hasSources,
		func(id string, taskCtx *gin.Context, recorder *httptest.ResponseRecorder, cancel context.CancelFunc) {
			h.runGemini(id, taskCtx, recorder, cancel, binding, gateway, actor, prepared)
		})
}

func (h *AsyncImageHandler) runGemini(id string, taskCtx *gin.Context, recorder *httptest.ResponseRecorder, cancel context.CancelFunc,
	binding service.ImageTaskBinding, gateway *GatewayHandler, actor gatewayTextActor, prepared *preparedGeminiRequest,
) {
	defer cancel()
	defer binding.Release()
	finishing := false
	defer func() {
		if recover() != nil {
			logger.L().Error("image_task.gemini_execution_panicked", zap.String("task_id", id))
			if !finishing {
				ctx, stop := context.WithTimeout(context.WithoutCancel(taskCtx.Request.Context()), 5*time.Minute)
				defer stop()
				_ = h.tasks.FailBound(ctx, id, http.StatusInternalServerError,
					imageTaskErrorPayload("result_unknown", "The result of the original Gemini task is unknown. Do not resubmit the generation."), binding)
			} else {
				reportImageTaskStatePanic(context.WithoutCancel(taskCtx.Request.Context()), id)
			}
		}
	}()

	response := &service.GeminiImageTaskResponse{SVG: prepared.svg}
	gateway.executeGeminiRequest(taskCtx, actor, prepared, response)
	finishing = true
	ctx, stop := context.WithTimeout(context.WithoutCancel(taskCtx.Request.Context()), 5*time.Minute)
	defer stop()
	var err error
	if response.HasResponse() {
		err = h.tasks.CompleteGeminiBound(ctx, id, response, binding)
	} else {
		status, code, detail := geminiImageTaskFailure(recorder, response, taskCtx.Request.Context().Err())
		if !response.Dispatched && status == http.StatusServiceUnavailable {
			if _, localCode := service.OpsLocalErrorType(taskCtx); localCode == service.GeminiImageCapabilityErrorCode {
				code = localCode
			}
		}
		err = h.tasks.FailBound(ctx, id, status, imageTaskErrorPayload(code, detail), binding)
	}
	if err != nil {
		logger.L().Error("image_task.gemini_finish_failed", zap.String("task_id", id))
	}
}

func geminiImageTaskFailure(recorder *httptest.ResponseRecorder, response *service.GeminiImageTaskResponse, executionErr error) (int, string, string) {
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	_ = json.Unmarshal(recorder.Body.Bytes(), &envelope)
	status := recorder.Code
	detail := service.RedactGeminiImageTaskError(envelope.Error.Message)
	code := service.RedactGeminiImageTaskError(envelope.Error.Type)
	if code == "" {
		code = "upstream_error"
	}
	var upstream *service.UpstreamFailoverError
	if errors.As(response.ForwardError, &upstream) {
		status = upstream.StatusCode
		detail = service.RedactGeminiImageTaskError(service.ExtractUpstreamErrorMessage(upstream.ResponseBody))
	}
	switch {
	case errors.Is(executionErr, context.DeadlineExceeded), errors.Is(response.ForwardError, context.DeadlineExceeded):
		status = http.StatusGatewayTimeout
		detail = "The original Gemini task timed out"
	case errors.Is(response.ForwardError, service.ErrUpstreamResponseBodyTooLarge):
		status = http.StatusBadGateway
		detail = "Gemini response exceeded the image response size limit"
	}
	if status < http.StatusBadRequest || status >= 600 {
		status = http.StatusBadGateway
	}
	if detail == "" {
		if response.Dispatched {
			detail = "Gemini did not return a confirmed image original"
		} else {
			detail = "The task ended before sending an image request to Gemini"
		}
	}
	if response.Dispatched && !response.Unsent && status >= 500 {
		code = "result_unknown"
		detail = strings.TrimRight(detail, ". ") + ". Do not resubmit the generation."
	}
	return status, code, detail
}
