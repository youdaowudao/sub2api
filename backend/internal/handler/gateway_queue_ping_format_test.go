//go:build unit && !red_old

package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResolveSSEPingFormat(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newCtx := func(path string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path, nil)
		return c
	}

	cases := []struct {
		path string
		want SSEPingFormat
	}{
		{"/v1/chat/completions", SSEPingFormatComment},
		{"/chat/completions", SSEPingFormatComment},
		{"/v1/chat/completions/", SSEPingFormatComment},
		{"/antigravity/v1/chat/completions", SSEPingFormatComment},
		{"/v1/responses", SSEPingFormatComment},
		{"/responses", SSEPingFormatComment},
		{"/v1/responses/compact", SSEPingFormatComment},
		{"/backend-api/codex/responses", SSEPingFormatComment},
		{"/backend-api/codex/responses/compact", SSEPingFormatComment},
		{"/v1/messages", SSEPingFormatClaude},
		{"/antigravity/v1/messages", SSEPingFormatClaude},
		{"/", SSEPingFormatClaude},
		{"/v1/chat/completions_extra", SSEPingFormatClaude},
		{"/v1/responses_extra", SSEPingFormatClaude},
	}
	for _, tc := range cases {
		c := newCtx(tc.path)
		require.Equal(t, tc.want, resolveSSEPingFormat(c, SSEPingFormatClaude), tc.path)
		require.Equal(t, SSEPingFormatNone, resolveSSEPingFormat(c, SSEPingFormatNone), tc.path)
		require.Equal(t, SSEPingFormatComment, resolveSSEPingFormat(c, SSEPingFormatComment), tc.path)
	}

	t.Run("gin router full paths", func(t *testing.T) {
		r := gin.New()
		var got SSEPingFormat
		h := func(c *gin.Context) {
			got = resolveSSEPingFormat(c, SSEPingFormatClaude)
			c.Status(http.StatusOK)
		}
		for _, route := range []string{
			"/v1/chat/completions", "/chat/completions", "/v1/responses",
			"/v1/responses/*subpath", "/responses/*subpath", "/backend-api/codex/responses/*subpath",
			"/v1/messages", "/antigravity/v1/messages",
		} {
			r.POST(route, h)
		}
		for _, tc := range []struct {
			path string
			want SSEPingFormat
		}{
			{"/v1/chat/completions", SSEPingFormatComment},
			{"/chat/completions", SSEPingFormatComment},
			{"/v1/responses", SSEPingFormatComment},
			{"/v1/responses/compact", SSEPingFormatComment},
			{"/responses/compact", SSEPingFormatComment},
			{"/backend-api/codex/responses/compact", SSEPingFormatComment},
			{"/v1/messages", SSEPingFormatClaude},
			{"/antigravity/v1/messages", SSEPingFormatClaude},
		} {
			got = ""
			r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, tc.path, nil))
			require.Equal(t, tc.want, got, tc.path)
		}
	})

	t.Run("inbound endpoint key and nil context", func(t *testing.T) {
		for _, ep := range []string{EndpointChatCompletions, "/chat/completions", EndpointResponses, EndpointResponsesCompact} {
			c := newCtx("/")
			c.Set(ctxKeyInboundEndpoint, ep)
			require.Equal(t, SSEPingFormatComment, resolveSSEPingFormat(c, SSEPingFormatClaude), ep)
		}
		require.Equal(t, SSEPingFormatClaude, resolveSSEPingFormat(nil, SSEPingFormatClaude))
		require.Equal(t, SSEPingFormatNone, resolveSSEPingFormat(nil, SSEPingFormatNone))
	})
}
