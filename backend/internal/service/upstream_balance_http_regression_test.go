package service

import (
	"bytes"
	"context"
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

// This test uses the existing Forward API and types so that CI's RED check
// can transplant it onto the old implementation. The extra repository method
// is deliberately defined on the test double, not referenced on a new interface.
type balanceHTTPRegressionRepo struct {
	AccountRepository
	pauses int
	until  time.Time
	reason string
	err    error
}

func (r *balanceHTTPRegressionRepo) SetBalanceTempUnschedulableIfEligible(_ context.Context, _ *Account, until time.Time, reason string) (bool, error) {
	r.pauses++
	r.until, r.reason = until, reason
	return r.err == nil, r.err
}

type balanceHTTPRegressionSettings struct {
	SettingRepository
	values map[string]string
}

func (r *balanceHTTPRegressionSettings) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return r.values, nil
}

func newBalanceHTTPRegressionService(t *testing.T, status int, responseBody io.ReadCloser, enabled bool, repo *balanceHTTPRegressionRepo) (*OpenAIGatewayService, *gin.Context, *Account) {
	t.Helper()
	prior := gatewayForwardingCache.Load()
	gatewayForwardingCache.Store(&cachedGatewayForwardingSettings{})
	t.Cleanup(func() {
		if prior != nil {
			gatewayForwardingCache.Store(prior)
		} else {
			gatewayForwardingCache.Store((*cachedGatewayForwardingSettings)(nil))
		}
	})
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(nil))
	c.Request.Header.Set("Content-Type", "application/json")
	cfg := &config.Config{Gateway: config.GatewayConfig{ForceCodexCLI: false}}
	rl := NewRateLimitService(repo, nil, cfg, nil, nil)
	values := map[string]string{}
	if !enabled {
		values["upstream_balance_auto_pause_enabled"] = "false"
	}
	rl.SetSettingService(NewSettingService(&balanceHTTPRegressionSettings{values: values}, cfg))
	svc := &OpenAIGatewayService{
		cfg:              cfg,
		rateLimitService: rl,
		httpUpstream: &httpUpstreamRecorder{resp: &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       responseBody,
		}},
	}
	account := &Account{
		ID: 1001, Name: "wallet-test", Platform: PlatformOpenAI,
		Type: AccountTypeAPIKey, Concurrency: 1, Status: StatusActive, Schedulable: true,
		Credentials:    map[string]any{"api_key": "sk-test", "pool_mode": true},
		RateMultiplier: f64p(1),
	}
	return svc, c, account
}

const balanceHTTPRegressionRequest = `{"model":"gpt-5.4","stream":false,"input":[{"type":"text","text":"hello"}]}`
const balanceHTTPRegressionResponse = `{"error":{"code":"INSUFFICIENT_BALANCE","message":"Insufficient account balance"}}`

func TestPoolWalletBalanceHTTPErrorPausesAndStopsSameAccountRetry(t *testing.T) {
	repo := &balanceHTTPRegressionRepo{}
	svc, c, account := newBalanceHTTPRegressionService(t, http.StatusForbidden, io.NopCloser(strings.NewReader(balanceHTTPRegressionResponse)), true, repo)
	before := time.Now()
	_, err := svc.Forward(context.Background(), c, account, []byte(balanceHTTPRegressionRequest))
	var fo *UpstreamFailoverError
	require.ErrorAs(t, err, &fo)
	require.Equal(t, http.StatusForbidden, fo.StatusCode)
	require.True(t, fo.ShouldRetryNextAccount())
	require.Equal(t, 1, repo.pauses)
	require.False(t, fo.RetryableOnSameAccount)
	require.WithinRange(t, repo.until, before.Add(10*time.Minute), time.Now().Add(10*time.Minute))
	require.Contains(t, repo.reason, "upstream_balance_exhausted")
	require.False(t, c.Writer.Written())
}

// The error envelope and message grammar come from saved production events;
// both amounts and the request ID are synthetic.
const preConsumeRegressionResponse = `{"error":{"code":"insufficient_user_quota","type":"new_api_error","message":"Not enough quota to pre-consume for this request: ＄0.000001 remaining, ＄0.000002 required (request id: req_fixture)"}}`
const preConsumeRegressionCCRequest = `{"model":"gpt-5.4","messages":[{"role":"user","content":"hello"}],"stream":false}`

func TestUpstreamPreConsumeOpenAICCResponsesNoSameAccountRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
	}{{"auto_pause_on", true}, {"auto_pause_off", false}} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &balanceHTTPRegressionRepo{}
			svc, c, account := newBalanceHTTPRegressionService(t, http.StatusForbidden, io.NopCloser(strings.NewReader(preConsumeRegressionResponse)), tc.enabled, repo)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(preConsumeRegressionCCRequest))
			c.Request.Header.Set("Content-Type", "application/json")
			account.Extra = map[string]any{"openai_responses_supported": true}
			result, err := svc.ForwardAsChatCompletions(context.Background(), c, account, []byte(preConsumeRegressionCCRequest), "", "")
			var fo *UpstreamFailoverError
			require.Nil(t, result)
			require.ErrorAs(t, err, &fo)
			upstream, ok := svc.httpUpstream.(*httpUpstreamRecorder)
			require.True(t, ok)
			require.Len(t, upstream.requests, 1)
			require.Equal(t, "/v1/responses", upstream.lastReq.URL.Path)
			require.Equal(t, http.StatusForbidden, fo.StatusCode)
			require.Equal(t, preConsumeRegressionResponse, string(fo.ResponseBody))
			require.True(t, fo.ShouldRetryNextAccount())
			require.Zero(t, repo.pauses)
			require.False(t, c.Writer.Written())
			require.False(t, fo.RetryableOnSameAccount, "explicit pre-consume rejection must not replay on the same account")
		})
	}
}
