//go:build !red_old

package routes

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayRoutesApplyEffectiveLimitBeforePreread(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, allowlist := range []bool{false, true} {
		router := gin.New()
		RegisterGatewayRoutes(router, &handler.Handlers{Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{}, AsyncImage: handler.NewAsyncImageHandler(nil, nil)},
			servermiddleware.APIKeyAuthMiddleware(func(c *gin.Context) {
				id := int64(1)
				c.Set(string(servermiddleware.ContextKeyAPIKey), &service.APIKey{GroupID: &id, Group: allowlistGroup(service.PlatformOpenAI, allowlist, "fixture")})
				c.Next()
			}), nil, nil, nil, nil, nil,
			&config.Config{Server: config.ServerConfig{MaxRequestBodySize: 128}, Gateway: config.GatewayConfig{MaxBodySize: 1 << 20, TextMaxBodySize: 1 << 20, RequestBodyMemoryBudgetBytes: 1 << 20}})
		raw := `{"model":"fixture","prompt":"` + strings.Repeat("sample ", 40) + `"}`
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		_, err := writer.Write([]byte(raw))
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		for _, path := range []string{"/v1/videos", "/videos"} {
			for _, encoding := range []string{"identity", "gzip"} {
				body := []byte(raw)
				if encoding == "gzip" {
					body = compressed.Bytes()
				}
				req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Content-Encoding", encoding)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				require.Equal(t, http.StatusRequestEntityTooLarge, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "128")
				require.Contains(t, w.Body.String(), "请改用图片链接")
			}
		}
	}
}
