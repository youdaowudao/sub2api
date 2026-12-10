package middleware

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// AbortWithRequestBodyReadFailure writes the shared response for a failed body
// read in middleware that inspects the body before the handler. It applies the
// same classification, client message, protocol-shaped error body and
// payload-free diagnostics as the gateway handlers, so a body read in
// middleware fails exactly as it would in the handler.
func AbortWithRequestBodyReadFailure(c *gin.Context, component string, err error) {
	failure := httputil.DescribeRequestBodyReadFailure(c.Request, err)
	if failure.Kind != httputil.RequestBodyReadErrorMaxBytes {
		logRequestBodyReadFailure(c, component, failure)
	}
	message := failure.ClientMessage()
	if limit := httputil.VideoRelayBodyLimit(c.Request.Context()); limit > 0 && failure.Kind == httputil.RequestBodyReadErrorMaxBytes {
		message = httputil.VideoRelayBodySizeMessage(limit)
	}
	writeGatewayInvalidRequest(c, failure.Status, ResponsesUploadFailureMessage(c, failure.Status, message))
	c.Abort()
}

const responsesUploadOriginalKey = "responses_upload_original_error"

type responsesUploadOriginal struct {
	status  int
	message string
}

// ResponsesUploadFailureMessage runs only at existing request body read
// failure exits. Retain the original text for stable Ops grouping.
func ResponsesUploadFailureMessage(c *gin.Context, status int, message string) string {
	if c.Request.Method != http.MethodPost || !httputil.IsResponsesUploadAdvicePath(c.FullPath()) {
		return message
	}
	display := httputil.ResponsesUploadFailureMessage(status, message)
	if display != message {
		c.Set(responsesUploadOriginalKey, responsesUploadOriginal{status: status, message: message})
	}
	return display
}

// OriginalResponsesUploadFailureMessage returns the original message when
// the gateway wrote upload advice for the status being logged.
func OriginalResponsesUploadFailureMessage(c *gin.Context, status int) (string, bool) {
	value, _ := c.Get(responsesUploadOriginalKey)
	original, ok := value.(responsesUploadOriginal)
	return original.message, ok && original.status == status
}

func logRequestBodyReadFailure(c *gin.Context, component string, failure httputil.RequestBodyReadFailure) {
	fields := append([]zap.Field{zap.String("component", component)}, failure.LogFields()...)
	logger.FromContext(c.Request.Context()).Warn("read request body failed", fields...)
}
