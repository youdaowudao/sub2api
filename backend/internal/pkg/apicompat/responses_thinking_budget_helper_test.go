//go:build !red_old

package apicompat

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEnsureMaxTokensAboveThinkingBudgetIgnoresNonEnabledThinking(t *testing.T) {
	adaptive := &AnthropicRequest{MaxTokens: 8192, Thinking: &AnthropicThinking{Type: "adaptive", BudgetTokens: 10240}}
	ensureMaxTokensAboveThinkingBudget(adaptive)
	require.Equal(t, 8192, adaptive.MaxTokens)

	ensureMaxTokensAboveThinkingBudget(nil)
	noThinking := &AnthropicRequest{MaxTokens: 100}
	ensureMaxTokensAboveThinkingBudget(noThinking)
	require.Equal(t, 100, noThinking.MaxTokens)
}
