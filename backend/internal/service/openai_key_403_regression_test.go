//go:build unit

package service

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

// Only pre-existing interfaces here: CI runs these tests against the old service too.
type key403CounterProbe struct {
	openAI403CounterCacheStub
	attempts int
}

func (p *key403CounterProbe) IncrementOpenAI403Count(ctx context.Context, id int64, window int) (int64, error) {
	p.attempts++
	return p.openAI403CounterCacheStub.IncrementOpenAI403Count(ctx, id, window)
}

func loadKey403Defaults(t *testing.T, limiter *RateLimitService) {
	t.Helper()
	repo := &opsRuntimeRefreshRepo{values: map[string]string{}}
	ops := &OpsService{settingRepo: repo, openAIGatewayService: &OpenAIGatewayService{rateLimitService: limiter}}
	require.NoError(t, ops.RefreshRuntimeSettings(context.Background()))
	require.EqualValues(t, 1, repo.calls.Load())
}

func checkKey403Fallback(t *testing.T, counter *key403CounterProbe, tempErr error) {
	t.Helper()
	repo := &rateLimitAccountRepoStub{tempErr: tempErr}
	limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	loadKey403Defaults(t, limiter)
	if counter != nil {
		limiter.SetOpenAI403CounterCache(counter)
	}
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	switchAccount := limiter.HandleUpstreamError(context.Background(), account, http.StatusForbidden,
		http.Header{}, []byte(`{"error":{"message":"temporary edge rejection"}}`))
	require.Zero(t, repo.setErrorCalls, "a local 403 counter or temporary write failure must not disable the account")
	require.True(t, switchAccount)
	require.Equal(t, 1, repo.tempCalls)
	if counter != nil {
		require.Equal(t, 1, counter.attempts)
	}
}

func TestOpenAIKey403CounterMissing(t *testing.T) {
	checkKey403Fallback(t, nil, nil)
}

func TestOpenAIKey403CounterUnavailable(t *testing.T) {
	counter := &key403CounterProbe{}
	counter.err = errors.New("counter unavailable")
	checkKey403Fallback(t, counter, nil)
}

func TestOpenAIKey403TempWriteFailed(t *testing.T) {
	counter := &key403CounterProbe{}
	counter.counts = []int64{1}
	checkKey403Fallback(t, counter, errors.New("temporary pause unavailable"))
}

func TestOpenAIKey403DiagnosticRedaction(t *testing.T) {
	const marker = "fixture-credential-403"
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"api_key": " " + marker + "\t"}}
	repo := &rateLimitAccountRepoStub{}
	limiter := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
	loadKey403Defaults(t, limiter)
	limiter.SetOpenAI403CounterCache(&openAI403CounterCacheStub{counts: []int64{1, 3}})
	for _, body := range []string{
		`{"error":{"message":"denied fixture-credential-403"},"extra":"raw-only-marker"}`,
		`{"error":{"message":"denied fixture-\u0063redential-403"},"extra":"raw-only-marker"}`,
	} {
		logs, stop := captureStructuredLog(t)
		disabled := limiter.HandleUpstreamError(context.Background(), account, 403, nil, []byte(body))
		stop()
		require.True(t, disabled)
		require.False(t, logs.ContainsMessage(marker) || logs.ContainsFieldValue("error", marker) || logs.ContainsFieldValue("upstream_message", marker), "403 logs exposed an account credential")
		require.False(t, logs.ContainsMessage("raw-only-marker"))
		require.NotContains(t, repo.lastTempReason+repo.lastErrorMsg, marker)
	}
	require.Contains(t, repo.lastTempReason, "denied")
	require.Contains(t, repo.lastErrorMsg, "denied")
	require.Contains(t, repo.lastErrorMsg, "consecutive_403=3/3")
}
