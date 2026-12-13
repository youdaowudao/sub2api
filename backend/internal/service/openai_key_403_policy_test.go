//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestKey403RuntimeRefresh(t *testing.T) {
	ctx := context.Background()
	repo := &opsRuntimeRefreshRepo{values: map[string]string{SettingKeyOpsMonitoringEnabled: "false"}}
	newInstance := func() (*OpsService, *RateLimitService) {
		limiter := &RateLimitService{}
		return &OpsService{settingRepo: repo, gatewayService: &GatewayService{rateLimitService: limiter}}, limiter
	}
	first, l1 := newInstance()
	second, l2 := newInstance()
	repo.fail.Store(true)
	require.Error(t, first.RefreshRuntimeSettings(ctx))
	require.Nil(t, l1.key403Policy.Load())
	repo.fail.Store(false)
	require.NoError(t, second.RefreshRuntimeSettings(ctx))
	require.Equal(t, key403Escalate, l2.key403Policy.Load().Mode)
	first.PublishKey403Policy(Key403Policy{Mode: key403TempOnly, Revision: 2})
	require.NoError(t, first.RefreshRuntimeSettings(ctx))
	first.PublishKey403Policy(Key403Policy{Mode: key403Escalate, Revision: 1})
	require.Equal(t, key403TempOnly, l1.key403Policy.Load().Mode)
	repo.set(SettingKeyOpenAIKey403Policy, `{"mode":"temp_only","revision":2}`)
	require.NoError(t, second.RefreshRuntimeSettings(ctx))
	require.Equal(t, l1.key403Policy.Load(), l2.key403Policy.Load())
	for _, invalid := range []string{"", "null", "{", `{"mode":"old","revision":4}`, `{"mode":"escalate"}`} {
		repo.set(SettingKeyOpenAIKey403Policy, invalid)
		require.NoError(t, second.RefreshRuntimeSettings(ctx))
		require.Nil(t, newUpstreamFailureRules(repo.values, nil).OpenAI403)
		require.Equal(t, key403TempOnly, l2.key403Policy.Load().Mode)
	}
	repo.fail.Store(true)
	require.Error(t, second.RefreshRuntimeSettings(ctx))
	require.Equal(t, key403TempOnly, l2.key403Policy.Load().Mode)
}

func TestKey403CountAcrossModeChanges(t *testing.T) {
	ctx := context.Background()
	repo := &rateLimitAccountRepoStub{}
	limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	counter := &key403CounterProbe{}
	counter.counts = []int64{1, 2, 3}
	limiter.SetOpenAI403CounterCache(counter)
	ops := &OpsService{openAIGatewayService: &OpenAIGatewayService{rateLimitService: limiter}}
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	deny := func() {
		require.True(t, limiter.HandleUpstreamError(ctx, account, 403, nil, []byte(`{"error":{"message":"denied"}}`)))
	}
	loadKey403Defaults(t, limiter)
	for count := 1; count <= 2; count++ {
		deny()
		var state TempUnschedState
		require.NoError(t, json.Unmarshal([]byte(repo.lastTempReason), &state))
		require.Equal(t, "openai_403_temp", state.MatchedKeyword)
		require.EqualValues(t, count, state.TriggerCount)
		require.Equal(t, 3, state.TriggerThreshold)
		require.Equal(t, 180, state.TriggerWindowMinutes)
		require.EqualValues(t, 600, state.UntilUnix-state.TriggeredAtUnix)
		require.WithinDuration(t, time.Now(), time.Unix(state.TriggeredAtUnix, 0), 5*time.Second)
		require.Zero(t, repo.setErrorCalls)
	}
	ops.PublishKey403Policy(Key403Policy{Mode: key403TempOnly, Revision: 1})
	for i := 0; i < 4; i++ {
		deny()
	}
	require.Equal(t, 6, repo.tempCalls)
	require.Equal(t, 2, counter.attempts)
	require.Empty(t, counter.resetCalls)
	require.NotContains(t, repo.lastTempReason, "trigger_count")
	ops.PublishKey403Policy(Key403Policy{Mode: key403Escalate, Revision: 2})
	deny()
	require.Equal(t, 3, counter.attempts)
	require.Equal(t, 6, repo.tempCalls)
	require.Equal(t, 1, repo.setErrorCalls)
	require.Contains(t, repo.lastErrorMsg, "consecutive_403=3/3")
}

func TestKey403TemporaryDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		source, mode string
		count        int64
		calls        int
	}{
		{"openai_403_temp", key403Escalate, 1, 1},
		{"openai_403_temp_only", key403TempOnly, 0, 0},
		{"openai_403_policy_unavailable", "", 0, 0},
		{"openai_403_count_unavailable", key403Escalate, 0, 1},
	} {
		t.Run(tc.source, func(t *testing.T) {
			const marker = "fixture-marker"
			const escaped = `fixture-\u006darker`
			for _, material := range []string{marker, escaped, "https://fixture.test/" + marker} {
				for _, relay := range []bool{false, true} {
					ctx := context.Background()
					body := []byte(`{"error":{"message":"denied ` + material + ` fixture-account-credential"}}`)
					if relay {
						ctx = withVideoRelayDiagnostic(ctx, 403, body)
					}
					repo := &rateLimitAccountRepoStub{}
					limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
					counter := &key403CounterProbe{}
					counter.counts = []int64{tc.count}
					limiter.SetOpenAI403CounterCache(counter)
					if tc.mode != "" {
						limiter.key403Policy.Store(&Key403Policy{Mode: tc.mode, Revision: 1})
					}
					account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": "fixture-account-credential"}}
					logs, stop := captureStructuredLog(t)
					switched := limiter.HandleUpstreamError(ctx, account, 403, nil, body)
					stop()
					require.True(t, switched)
					require.False(t, logs.ContainsMessage("fixture-account-credential"))
					require.Equal(t, tc.calls, counter.attempts)
					require.Equal(t, 1, repo.tempCalls)
					require.Zero(t, repo.setErrorCalls)
					require.NotContains(t, repo.lastTempReason, "fixture-account-credential")
					var state TempUnschedState
					require.NoError(t, json.Unmarshal([]byte(repo.lastTempReason), &state))
					require.Equal(t, -1, state.RuleIndex)
					require.Equal(t, tc.source, state.MatchedKeyword)
					require.Equal(t, tc.count, state.TriggerCount)
					until := time.Unix(state.UntilUnix, 0)
					account.TempUnschedulableUntil = &until
					account.TempUnschedulableReason = repo.lastTempReason
					reader := NewRateLimitService(&rateLimitClearRepoStub{getByIDAccount: account}, nil, &config.Config{}, nil, nil)
					detail, err := reader.GetTempUnschedStatus(ctx, account.ID)
					require.NoError(t, err)
					require.Equal(t, &state, detail)
					if relay {
						for _, token := range []string{marker, escaped} {
							require.NotContains(t, repo.lastTempReason, token)
							require.NotContains(t, detail.ErrorMessage, token)
							require.False(t, logs.ContainsMessage(token) || logs.ContainsFieldValue("error", token) || logs.ContainsFieldValue("upstream_message", token))
						}
					} else {
						require.Contains(t, detail.ErrorMessage, marker)
						require.True(t, logs.ContainsMessage(marker))
					}
				}
			}
		})
	}
}

func TestKey403OriginalBoundaries(t *testing.T) {
	custom := func(codes ...any) map[string]any {
		return map[string]any{"pool_mode": true, "custom_error_codes_enabled": true, "custom_error_codes": append([]any{}, codes...)}
	}
	pool := map[string]any{"pool_mode": true}
	for _, tc := range []struct {
		name, kind, body                  string
		credentials                       map[string]any
		status, temps, disabled, attempts int
	}{
		{"default pool", AccountTypeAPIKey, "{}", pool, 403, 0, 0, 0},
		{"allow", AccountTypeAPIKey, "{}", custom(float64(403)), 403, 1, 0, 0},
		{"exclude", AccountTypeAPIKey, "{}", custom(float64(429)), 403, 0, 0, 0},
		{"empty allows", AccountTypeAPIKey, "{}", custom(), 403, 1, 0, 0},
		{"empty overload", AccountTypeAPIKey, "{}", custom(), 529, 0, 1, 0},
		{"default overload", AccountTypeAPIKey, "{}", pool, 529, 0, 0, 0},
		{"html", AccountTypeAPIKey, "<html><body>denied</body></html>", nil, 403, 0, 0, 0},
		{"cloudflare", AccountTypeAPIKey, `{"error":{"code":1010,"cloudflare_error":true}}`, nil, 403, 0, 0, 0},
		{"credential", AccountTypeAPIKey, `{"error":{"code":"invalid_api_key"}}`, nil, 403, 0, 1, 1},
		{"inactive", AccountTypeAPIKey, `{"error":{"code":"organization_deactivated"}}`, nil, 403, 0, 1, 1},
		{"oauth", AccountTypeOAuth, "{}", nil, 403, 0, 1, 1},
		{"unauthorized", AccountTypeAPIKey, "{}", nil, 401, 0, 1, 0},
		{"payment", AccountTypeAPIKey, "{}", nil, 402, 0, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &rateLimitAccountRepoStub{}
			limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			counter := &key403CounterProbe{}
			counter.counts = []int64{3}
			limiter.SetOpenAI403CounterCache(counter)
			limiter.key403Policy.Store(&Key403Policy{Mode: key403TempOnly, Revision: 1})
			account := &Account{ID: 42, Platform: PlatformOpenAI, Type: tc.kind, Credentials: tc.credentials}
			limiter.HandleUpstreamError(context.Background(), account, tc.status, http.Header{}, []byte(tc.body))
			require.Equal(t, tc.attempts, counter.attempts)
			require.Equal(t, tc.temps, repo.tempCalls)
			require.Equal(t, tc.disabled, repo.setErrorCalls)
		})
	}
}

func TestKey403PoolRulesAndHealthClassification(t *testing.T) {
	repo := &errorPolicyRepoStub{}
	limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	gateway := &OpenAIGatewayService{cfg: &config.Config{}, rateLimitService: limiter}
	limiter.SetAccountRuntimeBlocker(gateway)
	counter := &key403CounterProbe{}
	limiter.SetOpenAI403CounterCache(counter)
	loadKey403Defaults(t, limiter)
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"pool_mode": true, "pool_mode_retry_count": float64(0),
			"temp_unschedulable_enabled": true,
			"temp_unschedulable_rules": []any{map[string]any{
				"error_code": float64(403), "keywords": []any{"denied"}, "duration_minutes": float64(30), "scope": "model",
			}},
		},
	}
	reject := func(code int) *UpstreamFailoverError {
		result := gateway.failoverOpenAIUpstreamHTTPError(context.Background(), nil, account,
			&http.Response{StatusCode: code, Header: http.Header{}}, []byte(`{"error":{"message":"denied"}}`), "denied", "gpt-5.4")
		require.NotNil(t, result)
		return result
	}
	require.Zero(t, account.GetPoolModeRetryCount())
	for _, retryable := range []bool{true, false} {
		if !retryable {
			account.Credentials["pool_mode_retry_status_codes"] = []any{float64(403)}
		}
		result := reject(429)
		require.Equal(t, retryable, result.RetryableOnSameAccount)
		_, _, eligible := classifyOpenAIAPIKeyHealthFailure(result)
		require.Equal(t, !retryable, eligible)
	}
	require.False(t, reject(403).RetryableOnSameAccount)
	require.Len(t, repo.modelRateLimitCalls, 1)
	require.Equal(t, "gpt-5.4", repo.modelRateLimitCalls[0].scope)
	require.Zero(t, repo.tempCalls)
	require.Zero(t, repo.setErrCalls)
	require.Zero(t, counter.attempts)
}

func TestKey403MultiProtocolUsesOriginalCounter(t *testing.T) {
	repo := &rateLimitAccountRepoStub{}
	limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	limiter.key403Policy.Store(&Key403Policy{Mode: key403TempOnly, Revision: 1})
	counter := &key403CounterProbe{}
	counter.counts = []int64{3}
	limiter.SetOpenAI403CounterCache(counter)
	account := &Account{ID: 42, Platform: PlatformKimi, Type: AccountTypeAPIKey}
	require.True(t, account.IsMultiProtocolAPIKey())
	require.True(t, limiter.HandleUpstreamError(context.Background(), account, 403, nil, []byte(`{"error":{"message":"denied"}}`)))
	require.Equal(t, 1, counter.attempts)
	require.Equal(t, 1, repo.setErrorCalls)
	require.Zero(t, repo.tempCalls)
}

func TestFailureRuleSources(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIProxyStreamCircuit.FailureThreshold = 4
	cfg.Gateway.DisableOpenAITransportErrorCooldown = true
	values := map[string]string{SettingKeyOpenAIAPIKeyHealthBreakerSettings: `{"enabled":true,"failure_threshold":1,"window_minutes":2,"cooldown_minutes":4}`}
	rules := newUpstreamFailureRules(values, cfg)
	require.Equal(t, 4, rules.Proxy.Threshold)
	require.False(t, rules.Transport.Enabled)
	require.Equal(t, 1, rules.Health.FailureThreshold)
	require.False(t, rules.Health.IsDefault)
	values[SettingKeyOpenAIAPIKeyHealthBreakerSettings] = "{"
	rules = newUpstreamFailureRules(values, nil)
	require.Nil(t, rules.Proxy)
	require.Nil(t, rules.Transport)
	require.Nil(t, rules.Health)
}
