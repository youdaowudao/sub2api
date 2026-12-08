//go:build !red_old

package service

import (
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

func TestOpenAICapacityShedHonorsRetryAfter(t *testing.T) {
	for _, test := range []struct {
		name               string
		headers            http.Header
		body               string
		callerSameAccount  bool
		wantDelay          time.Duration
		wantUpstreamHint   time.Duration
		wantSameAccountTry bool
	}{
		{
			name:               "missing retry-after keeps same-account retry",
			body:               `{"error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later."}}`,
			wantDelay:          0,
			wantUpstreamHint:   0,
			wantSameAccountTry: true,
		},
		{
			name:               "http seconds within budget",
			headers:            http.Header{"Retry-After": []string{"6"}},
			wantDelay:          6 * time.Second,
			wantUpstreamHint:   6 * time.Second,
			wantSameAccountTry: true,
		},
		{
			name:               "http milliseconds within budget",
			headers:            http.Header{"Retry-After-Ms": []string{"6000"}},
			wantDelay:          6 * time.Second,
			wantUpstreamHint:   6 * time.Second,
			wantSameAccountTry: true,
		},
		{
			name:               "body seconds within budget",
			body:               `{"error":{"headers":{"retry-after":"7"},"message":"Our servers are currently overloaded. Please try again later."}}`,
			wantDelay:          7 * time.Second,
			wantUpstreamHint:   7 * time.Second,
			wantSameAccountTry: true,
		},
		{
			name:               "body milliseconds within budget",
			body:               `{"response":{"error":{"headers":{"retry-after-ms":"7000"},"message":"Our servers are currently overloaded. Please try again later."}}}`,
			wantDelay:          7 * time.Second,
			wantUpstreamHint:   7 * time.Second,
			wantSameAccountTry: true,
		},
		{
			name:               "exact max delay boundary still retries same account",
			headers:            http.Header{"Retry-After": []string{"8"}},
			wantDelay:          openAIRequestScopedRetryMaxDelay,
			wantUpstreamHint:   openAIRequestScopedRetryMaxDelay,
			wantSameAccountTry: true,
		},
		{
			name:               "long http retry-after skips non-pool same-account retry",
			headers:            http.Header{"Retry-After": []string{"60"}},
			wantDelay:          openAIRequestScopedRetryMaxDelay,
			wantUpstreamHint:   60 * time.Second,
			wantSameAccountTry: false,
		},
		{
			name:               "long event retry-after skips non-pool same-account retry",
			body:               `{"type":"error","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after":"315"}}}`,
			wantDelay:          openAIRequestScopedRetryMaxDelay,
			wantUpstreamHint:   315 * time.Second,
			wantSameAccountTry: false,
		},
		{
			name:               "pool-mode caller retains bounded same-account retry on long hint",
			body:               `{"type":"error","error":{"code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after":"315"}}}`,
			callerSameAccount:  true,
			wantDelay:          openAIRequestScopedRetryMaxDelay,
			wantUpstreamHint:   315 * time.Second,
			wantSameAccountTry: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			failoverErr := newOpenAIUpstreamFailoverError(
				http.StatusServiceUnavailable,
				test.headers,
				[]byte(test.body),
				"Our servers are currently overloaded. Please try again later.",
				test.callerSameAccount,
			)
			require.True(t, failoverErr.RequestScopedTransient)
			require.Equal(t, test.wantDelay, failoverErr.SameAccountRetryDelay)
			require.Equal(t, test.wantUpstreamHint, failoverErr.UpstreamRetryAfter)
			require.Equal(t, test.wantSameAccountTry, failoverErr.RetryableOnSameAccount)
		})
	}
}

func TestOpenAIStreamCapacityShedLongRetryAfterSkipsSameAccountReplay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, passthrough := range []bool{false, true} {
		for _, tc := range []struct {
			name            string
			retryAfter      string
			poolMode        bool
			wantSameAccount bool
			wantHint        time.Duration
		}{
			{name: "short_7s_oauth", retryAfter: "7", wantSameAccount: true, wantHint: 7 * time.Second},
			{name: "long_315s_oauth_switches", retryAfter: "315", wantSameAccount: false, wantHint: 315 * time.Second},
			{name: "long_315s_pool_keeps_retry", retryAfter: "315", poolMode: true, wantSameAccount: true, wantHint: 315 * time.Second},
		} {
			t.Run(fmt.Sprintf("passthrough=%t/%s", passthrough, tc.name), func(t *testing.T) {
				svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}}
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
				stream := strings.Join([]string{
					"event: response.created",
					`data: {"type":"response.created","response":{"id":"resp_1"}}`,
					"",
					"event: error",
					fmt.Sprintf(`data: {"type":"error","error":{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after":%q}}}`, tc.retryAfter),
					"",
				}, "\n")
				resp := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{},
					Body:       io.NopCloser(strings.NewReader(stream)),
				}
				account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Name: "acc"}
				if tc.poolMode {
					account.Type = AccountTypeAPIKey
					account.Credentials = map[string]any{"pool_mode": true}
				}
				var err error
				if passthrough {
					_, err = svc.handleStreamingResponsePassthrough(c.Request.Context(), resp, c, account, time.Now(), "model", "model")
				} else {
					_, err = svc.handleStreamingResponse(c.Request.Context(), resp, c, account, time.Now(), "model", "model")
				}
				var failoverErr *UpstreamFailoverError
				require.ErrorAs(t, err, &failoverErr)
				require.True(t, failoverErr.RequestScopedTransient)
				require.Equal(t, tc.wantSameAccount, failoverErr.RetryableOnSameAccount)
				require.Equal(t, tc.wantHint, failoverErr.UpstreamRetryAfter)
			})
		}
	}
}

func TestOpenAIOAuth429WrappedCapacityShedLongRetryAfterSkipsDeadlineWindow(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 921, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	payload := []byte(`{"type":"error","error":{"type":"rate_limit_error","code":"slow_down","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after":"315"}}}`)
	err := svc.newOpenAIAccountFailoverError(account, http.StatusTooManyRequests, nil, payload, "Our servers are currently overloaded. Please try again later.", false, false)

	require.True(t, err.RequestScopedTransient)
	require.False(t, err.RetryableOnSameAccount)
	require.True(t, err.SameAccountRetryDeadline.IsZero())
	require.Equal(t, 315*time.Second, err.UpstreamRetryAfter)
}
