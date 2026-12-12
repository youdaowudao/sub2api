package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDisabledResetWindowKeepsOrdinaryPause(t *testing.T) {
	now := time.Now().UTC()
	account := &Account{
		Platform: PlatformOpenAI, Type: AccountTypeOAuth,
		Extra: map[string]any{
			"auto_reset_credit_enabled":      true,
			"auto_reset_credit_5h_disabled":  true,
			"auto_reset_credit_5h_threshold": 1.0,
			"auto_pause_5h_threshold":        0.8,
			"codex_5h_used_percent":          90.0,
			"codex_usage_updated_at":         now.Format(time.RFC3339),
			"codex_5h_reset_at":              now.Add(time.Hour).Format(time.RFC3339),
			OpenAIAutoResetCreditStateExtraKey: OpenAIAutoResetCreditState{
				Status: OpenAIAutoResetStatusAvailable, AvailableCount: 1, CheckedAt: now.Format(time.RFC3339),
			},
		},
	}
	paused, decision := shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
	require.True(t, paused)
	require.Equal(t, "5h", decision.window)
	require.Equal(t, 0.8, decision.threshold)
	require.Empty(t, decision.reason)

	account.Extra["auto_pause_5h_disabled"] = true
	paused, _ = shouldAutoPauseOpenAIAccountByQuota(context.Background(), account)
	require.False(t, paused)
}
