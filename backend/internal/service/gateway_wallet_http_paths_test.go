//go:build !red_old

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type walletHTTPPathRepo struct {
	balanceHTTPRegressionRepo
	manualPauses  int
	modelPauses   int
	setErrorCalls int
}

func (r *walletHTTPPathRepo) SetTempUnschedulable(_ context.Context, _ int64, _ time.Time, _ string) error {
	r.manualPauses++
	return nil
}

func (r *walletHTTPPathRepo) SetModelRateLimit(_ context.Context, _ int64, _ string, _ time.Time, _ ...string) error {
	r.modelPauses++
	return nil
}

func (r *walletHTTPPathRepo) SetError(_ context.Context, _ int64, _ string) error {
	r.setErrorCalls++
	return nil
}

func TestWalletBalanceAnthropicGeminiHTTPPaths(t *testing.T) {
	const (
		reqAnthropic    = `{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`
		reqResponses    = `{"model":"claude-sonnet-4-5","input":"hello"}`
		reqGeminiCompat = `{"model":"gemini-2.5-pro","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`
		reqGeminiNative = `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
		wallet402       = `{"error":{"message":"Account balance is exhausted"}}`
		wallet429       = `{"error":{"code":"insufficient_quota","message":"Insufficient account balance"}}`
		ordinary403     = `{"error":{"message":"Permission denied"}}`
		ordinary402     = `{"error":{"message":"This operation requires payment"}}`
		ordinary429     = `{"error":{"message":"Too many requests"}}`
	)
	paths := []struct {
		name, platform, reqBody, action string
		manualRetry                     bool
	}{
		{"messages", PlatformAnthropic, reqAnthropic, "", true},
		{"passthrough", PlatformAnthropic, reqAnthropic, "", true},
		{"responses", PlatformAnthropic, reqResponses, "", false},
		{"chat-completions", PlatformAnthropic, reqAnthropic, "", false},
		{"gemini-messages", PlatformGemini, reqGeminiCompat, "", false},
		{"gemini-chat-completions", PlatformGemini, reqGeminiCompat, "", true},
		{"gemini-native", PlatformGemini, reqGeminiNative, "generateContent", false},
		{"gemini-native-stream", PlatformGemini, reqGeminiNative, "streamGenerateContent", false},
	}
	cases := []struct {
		name, body                                                                       string
		status                                                                           int
		match, manual, modelManual, custom, readFailure, atLimit, disabled, writeFailure bool
	}{
		{name: "wallet-402", body: wallet402, status: 402, match: true},
		{name: "wallet-403", body: balanceHTTPRegressionResponse, status: 403, match: true},
		{name: "wallet-429", body: wallet429, status: 429, match: true},
		{name: "ordinary-402", body: ordinary402, status: 402},
		{name: "ordinary-403", body: ordinary403, status: 403},
		{name: "ordinary-429", body: ordinary429, status: 429},
		{name: "manual-rule", body: balanceHTTPRegressionResponse, status: 403, manual: true},
		{name: "manual-model-rule", body: balanceHTTPRegressionResponse, status: 403, manual: true, modelManual: true},
		{name: "custom-code", body: balanceHTTPRegressionResponse, status: 403, custom: true},
		{name: "pause-write-failed", body: balanceHTTPRegressionResponse, status: 403, match: true, writeFailure: true},
		{name: "valid-json-read-failed", body: balanceHTTPRegressionResponse, status: 403, readFailure: true},
		{name: "valid-json-at-read-limit", body: balanceHTTPRegressionResponse, status: 403, atLimit: true},
		{name: "disabled", body: balanceHTTPRegressionResponse, status: 403, disabled: true},
	}
	for _, path := range paths {
		for _, tc := range cases {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				body := tc.body
				if tc.atLimit {
					body += strings.Repeat(" ", int(gatewayUpstreamErrorBodyReadLimit)-len(body))
				}
				var reader io.ReadCloser = io.NopCloser(strings.NewReader(body))
				if tc.readFailure {
					reader = &streamReadCloser{payload: []byte(body), err: io.ErrUnexpectedEOF}
				}
				repo := &walletHTTPPathRepo{}
				if tc.writeFailure {
					repo.err = errors.New("storage unavailable")
				}
				cfg, rl := newWalletHTTPPathRateLimit(t, repo, tc.disabled)
				account := &Account{ID: 123, Platform: path.platform, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
					Credentials: map[string]any{"api_key": "test-key", "pool_mode": true, "pool_mode_retry_status_codes": []any{float64(403), float64(429)}},
				}
				if tc.manual {
					account.Credentials["temp_unschedulable_enabled"] = true
					scope := "account"
					if tc.modelManual {
						scope = "model"
					}
					account.Credentials["temp_unschedulable_rules"] = []any{map[string]any{"error_code": float64(403), "keywords": []any{"Insufficient account balance"}, "duration_minutes": float64(3), "scope": scope}}
				}
				if tc.custom {
					account.Credentials["custom_error_codes_enabled"] = true
					account.Credentials["custom_error_codes"] = []any{float64(403)}
				}
				if path.name == "passthrough" {
					account.Extra = map[string]any{"anthropic_passthrough": true}
				}
				upstream := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: reader}}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+path.name, strings.NewReader(path.reqBody))
				g := &GatewayService{cfg: cfg, httpUpstream: upstream, rateLimitService: rl}
				gem := &GeminiMessagesCompatService{cfg: cfg, httpUpstream: upstream, rateLimitService: rl}
				var result *ForwardResult
				var err error
				switch path.name {
				case "messages", "passthrough":
					var parsed *ParsedRequest
					parsed, err = ParseGatewayRequest(NewRequestBodyRef([]byte(path.reqBody)), PlatformAnthropic)
					require.NoError(t, err)
					result, err = g.Forward(c.Request.Context(), c, account, parsed)
				case "responses":
					result, err = g.ForwardAsResponses(c.Request.Context(), c, account, []byte(path.reqBody), nil)
				case "chat-completions":
					result, err = g.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(path.reqBody), nil)
				case "gemini-messages":
					result, err = gem.Forward(c.Request.Context(), c, account, []byte(path.reqBody))
				case "gemini-chat-completions":
					result, err = gem.ForwardAsChatCompletions(c.Request.Context(), c, account, []byte(path.reqBody))
				default:
					result, err = gem.ForwardNative(c.Request.Context(), c, account, "gemini-2.5-pro", path.action, path.action == "streamGenerateContent", []byte(path.reqBody))
				}
				require.Nil(t, result)
				require.Error(t, err)
				require.Equal(t, 1, upstream.calls)
				if tc.match {
					require.Equal(t, 1, repo.pauses)
					require.Contains(t, repo.reason, "upstream_balance_exhausted")
				} else {
					require.Zero(t, repo.pauses)
				}
				if tc.manual && !tc.modelManual {
					require.Equal(t, 1, repo.manualPauses)
				} else {
					require.Zero(t, repo.manualPauses)
				}
				if tc.modelManual {
					require.Equal(t, 1, repo.modelPauses)
				} else {
					require.Zero(t, repo.modelPauses)
				}
				if tc.custom {
					require.Equal(t, 1, repo.setErrorCalls)
				} else {
					require.Zero(t, repo.setErrorCalls)
				}
				var fo *UpstreamFailoverError
				if tc.status == 402 && !tc.match {
					require.False(t, errors.As(err, &fo))
					require.True(t, c.Writer.Written())
					return
				}
				require.ErrorAs(t, err, &fo)
				require.False(t, c.Writer.Written())
				require.Equal(t, tc.status, fo.StatusCode)
				require.Equal(t, body, string(fo.ResponseBody))
				if tc.match {
					require.Equal(t, GatewayFailureReason("upstream_balance_exhausted"), fo.Reason)
					require.False(t, fo.RetryableOnSameAccount)
				} else {
					require.NotEqual(t, GatewayFailureReason("upstream_balance_exhausted"), fo.Reason)
					require.Equal(t, !(tc.manual || tc.custom) || path.manualRetry, fo.RetryableOnSameAccount)
				}
			})
		}
	}
}

func TestWalletBalanceGeminiNativePreservesExcludedAndBoundRequests(t *testing.T) {
	for _, tc := range []struct {
		name, action, body string
		status             int
		bound, paused      bool
	}{
		{"countTokens-403", "countTokens", balanceHTTPRegressionResponse, 403, false, false},
		{"countTokens-402", "countTokens", `{"error":{"message":"Account balance is exhausted"}}`, 402, false, false},
		{"bound-429", "generateContent", `{"error":{"code":"insufficient_quota","message":"Insufficient account balance"}}`, 429, true, false},
		{"bound-403", "generateContent", balanceHTTPRegressionResponse, 403, true, true},
		{"bound-402", "generateContent", `{"error":{"message":"Account balance is exhausted"}}`, 402, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &walletHTTPPathRepo{}
			cfg, rl := newWalletHTTPPathRateLimit(t, repo, false)
			upstream := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body))}}
			svc := &GeminiMessagesCompatService{cfg: cfg, httpUpstream: upstream, rateLimitService: rl}
			account := &Account{ID: 123, Platform: PlatformGemini, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"api_key": "test-key", "pool_mode": true, "pool_mode_retry_status_codes": []any{float64(403), float64(429)}, "base_url": "https://gw.example.com", "explicit_cache_upstream": true}}
			ctx := context.Background()
			requestBody := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
			if tc.bound {
				ctx = WithGeminiCachedContentBound(ctx)
				requestBody = `{"cachedContent":"cachedContents/test","contents":[{"role":"user","parts":[{"text":"hello"}]}]}`
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/v1beta/models/gemini-2.5-pro:%s", tc.action), strings.NewReader(requestBody))
			_, err := svc.ForwardNative(ctx, c, account, "gemini-2.5-pro", tc.action, false, []byte(requestBody))
			var fo *UpstreamFailoverError
			if tc.action == "countTokens" && tc.status == 402 {
				require.Error(t, err)
				require.False(t, errors.As(err, &fo))
				require.Equal(t, 1, upstream.calls)
				require.Zero(t, repo.pauses)
				require.Equal(t, tc.status, c.Writer.Status())
				return
			}
			require.ErrorAs(t, err, &fo)
			require.Equal(t, tc.status, fo.StatusCode)
			require.Equal(t, tc.body, string(fo.ResponseBody))
			require.Equal(t, 1, upstream.calls)
			if tc.paused {
				require.Equal(t, 1, repo.pauses)
				require.Equal(t, GatewayFailureReason("upstream_balance_exhausted"), fo.Reason)
				require.False(t, fo.RetryableOnSameAccount)
			} else {
				require.Zero(t, repo.pauses)
				require.NotEqual(t, GatewayFailureReason("upstream_balance_exhausted"), fo.Reason)
				require.Equal(t, tc.bound, fo.BoundUpstreamPassthrough)
				require.True(t, fo.RetryableOnSameAccount)
			}
		})
	}
}

func newWalletHTTPPathRateLimit(t *testing.T, repo *walletHTTPPathRepo, disabled bool) (*config.Config, *RateLimitService) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	prior := gatewayForwardingCache.Load()
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	t.Cleanup(func() {
		if prior != nil {
			gatewayForwardingCache.Store(prior)
		} else {
			gatewayForwardingCache.Store((*cachedGatewayForwardingSettings)(nil))
		}
	})
	cfg := &config.Config{}
	rl := NewRateLimitService(repo, nil, cfg, nil, nil)
	values := map[string]string{}
	if disabled {
		values["upstream_balance_auto_pause_enabled"] = "false"
	}
	rl.SetSettingService(NewSettingService(&balanceHTTPRegressionSettings{values: values}, cfg))
	return cfg, rl
}

func TestWalletBalanceAnthropicRetainsExistingErrorActivity(t *testing.T) {
	for _, baseURL := range []string{"https://ollama.com", DefaultOpenCodeGoAnthropicBaseURL} {
		for _, passthrough := range []bool{false, true} {
			for _, tc := range []struct {
				name, body      string
				status          int
				pause, activity bool
			}{
				{"wallet-402", `{"error":{"message":"Account balance is exhausted"}}`, 402, true, true},
				{"ordinary-402", `{"error":{"message":"This operation requires payment"}}`, 402, false, true},
				{"wallet-403", balanceHTTPRegressionResponse, 403, true, false},
			} {
				t.Run(fmt.Sprintf("%s/passthrough=%t/%s", baseURL, passthrough, tc.name), func(t *testing.T) {
					repo := &walletHTTPPathRepo{}
					cfg, rl := newWalletHTTPPathRateLimit(t, repo, false)
					deferred := NewDeferredService(nil, nil, time.Second)
					upstream := &geminiCompatHTTPUpstreamStub{response: &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(tc.body))}}
					svc := &GatewayService{cfg: cfg, rateLimitService: rl, deferredService: deferred, httpUpstream: upstream}
					account := &Account{ID: 123, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1,
						Credentials: map[string]any{"api_key": "test-key", "pool_mode": true, "base_url": baseURL}, Extra: map[string]any{"anthropic_passthrough": passthrough}}
					require.True(t, IsOllamaCloudUsageAccount(account) || IsOpenCodeGoUsageAccount(account))
					body := []byte(`{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[{"role":"user","content":"hello"}]}`)
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(string(body)))
					parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
					require.NoError(t, err)
					_, err = svc.Forward(c.Request.Context(), c, account, parsed)
					require.Error(t, err)
					require.Equal(t, 1, upstream.calls)
					_, ok := deferred.lastUsedUpdates.Load(account.ID)
					require.Equal(t, tc.activity, ok)
					if tc.pause {
						require.Equal(t, 1, repo.pauses)
					} else {
						require.Zero(t, repo.pauses)
					}
				})
			}
		}
	}
}
