//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/stretchr/testify/require"
)

func TestApplyChatCompletionsAnthropicAutoCache_AccountAndModelGuard(t *testing.T) {
	chatBody := []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`)

	t.Run("skips non-api-key account types", func(t *testing.T) {
		for _, accountType := range []string{
			AccountTypeOAuth,
			AccountTypeSetupToken,
			AccountTypeServiceAccount,
			AccountTypeBedrock,
		} {
			req := &apicompat.AnthropicRequest{Model: "claude-opus-5-5"}
			applyChatCompletionsAnthropicAutoCache(&Account{Platform: PlatformAnthropic, Type: accountType}, "claude-opus-5-5", chatBody, req)
			require.Nil(t, req.CacheControl, "account type %s should not get top-level cache_control", accountType)
		}
	})

	t.Run("skips nil inputs and keeps existing cache_control", func(t *testing.T) {
		req := &apicompat.AnthropicRequest{Model: "claude-opus-5-5"}
		applyChatCompletionsAnthropicAutoCache(nil, "claude-opus-5-5", chatBody, req)
		require.Nil(t, req.CacheControl)

		existing := &apicompat.AnthropicCacheControl{Type: "ephemeral", TTL: "1h"}
		req.CacheControl = existing
		applyChatCompletionsAnthropicAutoCache(&Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}, "claude-opus-5-5", chatBody, req)
		require.Same(t, existing, req.CacheControl)
	})

	t.Run("matches claude models case-insensitively and ignores other families", func(t *testing.T) {
		apiKeyAcc := &Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}
		for _, model := range []string{"claude-opus-5-5", "CLAUDE-SONNET-4-6", "anthropic/claude-fable-5-2"} {
			req := &apicompat.AnthropicRequest{Model: model}
			applyChatCompletionsAnthropicAutoCache(apiKeyAcc, model, chatBody, req)
			require.Equal(t, &apicompat.AnthropicCacheControl{Type: "ephemeral"}, req.CacheControl, model)
		}
		for _, model := range []string{"deepseek-v4", "glm-4.7", "kimi-k3", "gpt-5.5"} {
			req := &apicompat.AnthropicRequest{Model: model}
			applyChatCompletionsAnthropicAutoCache(apiKeyAcc, model, chatBody, req)
			require.Nil(t, req.CacheControl, model)
		}
	})

	t.Run("trims client cache_control whitespace and falls back on non-ephemeral type", func(t *testing.T) {
		apiKeyAcc := &Account{Platform: PlatformAnthropic, Type: AccountTypeAPIKey}

		req := &apicompat.AnthropicRequest{Model: "claude-opus-5-5"}
		applyChatCompletionsAnthropicAutoCache(apiKeyAcc, "claude-opus-5-5",
			[]byte(`{"model":"claude-opus-5-5","cache_control":{"type":" ephemeral ","ttl":"   "},"messages":[{"role":"user","content":"hi"}]}`), req)
		require.Equal(t, &apicompat.AnthropicCacheControl{Type: "ephemeral"}, req.CacheControl)

		req2 := &apicompat.AnthropicRequest{Model: "claude-opus-5-5"}
		applyChatCompletionsAnthropicAutoCache(apiKeyAcc, "claude-opus-5-5",
			[]byte(`{"model":"claude-opus-5-5","cache_control":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`), req2)
		require.Equal(t, &apicompat.AnthropicCacheControl{Type: "ephemeral"}, req2.CacheControl)
	})
}
