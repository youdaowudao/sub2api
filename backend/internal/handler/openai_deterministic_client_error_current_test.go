//go:build !red_old

package handler

import (
	"errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openaivideo"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestShouldReportOpenAIHTTPAccountFailure_SkipsRequestScopedClientErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("request scoped client error is not reported as account failure", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		service.MarkOpsRequestScopedError(c, "invalid_request_error")
		require.False(t, shouldReportOpenAIHTTPAccountFailure(c, errors.New("non-streaming openai protocol error: bad request")))
	})

	t.Run("non-request-scoped upstream error is reported as account failure", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.True(t, shouldReportOpenAIHTTPAccountFailure(c, errors.New("non-streaming openai protocol error: upstream failure")))
	})

	t.Run("video working-memory contention is not reported as account failure", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.False(t, shouldReportOpenAIHTTPAccountFailure(c, openaivideo.NewMemoryLimitError()))
	})

	t.Run("nil error is not reported", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.False(t, shouldReportOpenAIHTTPAccountFailure(c, nil))
	})
}
