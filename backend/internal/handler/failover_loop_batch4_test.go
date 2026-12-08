//go:build !red_old

package handler

import (
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/stretchr/testify/require"
)

func TestSameAccountRetryLogLimitMatchesEnforcedBudget(t *testing.T) {
	t.Run("deadline bound budget reports no count cap", func(t *testing.T) {
		err := &service.UpstreamFailoverError{
			RetryableOnSameAccount:   true,
			SameAccountRetryDeadline: time.Now().Add(2 * time.Minute),
		}
		require.Equal(t, -1, sameAccountRetryLogLimit(err, maxSameAccountRetries))
		// The reported limit must not contradict the enforced budget.
		require.True(t, sameAccountRetryAllowed(err, 80, maxSameAccountRetries))
		require.Greater(t, sameAccountRetryBudgetRemaining(err), time.Minute)
	})

	t.Run("error specific cap is the reported limit", func(t *testing.T) {
		err := &service.UpstreamFailoverError{
			RetryableOnSameAccount:   true,
			SameAccountRetryDeadline: time.Now().Add(time.Minute),
			SameAccountRetryMax:      1,
		}
		require.Equal(t, 1, sameAccountRetryLogLimit(err, maxSameAccountRetries))
		require.False(t, sameAccountRetryAllowed(err, 1, maxSameAccountRetries))
		// Count-bound budgets do not carry a remaining window.
		require.Equal(t, time.Duration(0), sameAccountRetryBudgetRemaining(err))
	})

	t.Run("count bound budget reports the pool limit", func(t *testing.T) {
		err := &service.UpstreamFailoverError{RetryableOnSameAccount: true}
		require.Equal(t, maxSameAccountRetries, sameAccountRetryLogLimit(err, maxSameAccountRetries))
		require.Equal(t, time.Duration(0), sameAccountRetryBudgetRemaining(err))
	})

	t.Run("error cap above the pool limit keeps the pool limit", func(t *testing.T) {
		err := &service.UpstreamFailoverError{RetryableOnSameAccount: true, SameAccountRetryMax: 5}
		require.Equal(t, maxSameAccountRetries, sameAccountRetryLogLimit(err, maxSameAccountRetries))
		require.True(t, sameAccountRetryAllowed(err, maxSameAccountRetries-1, maxSameAccountRetries))
		require.False(t, sameAccountRetryAllowed(err, maxSameAccountRetries, maxSameAccountRetries))
	})

	t.Run("disabled budget stays zero", func(t *testing.T) {
		err := &service.UpstreamFailoverError{RetryableOnSameAccount: true, SameAccountRetryMax: 1}
		require.Equal(t, 0, sameAccountRetryLogLimit(err, 0))
	})

	t.Run("nil error keeps the caller limit", func(t *testing.T) {
		require.Equal(t, maxSameAccountRetries, sameAccountRetryLogLimit(nil, maxSameAccountRetries))
		require.Equal(t, time.Duration(0), sameAccountRetryBudgetRemaining(nil))
	})

	t.Run("elapsed deadline reports no remaining budget", func(t *testing.T) {
		err := &service.UpstreamFailoverError{SameAccountRetryDeadline: time.Now().Add(-time.Second)}
		require.Equal(t, time.Duration(0), sameAccountRetryBudgetRemaining(err))
		require.False(t, sameAccountRetryAllowed(err, 0, maxSameAccountRetries))
	})
}

func TestWSSameAccountRetryRetainsBoundedRequestScopedCapacityRetry(t *testing.T) {
	account := &service.Account{Type: service.AccountTypeAPIKey, Credentials: map[string]any{"pool_mode": true, "pool_mode_retry_count": float64(1)}}
	failure := &service.UpstreamFailoverError{
		StatusCode: http.StatusServiceUnavailable, RetryableOnSameAccount: true, RequestScopedTransient: true,
	}
	t.Run("first attempt may retry", func(t *testing.T) {
		require.True(t, wsSameAccountRetryAllowed(account, failure, 0))
	})
	t.Run("configured limit still applies", func(t *testing.T) {
		require.False(t, wsSameAccountRetryAllowed(account, failure, 1))
	})
	t.Run("non-transient 503 cannot retry", func(t *testing.T) {
		other := *failure
		other.RequestScopedTransient = false
		require.False(t, wsSameAccountRetryAllowed(account, &other, 0))
	})
	t.Run("explicit zero disables capacity retry", func(t *testing.T) {
		disabled := &service.Account{Type: service.AccountTypeAPIKey, Credentials: map[string]any{"pool_mode": true, "pool_mode_retry_count": float64(0)}}
		require.False(t, wsSameAccountRetryAllowed(disabled, failure, 0))
	})
	t.Run("OAuth 429 with deadline still retries", func(t *testing.T) {
		rateLimit := &service.UpstreamFailoverError{
			StatusCode: http.StatusTooManyRequests, RetryableOnSameAccount: true, SameAccountRetryDeadline: time.Now().Add(time.Minute),
		}
		require.True(t, wsSameAccountRetryAllowed(account, rateLimit, 0))
	})
}
