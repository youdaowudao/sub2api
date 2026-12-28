//go:build unit && !red_old

package service

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShouldStopOpenAIOAuth429Failover_AfterBoundedFullWindows(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeOAuth}
	apiKeyAccount := &Account{ID: 43, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	var state OpenAIOAuth429FailoverState

	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 1, &state))

	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 1, &state))
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 2, &state))
	require.True(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 3, &state))
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(apiKeyAccount, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 1, &state))
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusInternalServerError}, 1, &state))
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 0, &state))
}

func TestShouldStopOpenAIOAuth429Failover_TracksOneGrokFollowupAttempt(t *testing.T) {
	svc := &OpenAIGatewayService{}
	account := &Account{ID: 44, Platform: PlatformGrok, Type: AccountTypeOAuth}
	apiKeyAccount := &Account{ID: 45, Platform: PlatformGrok, Type: AccountTypeAPIKey}

	t.Run("429 then 500 stops after one followup", func(t *testing.T) {
		var state OpenAIOAuth429FailoverState
		require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 1, &state))
		require.True(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusInternalServerError}, 2, &state))
	})

	t.Run("500 then 429 still allows one followup", func(t *testing.T) {
		var state OpenAIOAuth429FailoverState
		require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusInternalServerError}, 1, &state))
		require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 2, &state))
		require.True(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusBadGateway}, 3, &state))
	})

	t.Run("OAuth 429 then API-key failure consumes the same followup", func(t *testing.T) {
		var state OpenAIOAuth429FailoverState
		require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 1, &state))
		require.True(t, svc.ShouldStopOpenAIOAuth429Failover(apiKeyAccount, &UpstreamFailoverError{StatusCode: http.StatusInternalServerError}, 2, &state))
	})

	var state OpenAIOAuth429FailoverState
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(account, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 0, &state))
	require.False(t, svc.ShouldStopOpenAIOAuth429Failover(apiKeyAccount, &UpstreamFailoverError{StatusCode: http.StatusTooManyRequests}, 2, &state))
}
