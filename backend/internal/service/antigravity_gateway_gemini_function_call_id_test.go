//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func geminiPartsOf(t *testing.T, body []byte) [][]map[string]any {
	t.Helper()
	var payload struct {
		Contents []struct {
			Parts []map[string]any `json:"parts"`
		} `json:"contents"`
	}
	require.NoError(t, json.Unmarshal(body, &payload))
	out := make([][]map[string]any, 0, len(payload.Contents))
	for _, c := range payload.Contents {
		out = append(out, c.Parts)
	}
	return out
}

func idOf(part map[string]any, key string) string {
	m, _ := part[key].(map[string]any)
	id, _ := m["id"].(string)
	return id
}

func TestAntigravityGatewayService_ForwardGemini_FillsMissingFunctionCallIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := []byte(`{"contents":[
		{"role":"user","parts":[{"text":"run ls"}]},
		{"role":"model","parts":[{"functionCall":{"name":"run_command","args":{"cmd":"ls"}}}]},
		{"role":"user","parts":[{"functionResponse":{"name":"run_command","response":{"out":"a b"}}}]}
	]}`)
	writer := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(writer)
	c.Request = httptest.NewRequest(http.MethodPost, "/antigravity/v1beta/models/claude-sonnet-4-6:streamGenerateContent", bytes.NewReader(body))

	upstream := &queuedHTTPUpstreamStub{responses: []*http.Response{{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader("data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{}}}\n\n")),
	}}}
	svc := &AntigravityGatewayService{
		settingService: NewSettingService(&antigravitySettingRepoStub{}, &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}),
		tokenProvider:  &AntigravityTokenProvider{},
		httpUpstream:   upstream,
	}
	account := &Account{
		ID: 104, Name: "agy-claude", Platform: PlatformAntigravity, Type: AccountTypeOAuth, Status: StatusActive, Concurrency: 1,
		Credentials: map[string]any{"access_token": "token", "project_id": "project-104", "model_mapping": map[string]any{"claude-sonnet-4-6": "claude-sonnet-4-6"}},
	}

	_, err := svc.ForwardGemini(context.Background(), c, account, "claude-sonnet-4-6", "streamGenerateContent", true, body, false)
	require.NoError(t, err)
	require.Len(t, upstream.requestBodies, 1)

	var wrapped struct {
		Request json.RawMessage `json:"request"`
	}
	require.NoError(t, json.Unmarshal(upstream.requestBodies[0], &wrapped))
	parts := geminiPartsOf(t, wrapped.Request)
	callID := idOf(parts[1][0], "functionCall")
	require.NotEmpty(t, callID, "tool_use.id is required by the Claude upstream")
	require.Equal(t, callID, idOf(parts[2][0], "functionResponse"))
}
