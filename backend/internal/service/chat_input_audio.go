package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
)

// Other request-scoped errors can be returned by a real upstream. Only the
// typed local validation path sets this Ops code, which is reset by the next
// SetOpsLocalErrorType call. It never changes the client error envelope.
const OpsLocalInputAudioValidationCode = "local_input_audio_validation"

func writeChatInputAudioValidationError(ctx *gin.Context, err error) bool {
	var validationErr *apicompat.InputAudioValidationError
	if !errors.As(err, &validationErr) {
		return false
	}
	const errorType = "invalid_request_error"
	MarkOpsRequestScopedError(ctx, errorType)
	if ctx.Writer.Written() && strings.HasPrefix(ctx.Writer.Header().Get("Content-Type"), "text/event-stream") {
		MarkResponseCommitted(ctx)
		MarkOpsStreamErrorValue(ctx, OpsStreamError{
			ErrType:        errorType,
			Message:        err.Error(),
			IntendedStatus: http.StatusBadRequest,
			RequestScoped:  true,
		})
		payload, _ := json.Marshal(gin.H{"error": gin.H{
			"type":    errorType,
			"message": err.Error(),
		}})
		_, _ = fmt.Fprintf(ctx.Writer, "data: %s\n\n", payload)
		ctx.Writer.Flush()
	} else {
		ctx.Set(OpsLocalErrorCodeKey, OpsLocalInputAudioValidationCode)
		writeChatCompletionsError(ctx, http.StatusBadRequest, errorType, err.Error())
	}
	return true
}
