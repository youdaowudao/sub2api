//go:build unit && !red_old

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGatewayService_RotatedClaudeToken_RetryBudgetExceeded(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origMaxRetryElapsed := maxRetryElapsed
	maxRetryElapsed = 0
	t.Cleanup(func() {
		maxRetryElapsed = origMaxRetryElapsed
	})

	for _, tc := range []struct {
		name         string
		accountType  string
		storedToken  string
		wantReads    int
		wantCooldown int
		wantError    int
	}{
		{name: "setup_token_rotated", accountType: AccountTypeSetupToken, storedToken: "new-token", wantReads: 1},
		{name: "setup_token_unchanged", accountType: AccountTypeSetupToken, storedToken: "old-token", wantReads: 1, wantError: 1},
		{name: "oauth_rotated", accountType: AccountTypeOAuth, storedToken: "new-token", wantReads: 1},
		{name: "oauth_unchanged", accountType: AccountTypeOAuth, storedToken: "old-token", wantReads: 1, wantCooldown: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := &Account{
				ID: 72, Platform: PlatformAnthropic, Type: tc.accountType,
				Status: StatusActive, Schedulable: true, Concurrency: 1,
				Credentials: map[string]any{"access_token": "old-token", "refresh_token": "refresh-token"},
			}
			latest := *account
			latest.Credentials = map[string]any{"access_token": tc.storedToken, "refresh_token": "new-refresh-token"}

			repo := &rotatedClaudeTokenRepo{account: account}
			cache := newClaudeTokenCacheStub()
			require.NoError(t, cache.SetAccessToken(context.Background(), ClaudeTokenCacheKey(account), "old-token", time.Hour))

			cfg := &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}
			calls := 0
			var rejectedBody *rotatedClaudeTokenBody
			upstream := &systemOneHTTPUpstream{do: func(req *http.Request) (*http.Response, error) {
				calls++
				require.Equal(t, "Bearer old-token", getHeaderRaw(req.Header, "authorization"))
				// The refresh completes while the slow upstream request is in flight.
				repo.account = &latest
				rejectedBody = &rotatedClaudeTokenBody{Reader: strings.NewReader(`{"type":"error","error":{"type":"authentication_error","message":"OAuth access token has been revoked"}}`)}
				return &http.Response{StatusCode: http.StatusUnauthorized, Header: make(http.Header), Body: rejectedBody}, nil
			}}

			svc := &GatewayService{
				cfg: cfg, accountRepo: repo, httpUpstream: upstream,
				claudeTokenProvider: NewClaudeTokenProvider(repo, cache, nil),
				rateLimitService:    &RateLimitService{cfg: cfg, accountRepo: repo},
				deferredService:     &DeferredService{},
			}
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			body := []byte(`{"model":"claude-sonnet-4-6","stream":false,"max_tokens":32,"messages":[{"role":"user","content":"hello"}]}`)
			parsed, err := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
			require.NoError(t, err)

			result, err := svc.Forward(context.Background(), c, account, parsed)
			require.Nil(t, result)
			var failover *UpstreamFailoverError
			require.ErrorAs(t, err, &failover)
			require.Equal(t, http.StatusUnauthorized, failover.StatusCode)
			require.False(t, c.Writer.Written(), "leave the response available for account failover")

			require.Equal(t, 1, calls, "do not retry in-loop once retry budget elapsed")
			require.Equal(t, tc.wantReads, repo.reads)
			require.Equal(t, tc.wantCooldown, repo.cooldownCalls)
			require.Equal(t, tc.wantError, repo.errorCalls)
			require.NotNil(t, rejectedBody)
			require.True(t, rejectedBody.closed)

			if tc.storedToken != "old-token" {
				cached, cacheErr := cache.GetAccessToken(context.Background(), ClaudeTokenCacheKey(account))
				require.NoError(t, cacheErr)
				require.NotEqual(t, "old-token", cached)
			}
		})
	}
}
