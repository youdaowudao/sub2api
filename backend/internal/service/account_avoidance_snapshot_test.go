//go:build unit && !red_old

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func avoidanceFixture() (*OpenAIGatewayService, *RateLimitService, []Account) {
	p := int64(17)
	a := []Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, ProxyID: &p, Status: StatusActive, Schedulable: true, Concurrency: 2}}
	limits := NewRateLimitService(&rateLimitClearRepoStub{getByIDAccount: &a[0]}, nil, &config.Config{}, nil, nil)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	limits.SetAccountRuntimeBlocker(svc)
	return svc, limits, a
}

func TestAccountAvoidanceSnapshotReadOnly(t *testing.T) {
	svc, limits, page := avoidanceFixture()
	at := time.Now().UTC()
	model := svc.getOpenAIAccountModelTransientState()
	proxy := svc.getOpenAIProxyStreamCircuit()
	get := func(t time.Time) *AccountAvoidanceSummary {
		return BuildAccountAvoidanceSnapshot(page, limits, t).ByAccount[1]
	}
	require.Nil(t, get(at))
	model.recordFailure(1, " M ", at)
	r := get(at)
	require.Equal(t, "single", r.Items[0].State)
	require.Equal(t, "m", r.Items[0].Model)
	model.recordFailure(1, "m", at)
	require.Equal(t, at.Add(10*time.Second), get(at).NextChangeAt)
	require.Equal(t, "observe", get(at.Add(10 * time.Second)).Items[0].State)
	model.recordFailure(1, "m", at)
	require.Equal(t, at.Add(45*time.Second), get(at).NextChangeAt)
	require.Nil(t, get(at.Add(31*time.Minute)))
	require.Equal(t, 1, model.size())
	for _, key := range []openAIProxyStreamCircuitKey{{1, 17}, {1, 18}, {2, 17}} {
		proxy.recordFailure(key, at.Add(-5*time.Second))
		proxy.recordFailure(key, at)
	}
	originalModels := maps.Clone(model.entries)
	originalProxies := maps.Clone(proxy.entries)
	r = get(at.Add(time.Minute))
	require.Equal(t, 1, *r.ActiveCount)
	require.Equal(t, 1, *r.ObserveCount)
	require.EqualValues(t, 17, r.Items[0].ProxyID)
	require.Equal(t, at.Add(10*time.Minute), r.NextChangeAt)
	require.Equal(t, 0, *get(at.Add(10 * time.Minute)).ActiveCount)
	require.Equal(t, originalModels, model.entries)
	require.Equal(t, originalProxies, proxy.entries)
	page[0].ProxyID = nil
	require.Equal(t, 1, get(at).TotalCount)
	id := int64(17)
	page[0].ProxyID = &id
	proxy.settings.disabled = true
	require.Equal(t, 1, get(at).TotalCount)
	proxy.settings.disabled = false
	page[0].Type = AccountTypeOAuth
	require.Nil(t, get(at))
	page[0].Type = AccountTypeAPIKey
	_, err := limits.RecoverAccountAfterSuccessfulTest(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, r, get(at.Add(time.Minute)))
	_, err = limits.RecoverAccountState(context.Background(), 1, AccountRecoveryOptions{})
	require.NoError(t, err)
	require.Equal(t, r, get(at.Add(time.Minute)))
	svc.ReportOpenAIAccountScheduleResult(&page[0], "m", true, nil)
	require.Equal(t, 1, get(at).TotalCount)
	svc.clearOpenAIProxyStreamDisconnect(&page[0])
	require.Nil(t, get(at))
}

func TestAccountAvoidanceWhitelistQualification(t *testing.T) {
	now := time.Now()
	_, a := whitelistHydrationAccounts(PlatformOpenAI, "flash")
	check := func(expected bool) {
		t.Helper()
		require.Equal(t, expected, a.IsScheduledWhitelistPaused("flash"))
		s := BuildAccountAvoidanceSnapshot([]Account{*a}, nil, now)
		require.Equal(t, expected, s.ByAccount[1] != nil)
		if expected {
			require.Equal(t, 1, s.ByAccount[1].WhitelistCount)
		}
		require.Equal(t, a.Platform != PlatformOpenAI, s.Available)
	}
	check(true)
	until := now.Add(time.Minute)
	a.RateLimitResetAt = &until
	saved := a.Extra
	a.Extra = nil
	check(false)
	require.Equal(t, until, *a.RateLimitResetAt)
	a.Extra = saved
	a.Extra["openai_passthrough"] = true
	check(false)
	a.Extra["openai_passthrough_model_filter"] = true
	check(true)
	_, a = whitelistHydrationAccounts(PlatformGemini, "flash")
	check(true)
	cfg := map[string]any{"enabled": true, "targets": []any{"B"}, "revision": "v1"}
	a.Credentials[GeminiModelFallbacksKey] = map[string]any{"flash": cfg}
	check(false)
	cfg["enabled"] = false
	check(true)
	a.Extra[ScheduledWhitelistExtraKey] = a.ScheduledWhitelistState()
	check(true)
	delete(a.Credentials, "model_mapping")
	check(false)
}

func TestAccountAvoidanceLimits(t *testing.T) {
	svc, limits, page := avoidanceFixture()
	at := time.Now().UTC()
	state := svc.getOpenAIAccountModelTransientState()
	for i := 0; i < 1000; i++ {
		a := page[0]
		a.ID = int64(i + 1)
		if i > 0 {
			page = append(page, a)
		}
		for _, model := range []string{"a", "b"} {
			state.recordFailure(a.ID, model, at)
			state.recordFailure(a.ID, model, at)
		}
	}
	s := BuildAccountAvoidanceSnapshot(page, limits, at)
	require.Len(t, s.ByAccount, 1000)
	for _, r := range s.ByAccount {
		require.Equal(t, 2, r.TotalCount)
		require.Len(t, r.Items, 1)
		require.Equal(t, "a", r.Items[0].Model)
	}
	for i := 0; i < 10; i++ {
		m := fmt.Sprint("c", i)
		state.recordFailure(1, m, at)
		state.recordFailure(1, m, at)
	}
	state.recordFailure(1, "z", at.Add(-8*time.Second))
	state.recordFailure(1, "z", at.Add(-8*time.Second))
	long := strings.Repeat("界", 200)
	page[0].Credentials = map[string]any{"model_mapping": map[string]any{long: long}}
	page[0].Extra = map[string]any{ScheduledWhitelistExtraKey: map[string]any{"paused": map[string]any{long: true}}}
	get := func() *AccountAvoidanceSummary {
		return BuildAccountAvoidanceSnapshot(page[:1], limits, at).ByAccount[1]
	}
	r := get()
	require.Len(t, r.Items, 10)
	require.Equal(t, 14, r.TotalCount)
	require.True(t, utf8.ValidString(r.Items[0].Model))
	require.LessOrEqual(t, len(r.Items[0].Model), 512)
	require.True(t, strings.HasSuffix(r.Items[0].Model, "…"))
	require.Equal(t, at.Add(2*time.Second), r.NextChangeAt)
	require.Equal(t, r, get())
}

func TestAccountAvoidanceSnapshotConcurrent(t *testing.T) {
	svc, limits, page := avoidanceFixture()
	model := svc.getOpenAIAccountModelTransientState()
	proxy := svc.getOpenAIProxyStreamCircuit()
	k := openAIProxyStreamCircuitKey{1, 17}
	at := time.Now()
	start, done := make(chan struct{}), make(chan struct{})
	go func() {
		var group sync.WaitGroup
		for _, work := range []func(){
			func() { model.recordFailure(1, "m", at); proxy.recordFailure(k, at) },
			func() { model.recordSuccess(1, "m"); proxy.recordSuccess(k) },
			func() { model.isBlocked(1, "m", at); proxy.isBlocked(k, at) },
			func() { _ = BuildAccountAvoidanceSnapshot(page, limits, at) },
		} {
			group.Add(1)
			go func() {
				defer group.Done()
				<-start
				for range 128 {
					work()
				}
			}()
		}
		close(start)
		group.Wait()
		model.recordSuccess(1, "m")
		proxy.recordSuccess(k)
		model.recordFailure(1, "m", at)
		model.recordFailure(1, "m", at)
		proxy.recordFailure(k, at.Add(-5*time.Second))
		proxy.recordFailure(k, at)
		close(done)
	}()
	select {
	case <-done:
		r := BuildAccountAvoidanceSnapshot(page, limits, at).ByAccount[1]
		require.Equal(t, 2, *r.ActiveCount)
		_, err := json.Marshal(r)
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent avoidance sampling did not complete")
	}
}
