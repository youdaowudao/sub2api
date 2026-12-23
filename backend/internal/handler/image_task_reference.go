package handler

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *AsyncImageHandler) restoreImageTaskBody(c *gin.Context, body []byte, owner service.ImageTaskOwner, platform string) ([]byte, bool) {
	requestCtx := c.Request.Context()
	limit := httputil.RequestBodySizeLimit(requestCtx)
	if !httputil.RequestBodyMemoryEnabled(requestCtx) || limit <= 0 {
		writeImageTaskReferenceError(c, http.StatusUnsupportedMediaType, "image_source_unsupported_request", "Image task references require an enabled body memory budget.", nil)
		return nil, false
	}
	readCtx, cancel := context.WithTimeout(requestCtx, 60*time.Second)
	defer cancel()
	scope, release := httputil.WithRequestBodyMemoryScope(readCtx)
	defer release()

	plan, err := imagetaskref.Parse(scope, c.GetHeader("Content-Type"), body)
	if err != nil {
		writeImageTaskReferenceFailure(c, err)
		return nil, false
	}
	var partLimit int64
	if platform == service.PlatformOpenAI || platform == service.PlatformGrok {
		if !validateImageTaskReferenceForm(c, scope, platform, body) {
			return nil, false
		}
		if platform == service.PlatformOpenAI {
			partLimit = service.OpenAIImageMaxUploadPartSize
		}
	}
	locations, err := h.tasks.ResolveImageTaskSources(scope, owner, plan.Sources())
	if err != nil {
		writeImageTaskReferenceFailure(c, err)
		return nil, false
	}
	restored, contentType, err := plan.Materialize(scope, requestCtx, limit, partLimit, func(ctx context.Context, slot int, maxBytes int64) (imagetaskref.Image, error) {
		return h.tasks.ReadImageTaskSource(ctx, locations[slot], maxBytes)
	})
	if err != nil {
		writeImageTaskReferenceFailure(c, err)
		return nil, false
	}

	c.Request.Header.Set("Content-Type", contentType)
	c.Request.Header.Del("Content-Encoding")
	c.Request.Header.Del("Transfer-Encoding")
	c.Request.TransferEncoding = nil
	c.Request.GetBody = nil
	requestmodel.ResetRequestBody(c.Request, restored)
	return restored, true
}

func validateImageTaskReferenceForm(c *gin.Context, ctx context.Context, platform string, body []byte) bool {
	release, err := reserveImageTaskReferenceWorkspace(ctx, int64(len(body)), 6)
	if err != nil {
		writeImageTaskReferenceFailure(c, err)
		return false
	}
	defer release()
	if err := ctx.Err(); err != nil {
		writeImageTaskReferenceFailure(c, err)
		return false
	}
	contentType := c.GetHeader("Content-Type")
	if platform == service.PlatformOpenAI {
		if err := service.ValidateOpenAIImageTaskReferenceForm(ctx, contentType, body); err != nil {
			imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return false
		}
	} else if requestmodel.MultipartModelField(contentType, body) == "" {
		imageTaskJSONError(c, http.StatusBadRequest, "invalid_request_error", "model is required")
		return false
	}
	return true
}

// reserveImageTaskReferenceWorkspace accounts for the temporary multipart
// parser copies, image data URLs and audit JSON made by the existing pipeline.
func reserveImageTaskReferenceWorkspace(ctx context.Context, size, factor int64) (func(), error) {
	const headers = 64 << 10
	if size > (math.MaxInt64-headers)/factor {
		return nil, httputil.ErrRequestBodyMemoryBudget
	}
	scope, release := httputil.WithRequestBodyMemoryScope(ctx)
	if err := httputil.ReserveRequestBodyMemory(scope, factor*size+headers); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// JSON audit text can expand sixfold on escaping, with the growing encoder
// buffer, encoded bytes and parser copy alive together. Charge only the text,
// since the media data URLs already have a separate workspace reservation.
func reserveImageTaskReferenceAudit(c *gin.Context, enabled bool, prompt string, imageURLs []string, otherURLs ...string) (func(), bool) {
	if !enabled {
		return func() {}, true
	}
	size := int64(len(prompt))
	for _, list := range [][]string{imageURLs, otherURLs} {
		for _, text := range list {
			size += int64(len(text))
		}
	}
	if size == 0 {
		return func() {}, true
	}
	release, err := reserveImageTaskReferenceWorkspace(c.Request.Context(), size, 24)
	if err != nil {
		writeImageTaskReferenceFailure(c, err)
		return nil, false
	}
	return release, true
}

func trackImageTaskAuditWorkspace(c *gin.Context, enabled bool) (*httputil.ImageRequestAuditMemory, func()) {
	if !enabled {
		return nil, func() {}
	}
	requestCtx := c.Request.Context()
	auditCtx, memory := httputil.WithImageRequestAuditMemory(requestCtx)
	c.Request = c.Request.WithContext(auditCtx)
	return memory, func() { c.Request = c.Request.WithContext(requestCtx) }
}

func rejectImageTaskAuditOverload(c *gin.Context, memory *httputil.ImageRequestAuditMemory, decision *securityaudit.Decision) bool {
	if !memory.Exhausted() || (decision != nil && decision.Kind == securityaudit.DecisionBlock) {
		return false
	}
	writeImageTaskReferenceFailure(c, httputil.ErrRequestBodyMemoryBudget)
	return true
}

func writeImageTaskReferenceFailure(c *gin.Context, err error) {
	var source *service.ImageTaskSourceError
	switch {
	case errors.As(err, &source):
		writeImageTaskReferenceError(c, source.Status, source.Code, source.Message, source.Key)
	case errors.Is(err, httputil.ErrRequestBodyMemoryBudget):
		c.Header("Retry-After", "1")
		writeImageTaskReferenceError(c, http.StatusServiceUnavailable, "image_source_unavailable", "The server is temporarily out of image buffering capacity.", nil)
	case errors.Is(err, imagetaskref.ErrTooLarge):
		writeImageTaskReferenceError(c, http.StatusRequestEntityTooLarge, "image_source_too_large", err.Error(), nil)
	case errors.Is(err, imagetaskref.ErrPartTooLarge):
		writeImageTaskReferenceError(c, http.StatusBadRequest, "image_source_too_large", err.Error(), nil)
	case errors.Is(err, imagetaskref.ErrInvalid):
		writeImageTaskReferenceError(c, http.StatusBadRequest, "image_source_invalid_reference", "An image task reference is missing or invalid.", nil)
	default:
		writeImageTaskReferenceError(c, http.StatusServiceUnavailable, "image_source_unavailable", "The source image could not be restored.", nil)
	}
}

func writeImageTaskReferenceError(c *gin.Context, status int, code, message string, key *imagetaskref.Key) {
	c.Header("Cache-Control", "no-store")
	detail := gin.H{"type": code, "code": code, "message": message + " No task was created."}
	if key != nil {
		detail["source"] = key
	}
	c.JSON(status, gin.H{"error": detail})
}
