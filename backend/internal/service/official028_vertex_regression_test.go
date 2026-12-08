//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/antigravity"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Use the pre-existing Forward entry and fixtures, so the RED side exercises
// behavior rather than failing to compile against a newly added renderer API.
func TestOfficial028VertexNonStreamSignatures(t *testing.T) {
	upstream := `{"candidates":[{"content":{"parts":[{"thought":true,"text":"plan","thoughtSignature":"THOUGHT"},{"functionCall":{"name":"Read"},"thoughtSignature":"CALL"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"cachedContentTokenCount":800,"candidatesTokenCount":6,"thoughtsTokenCount":4}}`
	svc, transport := newGeminiVertexAPIKeyTestService()
	transport.response = &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(upstream))}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	body := []byte(`{"model":"gemini-3-flash-preview","max_tokens":64,"thinking":{"type":"enabled","budget_tokens":32},"messages":[{"role":"user","content":"hello"}]}`)
	result, err := svc.Forward(context.Background(), c, geminiVertexAPIKeyTestAccount(""), body)
	require.NoError(t, err)
	require.NotNil(t, result)
	response := gjson.Parse(recorder.Body.String())
	require.Equal(t, "vertex-thought-v1:THOUGHT", response.Get("content.0.signature").String())
	require.Equal(t, "CALL", response.Get("content.1.signature").String())
	require.True(t, response.Get("content.1.input").IsObject())
	require.Equal(t, int64(800), response.Get("usage.cache_read_input_tokens").Int())
	require.Equal(t, 200, result.Usage.InputTokens)
	require.Equal(t, 800, result.Usage.CacheReadInputTokens)
	require.Equal(t, 10, result.Usage.OutputTokens)
	wire, err := io.ReadAll(transport.lastReq.Body)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(wire, "generationConfig.thinkingConfig.includeThoughts").Bool())
}

func TestOfficial028AntigravityRefusalFinish(t *testing.T) {
	body := []byte(`{"candidates":[{"content":{"parts":[{"text":"filtered"}]},"finishReason":"SAFETY"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2}}`)
	converted, usage, err := antigravity.TransformGeminiToClaude(body, "gemini-3-flash-preview")
	require.NoError(t, err)
	require.Equal(t, "refusal", gjson.GetBytes(converted, "stop_reason").String())
	require.Equal(t, 5, usage.InputTokens)
	require.Equal(t, 2, usage.OutputTokens)
	processor := antigravity.NewStreamingProcessor("gemini-3-flash-preview")
	wire := string(processor.ProcessLine("data: " + string(body)))
	tail, _ := processor.Finish()
	wire += string(tail)
	require.Contains(t, wire, `"stop_reason":"refusal"`)
}
