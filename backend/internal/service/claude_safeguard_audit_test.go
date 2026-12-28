package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRedactContentModerationSecrets_PreservesNormalURLsAndRedactsCredentials(t *testing.T) {
	input := strings.Join([]string{
		"访问 https://www.anthropic.com/legal/aup 与 https://platform.openai.com/docs/guides/safety/moderation/overview/quickstart 排查",
		"带参链接 https://claude.com/form/cyber-use-case?token=sec_tok_987654&utm_source=cli",
		`JSON转义带参 https://claude.com/form/cyber-use-case?mode=1\u0026token=json_esc_tok_555\u0026api_key=json_esc_key_666\u0026utm_medium=web\n下一行`,
		"HTML转义带参 https://claude.com/form/cyber-use-case?mode=1&amp;sig=html_esc_sig_777&amp;page=2",
		"内网认证 https://admin:MyP@ssw0rd123@internal.corp.example:8443/v1/login",
		"UUID 550e8400-e29b-41d4-a716-446655440000 哈希 cf5bbdc4cd508f3aaf0d2070d529d4a4ac29099f8ecc357f696df28e1df91554",
		"JSON {\"api_key\":\"sk-ant-api03-abcdefghijk123456\",\"fallback_credit_token\":\"tk_ref_01XFDUDY12345\",\"password\":\"superSecretPassword\"}",
		"路径 backend/internal/service/openai/gateway/responses/handler.go",
		"带斜杠密钥 aB3dE9fG1hJ2kL4m/N5pQ6rS7tU8vW9xY/z0Ab1Cd2Ef3Gh4Ij5K",
	}, "\n")

	out := redactContentModerationSecrets(input)

	// 普通 URL（含多级长路径）与代码相对路径保留
	require.Contains(t, out, "https://www.anthropic.com/legal/aup")
	require.Contains(t, out, "https://platform.openai.com/docs/guides/safety/moderation/overview/quickstart")
	require.Contains(t, out, "backend/internal/service/openai/gateway/responses/handler.go")
	require.NotContains(t, out, "aB3dE9fG1hJ2kL4m/N5pQ6rS7tU8vW9xY/z0Ab1Cd2Ef3Gh4Ij5K")

	// URL 敏感参数与 userinfo 脱敏，非敏感参数保留
	require.Contains(t, out, "https://claude.com/form/cyber-use-case?token=[已脱敏]&utm_source=cli")
	require.NotContains(t, out, "sec_tok_987654")
	require.Contains(t, out, `https://claude.com/form/cyber-use-case?mode=1\u0026token=[已脱敏]\u0026api_key=[已脱敏]\u0026utm_medium=web\n下一行`)
	require.NotContains(t, out, "json_esc_tok_555")
	require.NotContains(t, out, "json_esc_key_666")
	require.Contains(t, out, "https://claude.com/form/cyber-use-case?mode=1&amp;sig=[已脱敏]&amp;page=2")
	require.NotContains(t, out, "html_esc_sig_777")
	require.Contains(t, out, "https://[已脱敏]@internal.corp.example:8443/v1/login")
	require.NotContains(t, out, "MyP@ssw0rd123")

	// UUID、Hash、API Key、fallback_credit_token、密码全部脱敏
	require.NotContains(t, out, "550e8400-e29b-41d4-a716-446655440000")
	require.NotContains(t, out, "cf5bbdc4cd508f3aaf0d2070d529d4a4ac29099f8ecc357f696df28e1df91554")
	require.NotContains(t, out, "sk-ant-api03-abcdefghijk123456")
	require.NotContains(t, out, "tk_ref_01XFDUDY12345")
	require.NotContains(t, out, "superSecretPassword")
}

func TestRedactContentModerationSecrets_URLCredentialBoundaries(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"https://[::1]/p?sig=abc&page=2", "https://[::1]/p?sig=[已脱敏]&page=2"},
		{"https://demo:pass@[2001:db8::1]:8443/p?%74oken=abc&%70age=2", "https://[已脱敏]@[2001:db8::1]:8443/p?%74oken=[已脱敏]&%70age=2"},
		{`https://example.test/p?mode=1\u0026%61pi%5fkey=abc\u0026page=2`, `https://example.test/p?mode=1\u0026%61pi%5fkey=[已脱敏]\u0026page=2`},
		{"https://example.test/p?mode=1&amp;%73ig=abc&amp;%70age=2", "https://example.test/p?mode=1&amp;%73ig=[已脱敏]&amp;%70age=2"},
		{"[https://[::1]/p?sig=abc]", "[https://[::1]/p?sig=[已脱敏]]"},
		{"https://example.test/p?%70age=2&%74oken%58=kept", "https://example.test/p?%70age=2&%74oken%58=kept"},
	} {
		require.Equal(t, tc.want, redactContentModerationSecrets(tc.input))
	}
}

func TestCyberSessionExplicitBlockKey_ClaudeCodeSignals(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("x_claude_code_session_id_header", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		c.Request.Header.Set("X-Claude-Code-Session-Id", "550e8400-e29b-41d4-a716-446655440000")
		key := CyberSessionExplicitBlockKey(7, c, []byte(`{"messages":[{"role":"user","content":"hi"}]}`))
		require.NotEmpty(t, key)
	})

	t.Run("structured_json_metadata_user_id", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		body := []byte(`{"metadata":{"user_id":"{\"device_id\":\"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\",\"session_id\":\"550e8400-e29b-41d4-a716-446655440000\"}"},"messages":[]}`)
		key := CyberSessionExplicitBlockKey(7, c, body)
		require.NotEmpty(t, key)
	})

	t.Run("bare_static_metadata_user_id_is_not_treated_as_session", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		body := []byte(`{"metadata":{"user_id":"customer-42"},"messages":[]}`)
		key := CyberSessionExplicitBlockKey(7, c, body)
		require.Empty(t, key, "bare user_id must not block across unrelated sessions")
	})
}

func TestGatewayCompatErrorWriters_EmitSSEFramesWhenStreamAlreadyCommitted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("chat_completions_error_writer_after_keepalive", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		c.Writer.Header().Set("Content-Type", "text/event-stream")
		c.Writer.WriteHeader(http.StatusOK)
		_, _ = c.Writer.Write([]byte(": keepalive\n\n"))

		writeGatewayCCError(c, http.StatusBadRequest, "invalid_request_error", "Output blocked by content filtering policy")

		require.Equal(t, http.StatusOK, rec.Code)
		out := rec.Body.String()
		require.Contains(t, out, "data: {")
		require.Contains(t, out, `"invalid_request_error"`)
		require.Contains(t, out, "Output blocked by content filtering policy")
	})

	t.Run("responses_error_writer_after_keepalive", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Writer.Header().Set("Content-Type", "text/event-stream")
		c.Writer.WriteHeader(http.StatusOK)
		_, _ = c.Writer.Write([]byte(": keepalive\n\n"))

		writeResponsesError(c, http.StatusBadRequest, "invalid_request_error", "Request blocked by safeguards")

		require.Equal(t, http.StatusOK, rec.Code)
		out := rec.Body.String()
		require.Contains(t, out, "event: response.failed\ndata: {")
		require.Contains(t, out, `"invalid_request_error"`)
		require.Contains(t, out, "Request blocked by safeguards")
	})
}

// These entrypoint regressions use only symbols that were present before the
// official update, so the old side can fail on the missing business behavior.
func TestGatewayServiceHandleErrorResponse_SafeguardUsesGovernanceMark(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	svc := &GatewayService{}
	account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeOAuth}
	resp := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"type":"error","error":{"type":"invalid_request_error","message":"This request triggered cyber-related safeguards."}}`))}
	_, err := svc.handleErrorResponse(context.Background(), resp, c, account, "claude-opus-4-6")
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	mark := GetOpsCyberPolicy(c)
	require.NotNil(t, mark)
	require.Equal(t, "claude_safeguard", mark.Code)
}

func TestOpenAIGatewayErrorResponse_OrdinarySafetyIsSeparateEvidence(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	resp := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"req-safety-red"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"type":"invalid_request_error","code":"content_policy_violation","message":"Your request violates our usage policy."}}`))}
	_, err := svc.handleErrorResponse(context.Background(), resp, c, account, nil, "gpt-5.4")
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Nil(t, GetOpsCyberPolicy(c))
	// The new audit handler reads this mark. Checking its presence also works
	// when the typed reader has not yet been introduced on the old side.
	value, exists := c.Get("ops_openai_safety")
	require.True(t, exists)
	require.NotNil(t, value)
}

func TestFinishAnthropicCompatStreamFailure_SafeguardKeepsObservedUsage(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	result := &ForwardResult{RequestID: "req-partial", Model: "claude-opus-4-6", Stream: true, Usage: ClaudeUsage{InputTokens: 15, OutputTokens: 2, CacheReadInputTokens: 25}}
	originalSize := c.Writer.Size()
	_, _ = c.Writer.WriteString("data: {}\n\n")
	failure := &anthropicCompatStreamFailure{err: &sseStreamErrorEventError{RawData: `{"type":"error","error":{"type":"invalid_request_error","message":"This request triggered cyber-related safeguards."}}`}}
	writes := 0
	actual, err := finishAnthropicCompatStreamFailure(c, originalSize, failure, result, func() { writes++ })
	require.Error(t, err)
	require.Equal(t, 1, writes)
	require.Same(t, result, actual)
	require.Equal(t, 25, actual.Usage.CacheReadInputTokens)
}

func TestPolicyErrorAndSafetyExclusions_AvoidFalsePositives(t *testing.T) {
	t.Run("non_content_policy_errors_do_not_trigger_openai_or_claude_safety", func(t *testing.T) {
		nonSafetyPayloads := []struct {
			name    string
			status  int
			payload string
		}{
			{
				name:    "ip_access_policy_403",
				status:  http.StatusForbidden,
				payload: `{"error":{"type":"policy_error","message":"IP address is blocked by organization access policy."}}`,
			},
			{
				name:    "data_retention_policy_400",
				status:  http.StatusBadRequest,
				payload: `{"error":{"type":"policy_error","message":"Request rejected by data retention policy."}}`,
			},
			{
				name:    "policy_error_with_param",
				status:  http.StatusBadRequest,
				payload: `{"error":{"type":"policy_error","param":"model","message":"Model access restricted by usage policy."}}`,
			},
			{
				name:    "org_disabled_policy_error",
				status:  http.StatusForbidden,
				payload: `{"error":{"type":"policy_error","message":"Your organization has been disabled."}}`,
			},
		}
		for _, tc := range nonSafetyPayloads {
			t.Run(tc.name, func(t *testing.T) {
				hitOpenAI, _, _, _, _ := DetectOpenAIUpstreamSafetyRefusal(tc.status, []byte(tc.payload))
				require.False(t, hitOpenAI, "OpenAI detector must not classify %s as content safety", tc.name)
				hitClaude, _, _ := DetectClaudeSafeguardError(tc.status, []byte(tc.payload))
				require.False(t, hitClaude, "Claude detector must not classify %s as safeguard", tc.name)
			})
		}
	})

	t.Run("content_safety_policy_error_still_matches", func(t *testing.T) {
		payload := []byte(`{"error":{"type":"policy_error","message":"Request blocked by content policy for harmful content."}}`)
		hitOpenAI, _, _, catOpenAI, _ := DetectOpenAIUpstreamSafetyRefusal(http.StatusBadRequest, payload)
		require.True(t, hitOpenAI)
		require.Equal(t, "openai_safety:content_policy", catOpenAI)

		hitClaude, _, _ := DetectClaudeSafeguardError(http.StatusBadRequest, payload)
		require.True(t, hitClaude)
	})
}
