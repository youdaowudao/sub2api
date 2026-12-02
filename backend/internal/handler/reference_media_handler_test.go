package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestReferenceMediaJSONRejectsMediaAndInvalidFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		ct, body string
		status   int
	}{
		{"multipart/form-data", "synthetic media", 400},
		{"video/mp4", "synthetic media", 400},
		{"application/json", `{"client_batch_id":"fixture","files":[],"body":"synthetic"}`, 400},
		{"application/json", `{"client_batch_id":"fixture","files":[{"size_bytes":1.5,"content_type":"video/mp4"}]}`, 400},
		{"application/json", `null`, 400},
		{"application/json", `{}` + `{}`, 400},
		{"application/json", `{"client_batch_id":"` + strings.Repeat("x", 17000) + `"}`, 413},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/v1/media/uploads", strings.NewReader(tc.body))
		c.Request.Header.Set("Content-Type", tc.ct)
		c.Request.Body = http.MaxBytesReader(w, c.Request.Body, 16*1024)
		_, err := decodeReferenceMediaJSON[service.ReferenceMediaCreate](c, "create")
		require.Error(t, err)
		require.Equal(t, tc.status, service.ReferenceMediaFailure(err, "create").Status)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/media/uploads", strings.NewReader(`{"client_batch_id":"fixture","files":[{"size_bytes":220000000,"content_type":"video/mp4"}]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	in, err := decodeReferenceMediaJSON[service.ReferenceMediaCreate](c, "create")
	require.NoError(t, err)
	require.Equal(t, int64(220000000), in.Files[0].SizeBytes)
}
