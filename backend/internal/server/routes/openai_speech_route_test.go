//go:build !red_old

package routes

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAISpeechRoutesUseOriginalIngressChecks(t *testing.T) {
	for _, path := range []string{"/v1/audio/speech", "/audio/speech"} {
		t.Run(path, func(t *testing.T) {
			for _, tc := range []struct {
				name, platform, body string
				allowed              bool
				want                 int
			}{
				{"openai_reaches_handler", service.PlatformOpenAI, `{"model":"public","input":"hello","voice":"nova"}`, true, 500}, // no subject stub
				{"allowlist", service.PlatformOpenAI, `{"model":"blocked","input":"hello","voice":"nova"}`, true, 404},
				{"conflicting_input", service.PlatformOpenAI, `{"model":"public","input":"secret","input":"other","voice":"nova"}`, true, 400},
				{"duplicate_model", service.PlatformOpenAI, `{"model":"public","model":"public","input":"hello","voice":"nova"}`, true, 400},
				{"composite", service.PlatformComposite, `{"model":"public","input":"hello","voice":"nova"}`, true, 404},
				{"grok", service.PlatformGrok, `{"model":"public","input":"hello","voice":"nova"}`, true, 404},
				{"gemini", service.PlatformGemini, `{"model":"public","input":"hello","voice":"nova"}`, true, 404},
			} {
				t.Run(tc.name, func(t *testing.T) {
					router := newGatewayRoutesTestRouterWithGroup(allowlistGroup(tc.platform, tc.allowed, "public"))
					req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					require.Equal(t, tc.want, w.Code, w.Body.String())
					require.NotContains(t, w.Body.String(), "secret")
				})
			}
		})
	}
}

func TestOpenAISpeechRoutesTextLimitMemoryAndAuthentication(t *testing.T) {
	for _, tc := range []struct {
		name          string
		limit, budget int64
		authenticate  bool
		compressed    bool
		body          string
		want          int
	}{
		{"text_limit", 64, 1024, true, false, `{"model":"public","input":"` + strings.Repeat("x", 128) + `","voice":"nova"}`, 413},
		{"decoded_text_limit", 256, 4096, true, true, `{"model":"public","input":"` + strings.Repeat("x", 1024) + `","voice":"nova"}`, 413},
		{"shared_budget", 1024, 4, true, false, `{"model":"public","input":"hello","voice":"nova"}`, 503},
		{"unauthenticated", 1024, 1024, false, false, `{"model":"public","input":"hello","voice":"nova"}`, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			RegisterGatewayRoutes(router, &handler.Handlers{
				Gateway: &handler.GatewayHandler{}, OpenAIGateway: &handler.OpenAIGatewayHandler{},
				AsyncImage: handler.NewAsyncImageHandler(nil, nil),
			}, middleware.APIKeyAuthMiddleware(func(c *gin.Context) {
				if !tc.authenticate {
					c.AbortWithStatus(401)
					return
				}
				groupID := int64(1)
				c.Set(string(middleware.ContextKeyAPIKey), &service.APIKey{GroupID: &groupID, Group: allowlistGroup(service.PlatformOpenAI, true, "public")})
				c.Next()
			}), nil, nil, nil, nil, nil, &config.Config{Gateway: config.GatewayConfig{
				MaxBodySize: 1 << 20, TextMaxBodySize: tc.limit, RequestBodyMemoryBudgetBytes: tc.budget,
			}})
			for _, path := range []string{"/v1/audio/speech", "/audio/speech"} {
				var body io.Reader = strings.NewReader(tc.body)
				if tc.compressed {
					var buf bytes.Buffer
					zw := gzip.NewWriter(&buf)
					_, err := zw.Write([]byte(tc.body))
					require.NoError(t, err)
					require.NoError(t, zw.Close())
					require.Less(t, int64(buf.Len()), tc.limit, "wire body must fit; decoded body must not")
					body = &buf
				}
				req := httptest.NewRequest(http.MethodPost, path, body)
				if tc.compressed {
					req.Header.Set("Content-Encoding", "gzip")
				}
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				require.Equal(t, tc.want, w.Code, "%s: %s", path, w.Body.String())
			}
		})
	}
}
