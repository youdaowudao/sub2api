//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type countTokensCompatUpstream struct {
	anthropicHTTPUpstreamRecorder
	calls int
}

func (u *countTokensCompatUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, profile *tlsfingerprint.Profile) (*http.Response, error) {
	u.calls++
	return u.anthropicHTTPUpstreamRecorder.DoWithTLS(req, proxyURL, accountID, accountConcurrency, profile)
}

func newCountTokensCompatFixture(passthrough bool) (*GatewayService, *Account, *countTokensCompatUpstream, *tempUnschedScopeRepoStub) {
	account := newAnthropicAPIKeyAccountForTest()
	account.Extra["anthropic_passthrough"] = passthrough
	// Non-pool account: a genuine 404 must still reach the configured error-code policy.
	account.Credentials["custom_error_codes_enabled"] = true
	account.Credentials["custom_error_codes"] = []any{float64(http.StatusNotFound)}
	repo := &tempUnschedScopeRepoStub{}
	upstream := &countTokensCompatUpstream{}
	cfg := &config.Config{
		Gateway:  config.GatewayConfig{MaxLineSize: defaultMaxLineSize},
		Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false}},
	}
	svc := &GatewayService{cfg: cfg, httpUpstream: upstream, rateLimitService: &RateLimitService{cfg: cfg, accountRepo: repo}}
	return svc, account, upstream, repo
}

func countTokensCompatErrorResponse(t *testing.T, status int, message string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]any{"type": "error", "error": map[string]any{"type": "not_found_error", "message": message}})
	require.NoError(t, err)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(string(body)))}
}

func forwardCountTokensCompat(t *testing.T, svc *GatewayService, account *Account) (*httptest.ResponseRecorder, *gin.Context, error) {
	t.Helper()
	const model = "claude-sonnet-4-5"
	body := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", strings.NewReader(string(body)))
	parsed := &ParsedRequest{Model: model, Body: NewRequestBodyRef(body)}
	err := svc.ForwardCountTokens(context.Background(), c, account, parsed)
	return rec, c, err
}

func requireCountTokensNoPenalty(t *testing.T, repo *tempUnschedScopeRepoStub) {
	t.Helper()
	require.Zero(t, repo.errorCalls)
	require.Zero(t, repo.tempCalls)
	require.Empty(t, repo.modelRateLimitCalls)
}

func requireCountTokensCompatibilityResponse(t *testing.T, rec *httptest.ResponseRecorder, c *gin.Context, err error) {
	t.Helper()
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Equal(t, "error", gjson.Get(rec.Body.String(), "type").String())
	require.Equal(t, "not_found_error", gjson.Get(rec.Body.String(), "error.type").String())
	require.Equal(t, "count_tokens endpoint is not supported by upstream", gjson.Get(rec.Body.String(), "error.message").String())
	for _, key := range []string{OpsUpstreamStatusCodeKey, OpsUpstreamErrorMessageKey, OpsUpstreamErrorDetailKey, OpsUpstreamErrorsKey} {
		_, exists := c.Get(key)
		require.False(t, exists, "compatibility response must not set upstream failure context %s", key)
	}
}

func TestForwardCountTokensAnthropicAPIKey_Endpoint404Compatibility(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		passthrough bool
		message     string
	}{
		{"ordinary_invalid_url", false, "Invalid URL (POST /v1/messages/count_tokens)"},
		{"passthrough_explicit_unsupported", true, "count_tokens endpoint is not supported by upstream"},
		{"passthrough_endpoint_not_found_before_penalty", true, "Not found: /v1/messages/count_tokens"},
		{"ordinary_explicit_unsupported", false, "count_tokens endpoint is not supported by upstream"},
		{"ordinary_endpoint_not_found", false, "Not found: /v1/messages/count_tokens"},
		{"ordinary_route_not_found", false, "count_tokens route not found"},
		{"passthrough_invalid_url", true, "Invalid URL (POST /v1/messages/count_tokens)"},
		{"passthrough_route_not_found", true, "count_tokens route not found"},
		{"ordinary_case_and_whitespace", false, "  COUNT_TOKENS ROUTE NOT FOUND  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, upstream, repo := newCountTokensCompatFixture(tc.passthrough)
			upstream.resp = countTokensCompatErrorResponse(t, http.StatusNotFound, tc.message)
			rec, c, err := forwardCountTokensCompat(t, svc, account)
			requireCountTokensCompatibilityResponse(t, rec, c, err)
			requireCountTokensNoPenalty(t, repo)
			require.Equal(t, 1, upstream.calls)
		})
	}
}

func TestForwardCountTokensAnthropicAPIKey_PreservesNonExplicitErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		mode := "ordinary"
		if passthrough {
			mode = "passthrough"
		}
		t.Run(mode, func(t *testing.T) {
			for _, tc := range []struct {
				name             string
				message          string
				legacyMatch      bool
				wantModelPenalty bool
			}{
				{name: "generic_404", message: "resource not found"},
				{name: "empty_message"},
				{name: "model_not_found", message: "model not found: claude-unknown", wantModelPenalty: true},
				{name: "model_not_found_mentions_path", message: "model not found for /v1/messages/count_tokens", legacyMatch: true, wantModelPenalty: true},
				{name: "legacy_endpoint_variant", message: "Not found: /v1/messages/count_tokens?beta=true", legacyMatch: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					svc, account, upstream, repo := newCountTokensCompatFixture(passthrough)
					upstream.resp = countTokensCompatErrorResponse(t, http.StatusNotFound, tc.message)
					rec, c, err := forwardCountTokensCompat(t, svc, account)
					if passthrough && tc.legacyMatch {
						requireCountTokensCompatibilityResponse(t, rec, c, err)
					} else {
						require.Error(t, err)
						require.Equal(t, http.StatusNotFound, rec.Code)
						require.Equal(t, "upstream_error", gjson.Get(rec.Body.String(), "error.type").String())
						require.Equal(t, http.StatusNotFound, c.GetInt(OpsUpstreamStatusCodeKey))
					}
					if tc.wantModelPenalty {
						require.Len(t, repo.modelRateLimitCalls, 1)
						require.Zero(t, repo.errorCalls)
					} else {
						require.Equal(t, 1, repo.errorCalls, "non-explicit 404 must still follow existing configured error policy")
						require.Empty(t, repo.modelRateLimitCalls)
					}
					require.Zero(t, repo.tempCalls)
					require.Equal(t, 1, upstream.calls)
				})
			}
		})
	}
}

func TestForwardCountTokensAnthropicAPIKey_PreservesOtherStatusAndTransportErrors(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		mode := "ordinary"
		if passthrough {
			mode = "passthrough"
		}
		t.Run(mode, func(t *testing.T) {
			for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, 529, http.StatusInternalServerError} {
				t.Run(strconv.Itoa(status)+"_non404", func(t *testing.T) {
					svc, account, upstream, repo := newCountTokensCompatFixture(passthrough)
					if status == http.StatusBadRequest {
						// An unknown upstream model keeps this boundary test independent of the
						// existing Claude thinking-signature retry settings/cache.
						account.Credentials["model_mapping"] = map[string]any{"claude-sonnet-4-5": "synthetic-count-model"}
					}
					upstream.resp = countTokensCompatErrorResponse(t, status, "Invalid URL (POST /v1/messages/count_tokens)")
					rec, _, err := forwardCountTokensCompat(t, svc, account)
					require.Error(t, err)
					require.Equal(t, status, rec.Code)
					require.Equal(t, "upstream_error", gjson.Get(rec.Body.String(), "error.type").String())
					requireCountTokensNoPenalty(t, repo) // The fixture only enables the 404 error policy.
					require.Equal(t, 1, upstream.calls)
				})
			}
			t.Run("transport_error", func(t *testing.T) {
				svc, account, upstream, repo := newCountTokensCompatFixture(passthrough)
				upstream.err = errors.New("synthetic transport failure")
				rec, _, err := forwardCountTokensCompat(t, svc, account)
				require.Error(t, err)
				require.Equal(t, http.StatusBadGateway, rec.Code)
				require.Equal(t, "upstream_error", gjson.Get(rec.Body.String(), "error.type").String())
				requireCountTokensNoPenalty(t, repo)
				require.Equal(t, 1, upstream.calls)
			})
			t.Run("response_read_error", func(t *testing.T) {
				svc, account, upstream, repo := newCountTokensCompatFixture(passthrough)
				upstream.resp = &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: &streamReadCloser{payload: []byte("partial"), err: errors.New("synthetic read failure")}}
				rec, _, err := forwardCountTokensCompat(t, svc, account)
				require.Error(t, err)
				require.Equal(t, http.StatusBadGateway, rec.Code)
				require.Equal(t, "upstream_error", gjson.Get(rec.Body.String(), "error.type").String())
				requireCountTokensNoPenalty(t, repo)
				require.Equal(t, 1, upstream.calls)
			})
		})
	}
}

func TestForwardCountTokensAnthropicAPIKey_SuccessAfterEndpoint404(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		mode := "ordinary"
		if passthrough {
			mode = "passthrough"
		}
		t.Run(mode, func(t *testing.T) {
			svc, account, upstream, repo := newCountTokensCompatFixture(passthrough)
			upstream.resp = countTokensCompatErrorResponse(t, http.StatusNotFound, "count_tokens endpoint is not supported by upstream")
			rec, c, err := forwardCountTokensCompat(t, svc, account)
			requireCountTokensCompatibilityResponse(t, rec, c, err)
			const successBody = `{"input_tokens":23}`
			upstream.resp = &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(successBody))}
			rec, _, err = forwardCountTokensCompat(t, svc, account)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, successBody, rec.Body.String())
			require.Equal(t, 2, upstream.calls, "each request must still reach upstream")
			requireCountTokensNoPenalty(t, repo)
		})
	}
}

func TestForwardCountTokensEndpoint404_OtherAccountUnchanged(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name       string
		platform   string
		typ        string
		errorCalls int
	}{
		{"other_platform_apikey", PlatformOpenAI, AccountTypeAPIKey, 1},
		{"anthropic_setup_token", PlatformAnthropic, AccountTypeSetupToken, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, upstream, repo := newCountTokensCompatFixture(false)
			account.Platform, account.Type = tc.platform, tc.typ
			if tc.typ == AccountTypeSetupToken {
				account.Credentials["access_token"] = "synthetic-access-token"
			}
			upstream.resp = countTokensCompatErrorResponse(t, http.StatusNotFound, "Invalid URL (POST /v1/messages/count_tokens)")
			rec, _, err := forwardCountTokensCompat(t, svc, account)
			require.Error(t, err)
			require.Equal(t, http.StatusNotFound, rec.Code)
			require.Equal(t, "upstream_error", gjson.Get(rec.Body.String(), "error.type").String())
			require.Equal(t, tc.errorCalls, repo.errorCalls)
			require.Equal(t, 1, upstream.calls)
		})
	}
}
