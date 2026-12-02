package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewAPIPublicGroupProbeIsAnonymousAndReadOnly(t *testing.T) {
	rate := 0.7
	account := &Account{
		ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, RateMultiplier: &rate, Name: "local-name",
		Credentials: map[string]any{"api_key": "synthetic-key", "base_url": "https://relay.example/tenant/v1", "header_override_enabled": true, "header_overrides": map[string]any{"Authorization": "secret", "Cookie": "secret"}},
		Extra:       map[string]any{UpstreamBillingNewAPIGroupExtraKey: "fixed", UpstreamBillingProbeEnabledExtraKey: true, UpstreamBillingRateSyncEnabledExtraKey: true, UpstreamBillingGroupSyncEnabledExtraKey: true},
	}
	repo := &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{42: account}}
	upstream := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"fixed":{"ratio":0,"description":"not stored"},"other":{"ratio":99}}}`))}}
	svc := newUpstreamBillingProbeTestService(repo, upstream, &upstreamBillingProbeSettingRepo{})
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	result, err := svc.ProbeAccountResult(context.Background(), 42)
	require.NoError(t, err)
	require.Equal(t, "fixed", *result.UpstreamNewAPIGroup)
	require.Equal(t, UpstreamBillingProbeStatusOK, result.Snapshot.Status)
	require.Equal(t, 0.0, result.Snapshot.Data["group_rate_multiplier"])
	require.Equal(t, newAPIPublicBillingScope, result.Snapshot.Data["billing_scope"])
	require.NotContains(t, result.Snapshot.Data, "effective_rate_multiplier")
	require.NotContains(t, result.Snapshot.Data, "description")
	require.Nil(t, result.Snapshot.SyncedRateMultiplier)
	require.Equal(t, 0.7, *account.RateMultiplier)
	require.Equal(t, "local-name", account.Name)
	require.Equal(t, "https://relay.example/tenant/api/user/groups", upstream.lastReq.URL.String())
	require.Empty(t, upstream.lastReq.Header.Get("Authorization"))
	require.Empty(t, upstream.lastReq.Header.Get("Cookie"))
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream.lastReq.Context()))
	require.Equal(t, now.Add(24*time.Hour), *result.Snapshot.FreshUntil)
	account.Extra[UpstreamBillingNewAPIGroupExtraKey] = ""
	upstream.lastReq = nil
	result, err = svc.ProbeAccountResult(context.Background(), 42)
	require.NoError(t, err)
	require.NotEmpty(t, result.Error)
	require.NotNil(t, result.UpstreamNewAPIGroup)
	require.Empty(t, *result.UpstreamNewAPIGroup)
	require.Nil(t, result.Snapshot)
	require.Nil(t, upstream.lastReq)
	_, err = svc.PreviewGroup(context.Background(), account)
	require.ErrorIs(t, err, ErrNewAPISyncUnsupported)
	require.Nil(t, upstream.lastReq)
}

func TestNewAPIPublicGroupResponseRequiresExactNumericRatio(t *testing.T) {
	for _, body := range []string{
		`{"success":false,"data":{"fixed":{"ratio":1}}}`,
		`{"success":true,"data":{"FIXED":{"ratio":1}}}`,
		`{"success":true,"data":{"fixed":{"ratio":"1"}}}`,
		`{"success":true,"data":{"fixed":{"ratio":null}}}`,
		`{"success":true,"data":{"fixed":{"ratio":-1}}}`,
		`{"success":true,"data":{"fixed":{"ratio":1e999}}}`,
		`{"success":true,"data":{"fixed":{"ratio":1},"fixed":{"ratio":2}}}`,
		`{"success":true,"data":{"fixed":{"ratio":1,"ratio":2}}}`,
	} {
		_, err := parseNewAPIPublicGroup([]byte(body), "fixed", time.Now())
		require.Error(t, err, body)
	}
	for _, base := range []string{"https://user@relay.example/v1", "https://relay.example/v1?x=y", "https://relay.example/v1#frag", "ftp://relay.example"} {
		_, err := newAPIPublicGroupURL(base)
		require.Error(t, err)
	}
	for _, raw := range []string{`null`, `1`, `""`, `"auto"`, `"  "`, `"a\u0000b"`} {
		_, err := ParseOptionalUpstreamNewAPIGroup([]byte(raw))
		require.Error(t, err)
	}
}

type newAPIGroupRepo struct {
	*upstreamBillingProbeAccountRepo
	writes int
}

func (r *newAPIGroupRepo) UpdateUpstreamNewAPIGroup(_ context.Context, account *Account, group string) error {
	r.writes++
	r.accounts[account.ID].Extra[UpstreamBillingNewAPIGroupExtraKey] = group
	return nil
}

func TestNewAPIGroupRegistrationValidatesIdentityBeforeIdempotency(t *testing.T) {
	account := &Account{ID: 8, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, Credentials: map[string]any{"api_key": " key ", "base_url": "https://relay.example/v1"}, Extra: map[string]any{}}
	repo := &newAPIGroupRepo{upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{accounts: map[int64]*Account{8: account}}}
	svc := newUpstreamBillingProbeTestService(repo, &httpUpstreamRecorder{}, &upstreamBillingProbeSettingRepo{})
	group, old, base, hash := "fixed", "", "https://relay.example/v1", fmt.Sprintf("%x", sha256.Sum256([]byte("key")))
	req := NewAPIGroupUpdate{Group: &group, ExpectedGroup: &old, ExpectedBaseURL: &base, ExpectedAPIKeySHA256: &hash}
	result, err := svc.UpdateNewAPIGroup(context.Background(), 8, req)
	require.NoError(t, err)
	require.True(t, result.Changed)
	require.Equal(t, 1, repo.writes)
	result, err = svc.UpdateNewAPIGroup(context.Background(), 8, req)
	require.NoError(t, err)
	require.False(t, result.Changed)
	require.Equal(t, 1, repo.writes)
	group = "renamed"
	_, err = svc.UpdateNewAPIGroup(context.Background(), 8, req)
	require.ErrorIs(t, err, ErrNewAPIGroupIdentityChanged)
	old = "fixed"
	result, err = svc.UpdateNewAPIGroup(context.Background(), 8, req)
	require.NoError(t, err)
	require.True(t, result.Changed)
	require.Equal(t, 2, repo.writes)
	base = "https://wrong.example"
	_, err = svc.UpdateNewAPIGroup(context.Background(), 8, req)
	require.ErrorIs(t, err, ErrNewAPIGroupIdentityChanged)
	require.Equal(t, 2, repo.writes)
}

func TestNewAPIGroupCreateDefaultAndProtectedExtra(t *testing.T) {
	group := "fixed"
	input := &CreateAccountInput{OrdinaryVideoForm: true, Type: AccountTypeAPIKey, Platform: PlatformOpenAI, UpstreamNewAPIGroup: &group}
	account, err := buildAccountForCreate(input, map[string]any{UpstreamBillingNewAPIGroupExtraKey: "forged"})
	require.NoError(t, err)
	require.Equal(t, true, account.Extra[UpstreamBillingProbeEnabledExtraKey])
	require.Equal(t, "fixed", account.Extra[UpstreamBillingNewAPIGroupExtraKey])
	disabled := false
	input.ProbeEnabled = &disabled
	account, err = buildAccountForCreate(input, nil)
	require.NoError(t, err)
	require.Equal(t, false, account.Extra[UpstreamBillingProbeEnabledExtraKey])
	enabled := true
	input.GroupSyncEnabled = &enabled
	_, err = buildAccountForCreate(input, nil)
	require.ErrorIs(t, err, ErrNewAPISyncUnsupported)
}

func TestTwiceDailyScheduleUsesLocalSlotsAndPendingEligibility(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	p := upstreamProbeSchedule{fixed: true, intervalMinutes: 720, loc: loc}
	local := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, loc) }
	require.True(t, p.cutoff(local(2, 5, 59)).Equal(local(1, 18, 0)))
	require.True(t, p.cutoff(local(2, 6, 0)).Equal(local(2, 6, 0)))
	require.True(t, p.next(local(2, 6, 5), false, 0).Equal(local(2, 18, 0)))
	require.True(t, p.next(local(2, 18, 0), false, 0).Equal(local(3, 6, 0)))
	require.True(t, p.next(local(2, 6, 5), true, 0).Equal(local(3, 6, 0)))
	require.True(t, p.next(local(2, 6, 5), false, 12*time.Hour).Equal(local(3, 6, 0)))
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, CreatedAt: local(2, 5, 59), Extra: map[string]any{UpstreamBillingProbeEnabledExtraKey: true}}
	require.True(t, probeAccountDue(account, local(2, 6, 0), true))
	account.Extra[UpstreamBillingProbeExtraKey] = NewPendingUpstreamBillingProbe(local(2, 6, 5))
	require.False(t, probeAccountDue(account, local(2, 6, 0), true))
	require.True(t, probeAccountDue(account, local(2, 18, 0), true))
	account.Extra[UpstreamBillingNewAPIGroupExtraKey] = ""
	require.False(t, probeAccountDue(account, local(2, 18, 0), true))
}

func TestTwiceDailyRunnerDrainsBoundedRoundsWithoutRepeating(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	accountAt := func(id int64, created time.Time) *Account {
		return &Account{ID: id, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, CreatedAt: created, Concurrency: 1,
			Credentials: map[string]any{"api_key": "synthetic", "base_url": "https://relay.example"}, Extra: map[string]any{UpstreamBillingProbeEnabledExtraKey: true}}
	}
	accounts := map[int64]*Account{}
	for id := int64(1); id <= 25; id++ {
		accounts[id] = accountAt(id, now.Add(-time.Hour))
	}
	accounts[26] = accountAt(26, now.Add(time.Second))
	accounts[27] = accountAt(27, now.Add(-time.Hour))
	accounts[27].Extra[UpstreamBillingProbeExtraKey] = NewPendingUpstreamBillingProbe(now.Add(time.Second))
	accounts[28] = accountAt(28, now.Add(-time.Hour))
	accounts[28].Extra[UpstreamBillingNewAPIGroupExtraKey] = ""
	accounts[29] = accountAt(29, now.Add(-time.Hour))
	accounts[29].Extra[UpstreamBillingProbeExtraKey] = &UpstreamBillingProbeSnapshot{Status: UpstreamBillingProbeStatusOK, NextProbeAt: now.Add(time.Hour)}
	repo := &upstreamBillingProbeAccountRepo{accounts: accounts}
	upstream := &upstreamBillingProbeHTTPStub{}
	svc := newUpstreamBillingProbeTestService(repo, upstream, &upstreamBillingProbeSettingRepo{})
	svc.settingService.cfg.Timezone = "UTC"
	svc.now = func() time.Time { return now }
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(20), upstream.calls.Load())
	now = now.Add(time.Minute)
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(25), upstream.calls.Load())
	now = now.Add(time.Hour)
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(25), upstream.calls.Load())
	now = time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(45), upstream.calls.Load())
	now = now.Add(time.Minute)
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(53), upstream.calls.Load())
	now = now.Add(time.Minute)
	require.NoError(t, svc.RunDue(ctx))
	require.Equal(t, int64(53), upstream.calls.Load())
}
