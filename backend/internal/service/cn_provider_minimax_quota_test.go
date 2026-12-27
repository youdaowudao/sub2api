//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMiniMaxMainlandPlanHostRequiresOfficialAddress(t *testing.T) {
	for _, base := range []string{"https://api.minimax.cn/v1", "https://api.minimax.cn/anthropic/", "https://API.MINIMAX.CN:443/v1"} {
		account := &Account{Platform: PlatformMiniMax, Type: AccountTypeAPIKey, Credentials: map[string]any{"account_mode": AccountModeCoding, "base_url": base}}
		require.Equal(t, PlatformMiniMax, account.GetCodingPlanProvider(), base)
		require.Equal(t, "https://api.minimax.cn/backend/account/token_plan/remains_percent", minimaxQuotaURL(base), base)
	}
	for _, base := range []string{"https://custom.example/api.minimax.cn", "https://api.minimax.cn.example/v1", "http://api.minimax.cn/v1", "https://relay.example/?target=api.minimax.cn"} {
		account := &Account{Platform: PlatformMiniMax, Type: AccountTypeAPIKey, Credentials: map[string]any{"account_mode": AccountModeCoding, "base_url": base}}
		require.Empty(t, account.GetCodingPlanProvider(), base)
	}
}

func TestParseMiniMaxUsageTiersWindowStatus(t *testing.T) {
	weekly := parseMiniMaxUsageTiers([]byte(`{"model_remains":[{
		"model_name":"general",
		"current_interval_status":3,"current_interval_used_percent":"0%",
		"current_weekly_status":2,"current_weekly_used_percent":"100%"
	}]}`))
	require.Len(t, weekly, 1)
	require.Equal(t, "weekly", weekly[0].Window)
	require.Equal(t, 100.0, weekly[0].UsedPercent)
	five := parseMiniMaxUsageTiers([]byte(`{"model_remains":[{
		"model_name":"general",
		"current_interval_status":2,
		"current_weekly_status":3,"current_weekly_used_percent":"15%"
	}]}`))
	require.Len(t, five, 1)
	require.Equal(t, "5h", five[0].Window)
	require.Equal(t, 100.0, five[0].UsedPercent)
	invalid := parseMiniMaxUsageTiers([]byte(`{"model_remains":[{
		"model_name":"general",
		"current_interval_status":1,"current_interval_used_percent":"NaN%",
		"current_weekly_status":1,"current_weekly_used_percent":"N/A"
	}]}`))
	require.Empty(t, invalid)
}
