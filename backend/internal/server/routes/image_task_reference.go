package routes

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/imagetaskref"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func imageTaskReferenceAdmission(bodyLimit int64, budgetEnabled bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		values := c.Request.Header.Values("Content-Type")
		for _, value := range values {
			kind := imagetaskref.MediaType(value)
			if kind == "" {
				continue
			}
			if len(values) != 1 || !budgetEnabled || !acceptsImageTaskReference(c.Request, kind) ||
				!imagetaskref.ValidContentType(value, kind) {
				code := "image_source_unsupported_request"
				c.Header("Cache-Control", "no-store")
				c.AbortWithStatusJSON(http.StatusUnsupportedMediaType, gin.H{"error": gin.H{
					"type": code, "code": code, "message": "Image task references require a supported asynchronous edit route and enabled body memory budget. No task was created.",
				}})
				return
			}
			c.Request = c.Request.WithContext(httputil.WithDecodedRequestBodyLimit(c.Request.Context(), bodyLimit))
			break
		}
		c.Next()
	}
}

func acceptsImageTaskReference(req *http.Request, kind string) bool {
	if req.Method != http.MethodPost {
		return false
	}
	switch kind {
	case imagetaskref.Multipart:
		return req.URL.Path == "/v1/images/edits/async" || req.URL.Path == "/images/edits/async"
	case imagetaskref.JSON:
		modelAction, ok := strings.CutPrefix(req.URL.Path, "/v1beta/models/")
		model, action := strings.CutSuffix(modelAction, ":generateContent/async")
		return ok && action && service.IsSafeGeminiModelPathSegment(model)
	default:
		return false
	}
}
