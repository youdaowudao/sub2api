//go:build unit && !red_old

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUpstreamPreConsumeRejectionEvidence(t *testing.T) {
	replace := func(old, replacement string) string {
		return strings.Replace(preConsumeRegressionResponse, old, replacement, 1)
	}
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"observed_template", preConsumeRegressionResponse, true},
		{"variable_decimal_precision", replace("0.000001 remaining, ＄0.000002", "0.001 remaining, ＄0.01000"), true},
		{"exact_decimal_comparison", replace("0.000001 remaining, ＄0.000002", "99999999999999999999.00000000000000000001 remaining, ＄99999999999999999999.00000000000000000002"), true},
		{"zero_remaining", replace("0.000001 remaining", "0.000000 remaining"), false},
		{"negative_remaining", replace("0.000001 remaining", "-0.000001 remaining"), false},
		{"equal_amounts", replace("0.000002 required", "0.000001 required"), false},
		{"required_less", replace("0.000002 required", "0.000000 required"), false},
		{"invalid_decimal", replace("0.000001 remaining", "1e-9 remaining"), false},
		{"excess_integer_digits", replace("0.000001 remaining", strings.Repeat("1", 21)+" remaining"), false},
		{"excess_fractional_digits", replace("0.000001 remaining", "0."+strings.Repeat("1", 21)+" remaining"), false},
		{"ordinary_forbidden", `{"error":{"message":"Permission denied"}}`, false},
		{"balance_exhausted", `{"error":{"code":"insufficient_user_quota","type":"new_api_error","message":"Insufficient user quota, remaining quota: ＄-0.001 (request id: req_fixture)"}}`, false},
		{"wrong_code", replace("insufficient_user_quota", "permission_denied"), false},
		{"wrong_type", replace("new_api_error", "error"), false},
		{"missing_type", replace(`"type":"new_api_error",`, ""), false},
		{"numeric_code", replace(`"insufficient_user_quota"`, "403"), false},
		{"duplicate_code", replace(`"code":"insufficient_user_quota"`, `"code":"permission_denied","code":"insufficient_user_quota"`), false},
		{"conflicting_envelope_type", replace(`{"error":`, `{"type":"error","error":`), false},
		{"conflicting_envelope_code", replace(`{"error":`, `{"code":"permission_denied","error":`), false},
		{"competing_detail", replace(`{"error":`, `{"detail":"Permission denied","error":`), false},
		{"competing_response_error", replace(`{"error":`, `{"response":{"error":{"code":"permission_denied"}},"error":`), false},
		{"unwrapped", strings.TrimSuffix(strings.TrimPrefix(preConsumeRegressionResponse, `{"error":`), "}"), false},
		{"malformed_json", strings.TrimSuffix(preConsumeRegressionResponse, "}"), false},
		{"trailing_garbage", preConsumeRegressionResponse + "x", false},
		{"unknown_currency", replace("＄0.000001", "$0.000001"), false},
		{"unknown_language", replace("Not enough quota to pre-consume for this request:", "预扣费额度失败:"), false},
		{"missing_request_id", replace(" (request id: req_fixture)", ""), false},
		{"double_request_id", replace("(request id: req_fixture)", "(request id: req_fixture) (request id: req_other)"), false},
		{"invalid_request_id", replace("req_fixture", "req.fixture"), false},
		{"oversized_request_id", replace("req_fixture", strings.Repeat("a", 129)), false},
		{"unknown_prose", replace(" required (", " required for this request ("), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := balanceProtectionAccount()
			require.Equal(t, tc.want, isUpstreamPreConsumeRejection(account, http.StatusForbidden, []byte(tc.body), true))
			require.False(t, isUpstreamPreConsumeRejection(account, http.StatusForbidden, []byte(tc.body), false))
			require.False(t, isUpstreamPreConsumeRejection(account, http.StatusPaymentRequired, []byte(tc.body), true))
			require.False(t, isUpstreamPreConsumeRejection(account, http.StatusTooManyRequests, []byte(tc.body), true))
		})
	}
}

func TestUpstreamPreConsumeRejectionAccountEligibility(t *testing.T) {
	for _, tc := range []struct {
		name   string
		modify func(*Account)
		want   bool
	}{
		{"eligible", func(*Account) {}, true},
		{"gemini", func(a *Account) { a.Platform = PlatformGemini }, true},
		{"non_pool", func(a *Account) { a.Credentials["pool_mode"] = false }, false},
		{"oauth", func(a *Account) { a.Type = AccountTypeOAuth }, false},
		{"inactive", func(a *Account) { a.Status = StatusError }, false},
		{"not_schedulable", func(a *Account) { a.Schedulable = false }, false},
		{"shadow", func(a *Account) { id := int64(9); a.ParentAccountID = &id }, false},
		{"custom_codes_enabled", func(a *Account) { a.Credentials["custom_error_codes_enabled"] = true }, false},
		{"matching_temp_rule", func(a *Account) {
			a.Credentials["temp_unschedulable_enabled"] = true
			a.Credentials["temp_unschedulable_rules"] = []any{map[string]any{"error_code": 403, "keywords": []any{"pre-consume"}, "duration_minutes": 3, "scope": "account"}}
		}, false},
		{"unrelated_temp_rule", func(a *Account) {
			a.Credentials["temp_unschedulable_enabled"] = true
			a.Credentials["temp_unschedulable_rules"] = []any{map[string]any{"error_code": 403, "keywords": []any{"permission denied"}, "duration_minutes": 3, "scope": "account"}}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := balanceProtectionAccount()
			tc.modify(account)
			require.Equal(t, tc.want, isUpstreamPreConsumeRejection(account, http.StatusForbidden, []byte(preConsumeRegressionResponse), true))
		})
	}
	require.False(t, isUpstreamPreConsumeRejection(nil, http.StatusForbidden, []byte(preConsumeRegressionResponse), true))
}

// Exercise the actual HTTP readers, not only complete=false on the predicate.
// A valid JSON prefix must not become complete again after an in-memory rewind.
func TestUpstreamPreConsumeHTTPEntryPointBoundaries(t *testing.T) {
	const exhausted = `{"error":{"code":"insufficient_user_quota","type":"new_api_error","message":"Insufficient user quota, remaining quota: ＄-0.001 (request id: req_fixture)"}}`
	textReader := func(body string) func(int64) io.ReadCloser {
		return func(int64) io.ReadCloser { return io.NopCloser(strings.NewReader(body)) }
	}
	for _, tc := range []struct {
		name       string
		reader     func(int64) io.ReadCloser
		autoPause  bool
		wantRetry  bool
		wantPauses int
		custom     bool
	}{
		{name: "read_failed_after_valid_json", reader: func(int64) io.ReadCloser {
			return io.NopCloser(io.MultiReader(strings.NewReader(preConsumeRegressionResponse), balanceHTTPReadFailure{}))
		}, autoPause: true, wantRetry: true},
		{name: "truncated_valid_json_prefix", reader: func(limit int64) io.ReadCloser {
			return io.NopCloser(strings.NewReader(preConsumeRegressionResponse + strings.Repeat(" ", int(limit)+1-len(preConsumeRegressionResponse))))
		}, autoPause: true, wantRetry: true},
		{name: "ordinary_403", reader: textReader(`{"error":{"message":"Forbidden"}}`), autoPause: true, wantRetry: true},
		{name: "true_exhaustion_enabled", reader: textReader(exhausted), autoPause: true, wantPauses: 1},
		{name: "true_exhaustion_disabled", reader: textReader(exhausted), autoPause: false, wantRetry: true},
		{name: "custom_rules_enabled", reader: textReader(preConsumeRegressionResponse), autoPause: true, wantRetry: true, custom: true},
	} {
		for _, gemini := range []bool{true, false} {
			route := "openai_cc_responses"
			if gemini {
				route = "gemini_native"
			}
			t.Run(route+"/"+tc.name, func(t *testing.T) {
				repo := &balanceHTTPRegressionRepo{}
				limit := openAIUpstreamErrorBodyReadLimitForConfig(nil)
				if gemini {
					limit = gatewayUpstreamErrorBodyReadLimit
				}
				body := tc.reader(limit)
				svc, c, account := newBalanceHTTPRegressionService(t, http.StatusForbidden, body, tc.autoPause, repo)
				var err error
				if gemini {
					gs, stub := newGeminiSkippedWriteService(http.StatusForbidden, "")
					gs.rateLimitService = svc.rateLimitService
					stub.response.Body = body
					account = geminiPoolModeAPIKeyAccount()
					account.Status, account.Schedulable = StatusActive, true
					if tc.custom {
						account.Credentials["custom_error_codes_enabled"] = true
						account.Credentials["custom_error_codes"] = []any{float64(429)}
					}
					c, _ = newGeminiNativeTestContext(t)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-flash:streamGenerateContent", strings.NewReader(preConsumeRegressionGeminiRequest))
					_, err = gs.ForwardNative(context.Background(), c, account, "gemini-2.5-flash", "streamGenerateContent", true, []byte(preConsumeRegressionGeminiRequest))
					require.Equal(t, 1, stub.calls)
				} else {
					account.Extra = map[string]any{"openai_responses_supported": true}
					if tc.custom {
						account.Credentials["custom_error_codes_enabled"] = true
						account.Credentials["custom_error_codes"] = []any{float64(429)}
					}
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(preConsumeRegressionCCRequest))
					c.Request.Header.Set("Content-Type", "application/json")
					_, err = svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(preConsumeRegressionCCRequest), "", "")
					upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
					require.True(t, ok)
					require.Len(t, upstream.requests, 1)
				}
				var fo *UpstreamFailoverError
				require.ErrorAs(t, err, &fo)
				require.Equal(t, http.StatusForbidden, fo.StatusCode)
				require.True(t, fo.ShouldRetryNextAccount())
				require.Equal(t, tc.wantRetry, fo.RetryableOnSameAccount)
				require.Equal(t, tc.wantPauses, repo.pauses)
				if tc.wantPauses > 0 {
					require.Equal(t, UpstreamBalanceExhaustedReason, fo.Reason)
				} else {
					require.NotEqual(t, UpstreamBalanceExhaustedReason, fo.Reason)
				}
				require.False(t, c.Writer.Written())
			})
		}
	}
}
