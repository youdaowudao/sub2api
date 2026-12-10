package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResponsesUploadFailureAdvice(t *testing.T) {
	const limited = "Request body too large, limit is 64B"
	const bilingual = limited + " 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。"

	for _, tc := range []struct {
		name, method, route, path, message string
	}{
		{"root", http.MethodPost, "/responses", "/responses", bilingual},
		{"v1", http.MethodPost, "/v1/responses", "/v1/responses", bilingual},
		{"compact", http.MethodPost, "/responses/*subpath", "/responses/compact", limited},
		{"direct", http.MethodPost, "/backend-api/codex/responses", "/backend-api/codex/responses", limited},
		{"patch", http.MethodPatch, "/responses", "/responses", limited},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.Handle(tc.method, tc.route, func(c *gin.Context) {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64)
			}, RejectConflictingRequestFields(), func(c *gin.Context) {
				t.Error("oversized request reached the handler")
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(strings.Repeat("x", 65)))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
			require.JSONEq(t, "{\"error\":{\"type\":\"invalid_request_error\",\"message\":\""+tc.message+"\"}}", rec.Body.String())
		})
	}
}
