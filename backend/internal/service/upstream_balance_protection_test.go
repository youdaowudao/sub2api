//go:build !red_old

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestClassifyUpstreamBalanceExhaustion(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		match  bool
	}{
		{"B1", 403, `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, true},
		{"B1 whitespace and case", 403, `{"error":{"code":" insufficient_balance ","type":"BILLING_ERROR","message":"  InSuFficient   account balance （账户余额不足，请及时充值）  "}}`, true},
		{"B2 English zero", 403, `{"error":{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: $0.00"}}`, true},
		{"B2 Chinese precise negative", 403, `{"code":"insufficient_user_quota","type":"new_api_error","message":"用户额度不足, 剩余额度： ￥-0.001"}`, true},
		{"B2 positive sign zero", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: ¥+0.000"}`, true},
		{"B2 relayed nil type two suffixes", 403, `{"type":"error","error":{"type":"<nil>","message":"Insufficient user quota, remaining quota: ＄-0.008222 (request id: req_a) (request id: req_b)"}}`, true},
		{"B3", 403, `{"error":{"type":"billing_error","message":"insufficient balance"}}`, true},
		{"B3 known code", 403, `{"error":{"type":"billing_error","code":"INSUFFICIENT_BALANCE","message":"insufficient balance（账户余额不足，请及时充值）"}}`, true},
		{"B4 top level", 402, `{"type":"billing_error","message":"Account balance is exhausted"}`, true},
		{"B4 known recharge suffix", 402, `{"error":{"type":"error","message":"Account balance is exhausted. Please recharge or redeem a card before retrying."}}`, true},
		{"B5 code", 429, `{"error":{"type":"error","code":"insufficient_quota","message":"Insufficient account balance"}}`, true},
		{"B5 type only", 429, `{"error":{"type":"insufficient_quota","message":"insufficient balance"}}`, true},
		{"B5 type and code", 429, `{"error":{"type":"insufficient_quota","code":"insufficient_quota","message":"insufficient balance"}}`, true},
		{"embedded error", 403, `{"type":"error","error":{"type":"error","message":"{\"error\":{\"code\":\"INSUFFICIENT_BALANCE\",\"message\":\"Insufficient account balance\"}}"} }`, true},
		{"embedded same code envelope", 403, `{"type":"error","error":{"type":"error","code":"INSUFFICIENT_BALANCE","message":"{\"code\":\"insufficient_balance\",\"message\":\"Insufficient account balance\"}"}}`, true},
		{"status mismatch", 429, `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"HTTP success", 200, `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"plain 402", 402, `{"error":{"message":"Payment required"}}`, false},
		{"ordinary 403", 403, `{"error":{"code":"permission_denied","message":"You are not authorized"}}`, false},
		{"ordinary 429", 429, `{"error":{"code":"rate_limit_exceeded","message":"Too many requests"}}`, false},
		{"cloudflare", 403, `<html>Insufficient account balance</html>`, false},
		{"code without message", 403, `{"error":{"code":"INSUFFICIENT_BALANCE"}}`, false},
		{"message without code", 403, `{"error":{"message":"Insufficient account balance"}}`, false},
		{"conflicting code", 403, `{"error":{"code":"permission_denied","type":"billing_error","message":"insufficient balance"}}`, false},
		{"conflicting type", 403, `{"error":{"code":"INSUFFICIENT_BALANCE","type":"invalid_api_key","message":"Insufficient account balance"}}`, false},
		{"B5 conflicting classification", 429, `{"error":{"code":"insufficient_quota","type":"rate_limit_exceeded","message":"insufficient balance"}}`, false},
		{"quota code but model limit", 429, `{"error":{"code":"insufficient_quota","message":"Model quota exceeded"}}`, false},
		{"preconsumption English", 403, `{"error":{"code":"insufficient_user_quota","message":"Not enough quota to pre-consume for this request"}}`, false},
		{"preconsumption Chinese", 403, `{"error":{"code":"insufficient_user_quota","message":"预扣费额度失败, 用户剩余额度: 0.01, 需要预扣费额度: 0.25"}}`, false},
		{"positive remaining", 403, `{"error":{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: $0.01"}}`, false},
		{"positive beneath float range", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: 0.` + strings.Repeat("0", 400) + `1"}`, false},
		{"negative beneath float range", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -0.` + strings.Repeat("0", 400) + `1"}`, true},
		{"nonfinite quota", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -Infinity"}`, false},
		{"missing amount", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota:"}`, false},
		{"exponent not decimal", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: 1e-400"}`, false},
		{"extra prose", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 for this particular request"}`, false},
		{"third request ID", 403, `{"type":"error","error":{"type":"<nil>","message":"Insufficient user quota, remaining quota: -1 (request id: a) (request id: b) (request id: c)"}}`, false},
		{"bad request ID whitespace", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 (request id:  a)"}`, false},
		{"bad request ID non-ASCII", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 (request id: K)"}`, false},
		{"bad request ID punctuation", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 (request id: a.b)"}`, false},
		{"bad request ID length", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 (request id: ` + strings.Repeat("a", 129) + `)"}`, false},
		{"nonterminal request ID", 403, `{"code":"insufficient_user_quota","message":"Insufficient user quota, remaining quota: -1 (request id: a) other"}`, false},
		{"nil type not known envelope", 403, `{"error":{"type":"<nil>","message":"Insufficient user quota, remaining quota: -1"}}`, false},
		{"actual null type", 403, `{"type":"error","error":{"type":null,"message":"Insufficient user quota, remaining quota: -1"}}`, false},
		{"explicit null category", 429, `{"error":{"code":null,"type":"insufficient_quota","message":"insufficient balance"}}`, false},
		{"numeric category", 403, `{"error":{"type":42,"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"message object", 403, `{"error":{"code":"INSUFFICIENT_BALANCE","message":{"value":"Insufficient account balance"}}}`, false},
		{"user echo", 403, `{"prompt":"Insufficient account balance","error":{"code":"INSUFFICIENT_BALANCE","message":"Your request: Insufficient account balance"}}`, false},
		{"unstructured body", 403, `"Insufficient account balance"`, false},
		{"unknown nested fields", 403, `{"data":{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}}`, false},
		{"do not combine fields from levels", 403, `{"code":"INSUFFICIENT_BALANCE","error":{"message":"Insufficient account balance"}}`, false},
		{"conflicting root code", 403, `{"code":"permission_denied","error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"conflicting root type", 403, `{"type":"permission_denied","error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"conflicting embedded code", 403, `{"error":{"type":"error","code":"permission_denied","message":"{\"code\":\"INSUFFICIENT_BALANCE\",\"message\":\"Insufficient account balance\"}"}}`, false},
		{"embedded non-generic outer type", 403, `{"error":{"type":"invalid_api_key","message":"{\"code\":\"INSUFFICIENT_BALANCE\",\"message\":\"Insufficient account balance\"}"}}`, false},
		{"duplicate categories", 403, `{"error":{"code":"permission_denied","code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`, false},
		{"malformed JSON", 403, `{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"`, false},
		{"valid JSON prefix plus trailing garbage", 403, `{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}x`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			message, ok := classifyUpstreamBalanceExhaustion(tt.status, []byte(tt.body), true)
			require.Equal(t, tt.match, ok)
			require.Equal(t, tt.match, message != "")
			if tt.match {
				require.NotContains(t, message, "(request id:")
				// Even if the bytes contain a complete JSON value, a truncated
				// or failed read must not trigger a wallet cooldown.
				_, ok = classifyUpstreamBalanceExhaustion(tt.status, []byte(tt.body), false)
				require.False(t, ok)
			}
		})
	}
}

type balanceProtectionRepoStub struct {
	AccountRepository
	calls   int
	applied bool
	err     error
	cause   error
	timeout time.Duration
	until   time.Time
	reason  string
}

func (r *balanceProtectionRepoStub) SetBalanceTempUnschedulableIfEligible(ctx context.Context, _ *Account, until time.Time, reason string) (bool, error) {
	r.calls++
	r.cause = ctx.Err()
	if deadline, ok := ctx.Deadline(); ok {
		r.timeout = time.Until(deadline)
	}
	r.until, r.reason = until, reason
	return r.applied, r.err
}

type balanceProtectionCacheStub struct {
	TempUnschedCache
	calls int
	err   error
	state *TempUnschedState
}

func (c *balanceProtectionCacheStub) SetTempUnsched(_ context.Context, _ int64, state *TempUnschedState) error {
	c.calls++
	c.state = state
	return c.err
}

type balanceProtectionSettingsStub struct {
	gatewayTTLSettingRepo
	calls int
	err   error
}

func (r *balanceProtectionSettingsStub) GetMultiple(ctx context.Context, keys []string) (map[string]string, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	return r.gatewayTTLSettingRepo.GetMultiple(ctx, keys)
}

func balanceProtectionAccount() *Account {
	return &Account{
		ID:          42,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Status:      StatusActive,
		Schedulable: true,
		Credentials: map[string]any{"pool_mode": true},
	}
}

func TestBalanceProtectionManualPriorityAndEligibility(t *testing.T) {
	tests := []struct {
		name     string
		modify   func(*Account)
		status   int
		body     string
		complete bool
	}{
		{"non pool", func(a *Account) { a.Credentials["pool_mode"] = false }, 403, "", true},
		{"custom codes", func(a *Account) { a.Credentials["custom_error_codes_enabled"] = true }, 403, "", true},
		{"manual account rule", func(a *Account) {
			a.Credentials["temp_unschedulable_enabled"] = true
			a.Credentials["temp_unschedulable_rules"] = []any{map[string]any{"error_code": 403, "keywords": []any{"Insufficient"}, "duration_minutes": 3, "scope": "account"}}
		}, 403, "", true},
		{"manual model rule", func(a *Account) {
			a.Credentials["temp_unschedulable_enabled"] = true
			a.Credentials["temp_unschedulable_rules"] = []any{map[string]any{"error_code": 403, "keywords": []any{"Insufficient"}, "duration_minutes": 3, "scope": "model"}}
		}, 403, "", true},
		{"inactive", func(a *Account) { a.Status = StatusError }, 403, "", true},
		{"manually paused", func(a *Account) { a.Schedulable = false }, 403, "", true},
		{"OAuth", func(a *Account) { a.Type = AccountTypeOAuth }, 403, "", true},
		{"shadow", func(a *Account) { id := int64(9); a.ParentAccountID = &id }, 403, "", true},
		{"unsupported platform", func(a *Account) { a.Platform = PlatformAntigravity }, 403, "", true},
		{"unrelated HTTP error", func(*Account) {}, 500, "", true},
		{"unknown 403", func(*Account) {}, 403, `{"error":{"message":"forbidden"}}`, true},
		{"incomplete body", func(*Account) {}, 403, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			repo := &balanceProtectionRepoStub{applied: true}
			settings := &balanceProtectionSettingsStub{}
			svc := &RateLimitService{accountRepo: repo, settingService: NewSettingService(settings, &config.Config{})}
			a := balanceProtectionAccount()
			tt.modify(a)
			body := tt.body
			if body == "" {
				body = `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`
			}
			require.False(t, svc.TryPauseUpstreamBalance(context.Background(), a, tt.status, []byte(body), tt.complete))
			require.Zero(t, settings.calls, "ineligible or nonmatching responses must not read the setting")
			require.Zero(t, repo.calls)
		})
	}
}

func TestBalanceProtectionWritesAndPropagatesOnlyActualNewPause(t *testing.T) {
	for _, tt := range []struct {
		name         string
		platform     string
		setting      string
		settingErr   error
		knownPause   bool
		expiredPause bool
		applied      bool
		persistErr   error
		cacheErr     error
		adjudicated  bool
		writes       int
		propagations int
	}{
		{name: "OpenAI default enabled", platform: PlatformOpenAI, applied: true, adjudicated: true, writes: 1, propagations: 1},
		{name: "Anthropic explicit enabled", platform: PlatformAnthropic, setting: "true", applied: true, adjudicated: true, writes: 1, propagations: 1},
		{name: "Gemini expiry re-enters cooldown", platform: PlatformGemini, expiredPause: true, applied: true, adjudicated: true, writes: 1, propagations: 1},
		{name: "Grok enabled", platform: PlatformGrok, applied: true, adjudicated: true, writes: 1, propagations: 1},
		{name: "switch disabled", platform: PlatformOpenAI, setting: "false"},
		{name: "switch invalid", platform: PlatformOpenAI, setting: "invalid"},
		{name: "setting read failure", platform: PlatformOpenAI, settingErr: errors.New("unavailable")},
		{name: "known active pause", platform: PlatformOpenAI, knownPause: true, adjudicated: true},
		{name: "concurrent winner or changed credentials", platform: PlatformOpenAI, adjudicated: true, writes: 1},
		{name: "database failure still adjudicated", platform: PlatformOpenAI, persistErr: errors.New("unavailable"), adjudicated: true, writes: 1},
		{name: "cache failure leaves authoritative DB pause", platform: PlatformOpenAI, applied: true, cacheErr: errors.New("unavailable"), adjudicated: true, writes: 1, propagations: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			settings := &balanceProtectionSettingsStub{gatewayTTLSettingRepo: gatewayTTLSettingRepo{data: map[string]string{}}, err: tt.settingErr}
			if tt.setting != "" {
				settings.data[SettingKeyUpstreamBalanceAutoPauseEnabled] = tt.setting
			}
			repo := &balanceProtectionRepoStub{applied: tt.applied, err: tt.persistErr}
			cache := &balanceProtectionCacheStub{err: tt.cacheErr}
			blocker := &openAIAPIKeyHealthRuntimeBlocker{}
			svc := &RateLimitService{
				accountRepo: repo, settingService: NewSettingService(settings, &config.Config{}), tempUnschedCache: cache, runtimeBlocker: blocker,
			}
			a := balanceProtectionAccount()
			a.Platform = tt.platform
			if tt.knownPause {
				until := time.Now().Add(time.Minute)
				a.TempUnschedulableUntil = &until
			}
			if tt.expiredPause {
				until := time.Now().Add(-time.Minute)
				a.TempUnschedulableUntil = &until
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			before := time.Now()
			body := []byte(`{"type":"error","error":{"type":"<nil>","message":"Insufficient user quota, remaining quota: ＄-0.008222 (request id: req_a) (request id: req_b)"},"unrelated":"private request data"}`)
			require.Equal(t, tt.adjudicated, svc.TryPauseUpstreamBalance(ctx, a, 403, body, true))
			require.Equal(t, 1, settings.calls)
			require.Equal(t, tt.writes, repo.calls)
			require.Equal(t, tt.propagations, blocker.calls)
			require.Equal(t, tt.propagations, cache.calls)
			if tt.writes != 0 {
				require.NoError(t, repo.cause, "already obtained evidence survives caller cancellation")
				require.Positive(t, repo.timeout)
				require.LessOrEqual(t, repo.timeout, 3*time.Second)
				require.WithinDuration(t, before.Add(10*time.Minute), repo.until, time.Second)
				var state TempUnschedState
				require.NoError(t, json.Unmarshal([]byte(repo.reason), &state))
				require.Equal(t, "upstream_balance_exhausted", state.MatchedKeyword)
				require.Equal(t, -1, state.RuleIndex)
				require.Equal(t, TempUnschedScopeAccount, state.Scope)
				require.Equal(t, 403, state.StatusCode)
				require.Equal(t, int64(600), state.UntilUnix-state.TriggeredAtUnix)
				require.Equal(t, "Insufficient user quota, remaining quota: ＄-0.008222", state.ErrorMessage)
				require.NotContains(t, repo.reason, "private request data")
				if tt.propagations > 0 {
					require.Equal(t, state, *cache.state)
				}
			}
		})
	}
}
