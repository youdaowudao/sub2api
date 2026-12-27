//go:build unit && !red_old

package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIStreamFailedErrorPassthroughMessage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	payload := []byte(internalHintErrorPayload(2))

	t.Run("custom_message_matched", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, streamFailedCustomMessage, false)
		message, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.True(t, ok)
		require.Equal(t, streamFailedCustomMessage, message)
	})

	t.Run("passthrough_body_keeps_upstream_text", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, streamFailedCustomMessage, true)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("no_rule_bound", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("keyword_mismatch", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, "some_other_upstream", streamFailedCustomMessage, false)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("platform_mismatch", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformAnthropic, streamFailedInternalHint, streamFailedCustomMessage, false)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("empty_custom_message_ignored", func(t *testing.T) {
		// Validate() 拒绝这种规则，但数据库里可能存在绕过校验的历史配置；
		// 空文案不能把客户端消息改写成空串。
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, "", false)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("whitespace_custom_message_ignored", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, "   ", false)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.failed")
		require.False(t, ok)
	})

	t.Run("error_code_rule_matches_semantic_status", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindErrorCodeCustomMessageRule(c, PlatformOpenAI, http.StatusTooManyRequests, streamFailedCustomMessage)
		rateLimited := []byte(`{"type":"response.failed","response":{"status":"failed","error":{"type":"requests","code":"rate_limit_exceeded","message":"Rate limit reached"}}}`)
		message, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, rateLimited, "response.failed")
		require.True(t, ok)
		require.Equal(t, streamFailedCustomMessage, message)
	})

	t.Run("non_terminal_event_ignored", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		bindCustomMessagePassthroughRule(c, PlatformOpenAI, streamFailedInternalHint, streamFailedCustomMessage, false)
		_, ok := openAIStreamFailedErrorPassthroughMessage(c, PlatformOpenAI, payload, "response.output_text.delta")
		require.False(t, ok)
	})
}

func TestRewriteOpenAIStreamFailedErrorMessage(t *testing.T) {
	const custom = "响应中断，请重试"

	t.Run("response_failed_nested", func(t *testing.T) {
		payload := []byte(`{"type":"response.failed","sequence_number":2,"response":{"id":"resp_demo","status":"failed","error":{"type":"server_error","code":"server_error","message":"leak"}}}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "response.error.message").String())
		require.Equal(t, "server_error", gjson.GetBytes(out, "response.error.code").String())
		require.Equal(t, "response.failed", gjson.GetBytes(out, "type").String())
		require.Equal(t, int64(2), gjson.GetBytes(out, "sequence_number").Int())
	})

	t.Run("error_nested", func(t *testing.T) {
		payload := []byte(`{"type":"error","sequence_number":2,"error":{"type":"server_error","code":"server_error","message":"leak"}}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "error.message").String())
		require.Equal(t, "server_error", gjson.GetBytes(out, "error.code").String())
	})

	t.Run("flat_message", func(t *testing.T) {
		payload := []byte(`{"type":"error","code":"server_error","message":"leak"}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "message").String())
		require.Equal(t, "server_error", gjson.GetBytes(out, "code").String())
	})

	t.Run("duplicate_nested_and_flat_copies_all_rewritten", func(t *testing.T) {
		payload := []byte(`{"type":"error","error":{"message":"leak"},"detail":"leak","message":"leak"}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "error.message").String())
		require.Equal(t, custom, gjson.GetBytes(out, "detail").String())
		require.Equal(t, custom, gjson.GetBytes(out, "message").String())
	})

	t.Run("string_error_field", func(t *testing.T) {
		payload := []byte(`{"type":"error","code":"server_error","error":"leak"}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "error").String())
		require.Equal(t, "server_error", gjson.GetBytes(out, "code").String())
	})

	t.Run("detail_only", func(t *testing.T) {
		payload := []byte(`{"type":"error","detail":"leak"}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.True(t, changed)
		require.Equal(t, custom, gjson.GetBytes(out, "detail").String())
	})

	t.Run("non_string_fields_keep_their_type", func(t *testing.T) {
		// null / 数组 / 对象字段不能被改写成字符串，否则会破坏客户端解析；未知结构
		// 宁可保持原文（运维侧仍有记录）。
		for _, payload := range []string{
			`{"type":"error","error":null,"detail":["leak"]}`,
			`{"type":"error","detail":{"message":"leak"}}`,
		} {
			out, changed := rewriteOpenAIStreamFailedErrorMessage([]byte(payload), custom)
			require.False(t, changed)
			require.JSONEq(t, payload, string(out))
		}
	})

	t.Run("no_known_message_field_is_unchanged", func(t *testing.T) {
		payload := []byte(`{"type":"response.failed","response":{"status":"failed"}}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.False(t, changed)
		require.JSONEq(t, string(payload), string(out))
	})

	t.Run("already_equal_is_unchanged", func(t *testing.T) {
		payload := []byte(`{"type":"error","error":{"message":"响应中断，请重试"}}`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.False(t, changed)
		require.JSONEq(t, string(payload), string(out))
	})

	t.Run("invalid_json_is_unchanged", func(t *testing.T) {
		payload := []byte(`not json`)
		out, changed := rewriteOpenAIStreamFailedErrorMessage(payload, custom)
		require.False(t, changed)
		require.Equal(t, string(payload), string(out))
	})
}
