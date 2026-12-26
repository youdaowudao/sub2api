//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/stretchr/testify/require"
)

func anthropicUsageResponse(t *testing.T, raw string) *ClaudeUsageResponse {
	t.Helper()
	var response ClaudeUsageResponse
	require.NoError(t, json.Unmarshal([]byte(raw), &response))
	return &response
}

func TestRecoverAnthropicOAuthAccountRateLimitRequiresExplicitRecoveredWindows(t *testing.T) {
	limitedAt := time.Now().Add(-time.Hour)
	resetAt := time.Now().Add(24 * time.Hour)
	account := &Account{
		ID:               42,
		Platform:         PlatformAnthropic,
		Type:             AccountTypeOAuth,
		RateLimitedAt:    &limitedAt,
		RateLimitResetAt: &resetAt,
	}
	repo := &fableRecoveryRepo{accountClear: true}

	response := anthropicUsageResponse(t, `{"five_hour":{"utilization":0},"seven_day":{"utilization":0}}`)
	require.True(t, recoverAnthropicOAuthAccountRateLimit(t.Context(), repo, account, response))
	require.Nil(t, account.RateLimitedAt)
	require.Nil(t, account.RateLimitResetAt)

	for name, raw := range map[string]string{
		"missing five hour":          `{"seven_day":{"utilization":0}}`,
		"missing seven day":          `{"five_hour":{"utilization":0}}`,
		"null five hour":             `{"five_hour":null,"seven_day":{"utilization":0}}`,
		"null seven day":             `{"five_hour":{"utilization":0},"seven_day":null}`,
		"null five hour utilization": `{"five_hour":{"utilization":null},"seven_day":{"utilization":0}}`,
		"null seven day utilization": `{"five_hour":{"utilization":0},"seven_day":{"utilization":null}}`,
		"five hour still exhausted":  `{"five_hour":{"utilization":100},"seven_day":{"utilization":0}}`,
		"seven day still exhausted":  `{"five_hour":{"utilization":0},"seven_day":{"utilization":100}}`,
	} {
		t.Run(name, func(t *testing.T) {
			limitedAt := time.Now().Add(-time.Hour)
			resetAt := time.Now().Add(24 * time.Hour)
			account := &Account{ID: 42, Platform: PlatformAnthropic, Type: AccountTypeOAuth, RateLimitedAt: &limitedAt, RateLimitResetAt: &resetAt}
			require.False(t, recoverAnthropicOAuthAccountRateLimit(t.Context(), repo, account, anthropicUsageResponse(t, raw)))
			require.NotNil(t, account.RateLimitResetAt)
		})
	}
}

func TestRecoverAnthropicOAuthAccountRateLimitDoesNotClearNewerGeneration(t *testing.T) {
	limitedAt := time.Now().Add(-time.Hour)
	resetAt := time.Now().Add(24 * time.Hour)
	account := &Account{
		ID:               42,
		Platform:         PlatformAnthropic,
		Type:             AccountTypeOAuth,
		RateLimitedAt:    &limitedAt,
		RateLimitResetAt: &resetAt,
	}
	repo := &fableRecoveryRepo{accountClear: false}

	require.False(t, recoverAnthropicOAuthAccountRateLimit(t.Context(), repo, account,
		anthropicUsageResponse(t, `{"five_hour":{"utilization":0},"seven_day":{"utilization":0}}`)))
	require.NotNil(t, account.RateLimitedAt)
	require.NotNil(t, account.RateLimitResetAt)
}

type oauthRecoveryProbe struct {
	sessionWindowMockRepo
	account  Account
	windows  *ClaudeUsageResponse
	fetches  int
	observed [][2]time.Time
	onFetch  func()
}

func (r *oauthRecoveryProbe) GetByID(context.Context, int64) (*Account, error) {
	snapshot := r.account
	return &snapshot, nil
}

func (r *oauthRecoveryProbe) UpdateExtra(context.Context, int64, map[string]any) error {
	return nil
}

func (r *oauthRecoveryProbe) FetchUsage(context.Context, string, string) (*ClaudeUsageResponse, error) {
	panic("expected account-scoped probe")
}

func (r *oauthRecoveryProbe) FetchUsageWithOptions(context.Context, *ClaudeUsageFetchOptions) (*ClaudeUsageResponse, error) {
	r.fetches++
	if r.onFetch != nil {
		r.onFetch()
	}
	return r.windows, nil
}

func (r *oauthRecoveryProbe) ClearAnthropicOAuthRateLimitIfObserved(_ context.Context, id int64, limited, reset time.Time) (bool, error) {
	r.observed = append(r.observed, [2]time.Time{limited, reset})
	if id != r.account.ID || !limited.Equal(*r.account.RateLimitedAt) || !reset.Equal(*r.account.RateLimitResetAt) {
		return false, nil
	}
	r.account.RateLimitedAt, r.account.RateLimitResetAt = nil, nil
	return true, nil
}

func newOAuthRecoveryProbe(t *testing.T) (*AccountUsageService, *oauthRecoveryProbe) {
	t.Helper()
	limited, reset := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	probe := &oauthRecoveryProbe{
		account: Account{
			ID: 12, GroupIDs: []int64{1}, Platform: PlatformAnthropic, Type: AccountTypeOAuth,
			Status: StatusActive, RateLimitedAt: &limited, RateLimitResetAt: &reset,
			Credentials: map[string]any{"access_token": "synthetic"},
		},
		windows: anthropicUsageResponse(t, `{"five_hour":{"utilization":0},"seven_day":{"utilization":0}}`),
	}
	return &AccountUsageService{accountRepo: probe, usageFetcher: probe, cache: NewUsageCache()}, probe
}

func TestAnthropicUsageRecoveryOnlyByAuthorizedFreshCaller(t *testing.T) {
	ctx := adminaccess.WithPrincipal(t.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{
		Rules: []adminaccess.Rule{{Permissions: []string{"accounts.usage.read"}, GroupIDs: []int64{1}, AccountTypes: []string{AccountTypeOAuth}, Platforms: []string{PlatformAnthropic}}},
	}})
	svc, probe := newOAuthRecoveryProbe(t)
	usage, err := svc.GetUsage(ctx, probe.account.ID, true)
	require.NoError(t, err)
	require.NotNil(t, usage.FiveHour)
	require.Empty(t, probe.observed)
	_, err = svc.GetUsage(t.Context(), probe.account.ID)
	require.NoError(t, err)
	require.Equal(t, 1, probe.fetches)
	require.Empty(t, probe.observed, "administrator hitting a restricted caller's cache must not clear the limit")
	require.NotNil(t, probe.account.RateLimitResetAt)

	svc.cache.apiCache.Delete(probe.account.ID)
	_, err = svc.GetUsage(t.Context(), probe.account.ID)
	require.NoError(t, err)
	require.Equal(t, 2, probe.fetches)
	require.Len(t, probe.observed, 1)
	require.Nil(t, probe.account.RateLimitResetAt)
}

func TestAnthropicUsageRecoveryCannotClearNew429FromSharedProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		svc, probe := newOAuthRecoveryProbe(t)
		first := [2]time.Time{*probe.account.RateLimitedAt, *probe.account.RateLimitResetAt}
		started, release := make(chan struct{}), make(chan struct{})
		probe.onFetch = func() {
			close(started)
			<-release
		}
		errs := make(chan error, 2)
		read := func() {
			_, err := svc.GetUsage(t.Context(), probe.account.ID)
			errs <- err
		}
		go read()
		<-started
		// A newer 429 arrives after A's request. B reads it and joins A's flight.
		limited, reset := time.Now(), time.Now().Add(2*time.Hour)
		probe.account.RateLimitedAt, probe.account.RateLimitResetAt = &limited, &reset
		go read()
		time.Sleep(apiQueryMaxJitter + time.Millisecond)
		synctest.Wait()
		close(release)
		require.NoError(t, <-errs)
		require.NoError(t, <-errs)
		require.Equal(t, 1, probe.fetches)
		require.Equal(t, [][2]time.Time{first}, probe.observed)
		require.Equal(t, &limited, probe.account.RateLimitedAt)
		require.Equal(t, &reset, probe.account.RateLimitResetAt)
	})
}
