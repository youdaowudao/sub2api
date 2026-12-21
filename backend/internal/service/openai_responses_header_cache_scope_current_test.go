//go:build !red_old

package service

import (
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestResponsesHeaderPromptCacheKeyScope(t *testing.T) {
	for _, tc := range []struct {
		path      string
		transport OpenAIClientTransport
		keyID     int64
	}{
		{"/v1/responses/compact", OpenAIClientTransportHTTP, 1},
		{"/v1/chat/completions", OpenAIClientTransportHTTP, 1},
		{"/v1/responses", OpenAIClientTransportWS, 1},
		{"/v1/responses", OpenAIClientTransportHTTP, 0},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, tc.path, nil)
		c.Request.Header.Set("X-Session-Id", "s1")
		SetOpenAIClientTransport(c, tc.transport)
		require.Empty(t, responsesHeaderPromptCacheKey(c, tc.keyID))
	}
}
