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
