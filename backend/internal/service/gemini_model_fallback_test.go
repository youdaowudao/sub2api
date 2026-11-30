//go:build !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func geminiFallbackTestAccount() *Account {
	return &Account{ID: 553, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"flash": "A"},
			GeminiModelFallbacksKey: map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"B", "C", "D"}, "revision": "v1"}}},
		Extra: map[string]any{}}
}

func TestGeminiFallbackModelEligibility(t *testing.T) {
	account := geminiFallbackTestAccount()
	account.Extra[modelRateLimitsKey] = map[string]any{"A": map[string]any{"rate_limit_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)}}
	ctx := WithGeminiModelFallback(context.Background(), true)
	require.False(t, account.IsSchedulableForModel("flash"))
	require.True(t, account.IsSchedulableForModelWithContext(ctx, "flash"))
	require.Equal(t, "A", account.GetMappedModel("flash"))
	limits, ok := account.Extra[modelRateLimitsKey].(map[string]any)
	require.True(t, ok)
	for _, target := range []string{"B", "C", "D"} {
		limits[target] = map[string]any{"rate_limit_reset_at": time.Now().Add(time.Hour).Format(time.RFC3339)}
	}
	require.False(t, account.IsSchedulableForModelWithContext(ctx, "flash"))
}

func TestGeminiFallbackConfigRevision(t *testing.T) {
	account := geminiFallbackTestAccount()
	original := account.Credentials
	next := map[string]any{"model_mapping": map[string]any{"flash": "D"}, GeminiModelFallbacksKey: map[string]any{"flash": map[string]any{"enabled": true, "targets": []any{"A", "B", "C"}, "revision": "v1"}}}
	require.NoError(t, ReconcileGeminiModelFallbacks(PlatformGemini, AccountTypeAPIKey, original, next, true, true, false))
	account.Credentials = next
	revised := account.geminiFallbackConfig("flash")
	require.NotEmpty(t, revised.revision)
	require.NotEqual(t, "v1", revised.revision)
	restored := map[string]any{"model_mapping": map[string]any{"flash": "A"}, GeminiModelFallbacksKey: original[GeminiModelFallbacksKey]}
	require.NoError(t, ReconcileGeminiModelFallbacks(PlatformGemini, AccountTypeAPIKey, next, restored, true, true, false))
	account.Credentials = restored
	require.NotEqual(t, "v1", account.geminiFallbackConfig("flash").revision)
}

func TestGeminiFallbackPreferenceKeepsWorkingTarget(t *testing.T) {
	account := geminiFallbackTestAccount()
	var preferences geminiFallbackPreferences
	key := account.geminiFallbackKey("flash")
	first, epoch := preferences.choose(key, []string{"A", "B", "C", "D"})
	require.Equal(t, "A", first)
	preferences.failure(key, "A")
	_, dEpoch := preferences.choose(key, []string{"D"})
	preferences.success(key, "A", epoch)
	preferences.success(key, "D", dEpoch)
	preferred, _ := preferences.choose(key, []string{"A", "B", "C", "D"})
	require.Equal(t, "D", preferred)
	preferences.failure(key, "D")
	preferred, _ = preferences.choose(key, []string{"A", "B", "C"})
	require.Equal(t, "A", preferred)
}

func TestQuickAccountTestTargetExactMapping(t *testing.T) {
	account := geminiFallbackTestAccount()
	mapping, ok := account.Credentials["model_mapping"].(map[string]any)
	require.True(t, ok)
	mapping["claude-*"] = "C"
	require.True(t, accountTestTargetAllowed(account, "claude-*", "C"))
	require.False(t, accountTestTargetAllowed(account, "claude-3", "C"))
	require.True(t, accountTestTargetAllowed(account, "flash", "D"))
	require.False(t, accountTestTargetAllowed(account, "flash", "not-configured"))
	require.False(t, accountTestTargetAllowed(account, "flash", "https://unrelated.example/model"))
}
func TestGeminiFallbackCompletionRequiresValidResult(t *testing.T) {
	for _, body := range []string{`{}`, `{"error":{"message":"failed"}}`, `{"candidates":[{"finishReason":"SAFETY"}]}`, `{"candidates":[{"content":{"parts":[{"text":"partial"}]}}]}`} {
		var result geminiFallbackCompletion
		result.observe([]byte(body))
		require.False(t, result.healthy())
	}
	var result geminiFallbackCompletion
	result.observe([]byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
	require.True(t, result.healthy())
}
