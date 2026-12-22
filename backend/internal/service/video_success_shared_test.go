//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type sharedVideoResultsFixture struct {
	mu      sync.Mutex
	data    map[string]map[string]string
	readErr error
}

func (c *sharedVideoResultsFixture) ReadVideoSuccessResults(_ context.Context, revision string) (map[string]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readErr != nil {
		return nil, c.readErr
	}
	out := make(map[string]string)
	for k, v := range c.data[revision] {
		out[k] = v
	}
	return out, nil
}
func (c *sharedVideoResultsFixture) WriteVideoSuccessResult(_ context.Context, revision, field, value string, _ time.Duration, onlyIfAbsent bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data == nil {
		c.data = make(map[string]map[string]string)
	}
	if c.data[revision] == nil {
		c.data[revision] = make(map[string]string)
	}
	if _, ok := c.data[revision][field]; ok && onlyIfAbsent {
		return nil
	}
	c.data[revision][field] = value
	return nil
}

func newSharedVideoWorkers(t *testing.T) (*SettingService, *SettingService, *sharedVideoResultsFixture) {
	t.Helper()
	t.Setenv("SUB2API_WORKER", "1")
	repo := &sharedVideoSettingsFixture{}
	cache := &sharedVideoResultsFixture{}
	leader := &fakeLeaderLockCache{}
	create := func() *SettingService {
		cfg := &config.Config{}
		cfg.Totp.EncryptionKeyConfigured = true
		s := NewSettingService(repo, cfg)
		s.videoSuccess.cache = cache
		s.videoSuccess.leaderLock = leader
		s.videoSuccess.encryptor = &videoStatsFixtureCipher{}
		return s
	}
	return create(), create(), cache
}

func TestSupervisedVideoSuccessSharedResultsAndLateConfiguration(t *testing.T) {
	ctx := context.Background()
	blue, green, cache := newSharedVideoWorkers(t)
	input := VideoSuccessSource{Enabled: true, ShowCounts: true, Sites: []VideoStatsSiteInput{{Host: "stats.example.test", Metric: "output", Secret: "synthetic-read-key"}}}
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, input))
	calls := 0
	changeDuringFetch := false
	transport := videoPricingFixtureTransport{do: func(r *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
		calls++
		require.Equal(t, "Bearer synthetic-read-key", r.Header.Get("Authorization"))
		if changeDuringFetch {
			require.NoError(t, green.SaveVideoSuccessSource(ctx, VideoSuccessSource{Sites: []VideoStatsSiteInput{{Host: "new.example.test", Metric: "success"}}}))
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"models":[{"model_name":"video","request_count":10,"success_count":8}]}}`))}, nil
	}}
	blueGateway := &OpenAIGatewayService{settingService: blue, httpUpstream: transport}
	greenGateway := &OpenAIGatewayService{settingService: green, httpUpstream: transport}
	require.NoError(t, blueGateway.refreshVideoSuccessSite(ctx, "stats.example.test"))
	view, err := green.GetVideoSuccessSource(ctx)
	require.NoError(t, err)
	require.True(t, view.ShowCounts)
	require.Equal(t, "success", view.Sites[0].LastResult)
	state := greenGateway.readVideoSuccessCatalogSnapshot(ctx)
	require.Equal(t, 8, *state.sites["stats.example.test"].models["video"].Successes)
	require.Equal(t, 1, calls)
	// A visibility-only change preserves the previous matching source result
	// under the new non-sensitive revision without another external request.
	input.ShowCounts = false
	input.Sites[0].Secret = ""
	require.NoError(t, green.SaveVideoSuccessSource(ctx, input))
	view, err = blue.GetVideoSuccessSource(ctx)
	require.NoError(t, err)
	require.False(t, view.ShowCounts)
	require.Equal(t, "success", view.Sites[0].LastResult)
	require.Equal(t, 1, calls)
	for _, fields := range cache.data {
		for _, value := range fields {
			require.NotContains(t, value, "synthetic-read-key")
			require.NotContains(t, value, "fixture-ciphertext")
		}
	}
	beforeSchedule := blue.readVideoSuccessConfig(ctx)
	configSnapshot := beforeSchedule.config
	windowEnd := nextVideoStatsWindow(time.Now())
	slotAt := windowEnd.Add(-time.Hour)
	require.NoError(t, blueGateway.refreshBuiltinVideoStats(ctx, configSnapshot, 0, windowEnd, slotAt))
	require.ErrorIs(t, greenGateway.refreshBuiltinVideoStats(ctx, configSnapshot, 0, windowEnd, slotAt), errVideoSuccessSlotClaimed)
	require.Equal(t, 2, calls, "only one worker collects the same scheduled site interval")
	// A visibility-only save changes the result revision but cannot open a
	// second collection for the same source and scheduled slot.
	input.ShowCounts = true
	require.NoError(t, green.SaveVideoSuccessSource(ctx, input))
	changed := green.readVideoSuccessConfig(ctx)
	require.True(t, changed.revision.After(beforeSchedule.revision))
	require.True(t, sameVideoSuccessSchedule(configSnapshot, changed.config))
	require.ErrorIs(t, greenGateway.refreshBuiltinVideoStats(ctx, configSnapshot, 0, windowEnd, slotAt), errVideoSuccessSlotClaimed)
	require.Equal(t, 2, calls)
	changeDuringFetch = true
	require.ErrorIs(t, blueGateway.refreshVideoSuccessSite(ctx, "stats.example.test"), errVideoSuccessChanged)
	view, err = blue.GetVideoSuccessSource(ctx)
	require.NoError(t, err)
	require.False(t, view.Enabled)
	require.False(t, view.ShowCounts)
	require.Equal(t, "new.example.test", view.Sites[0].Host)
	require.Empty(t, view.Sites[0].LastResult)
	require.Empty(t, blueGateway.readVideoSuccessCatalogSnapshot(ctx).sites)
}

func TestSupervisedLegacyVideoScheduleUsesActualSharedSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		blue, green, _ := newSharedVideoWorkers(t)
		boundary := time.Now().Truncate(videoSuccessInterval).Add(videoSuccessInterval)
		time.Sleep(time.Until(boundary) - time.Second)
		require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: "https://stats.example.test/feed", Enabled: true}))
		var calls atomic.Int32
		started, resume := make(chan struct{}), make(chan struct{})
		transport := func(manual bool) videoPricingFixtureTransport {
			return videoPricingFixtureTransport{do: func(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				calls.Add(1)
				if manual {
					close(started)
					<-resume
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"synthetic-legacy-supply":[{"scope":"model","kind":"output","real_only":true}]}`))}, nil
			}}
		}
		a := &OpenAIGatewayService{settingService: blue, httpUpstream: transport(false)}
		b := &OpenAIGatewayService{settingService: green, httpUpstream: transport(true)}
		manual := make(chan error, 1)
		go func() { manual <- b.refreshVideoSuccess(ctx, false) }()
		<-started
		go a.runVideoSuccessUpdates(ctx)
		synctest.Wait()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 1, calls.Load())
		close(resume)
		require.NoError(t, <-manual)
		time.Sleep(3 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 2, calls.Load(), "a late scheduled collection belongs to the new boundary slot")
		time.Sleep(time.Until(boundary.Add(videoSuccessInterval)) + time.Second)
		synctest.Wait()
		require.EqualValues(t, 3, calls.Load(), "the next collection retains the shared three-hour cadence")
		cancel()
		synctest.Wait()
	})
}

func TestSupervisedLegacyVideoStatsRefreshMarkerAndAbsoluteSchedule(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		blue, green, cache := newSharedVideoWorkers(t)
		require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{URL: "https://stats.example.test/feed", Enabled: true}))
		blueCalls, greenCalls := 0, 0
		fail := false
		transport := func(calls *int) videoPricingFixtureTransport {
			return videoPricingFixtureTransport{do: func(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				(*calls)++
				if fail {
					return &http.Response{StatusCode: 502, Body: io.NopCloser(strings.NewReader("error"))}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"synthetic-legacy-supply":[{"scope":"model","kind":"output","real_only":true}]}`))}, nil
			}}
		}
		blueGateway := &OpenAIGatewayService{settingService: blue, httpUpstream: transport(&blueCalls)}
		greenGateway := &OpenAIGatewayService{settingService: green, httpUpstream: transport(&greenCalls)}
		require.NoError(t, blueGateway.refreshVideoSuccess(ctx, false))
		require.Contains(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed, "synthetic-legacy-supply")
		require.Contains(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed, "synthetic-legacy-supply")
		require.Equal(t, 1, greenCalls)
		cache.readErr = errors.New("synthetic Redis error")
		require.Empty(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed)
		cache.readErr = nil
		require.Contains(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed, "synthetic-legacy-supply")
		revision := videoSuccessRevisionKey(blue.readVideoSuccessConfig(ctx).revision)
		marker := cache.data[revision]["feed_refresh"]
		delete(cache.data[revision], "feed_refresh")
		require.Empty(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed)
		cache.data[revision]["feed_refresh"] = marker
		require.Contains(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed, "synthetic-legacy-supply")
		require.Equal(t, 1, greenCalls, "a confirmed existing marker reuses the already-fetched local result")
		for _, fields := range cache.data {
			for _, value := range fields {
				require.NotContains(t, value, "synthetic-legacy-supply")
			}
		}
		fail = true
		require.Error(t, blueGateway.refreshVideoSuccess(ctx, false))
		require.Empty(t, greenGateway.readVideoSuccessCatalogSnapshot(ctx).feed)
		require.Equal(t, 1, greenCalls)
		fail = false
		go blueGateway.runVideoSuccessUpdates(ctx)
		synctest.Wait()
		before := blueCalls
		time.Sleep(videoSuccessInterval + time.Minute)
		synctest.Wait()
		require.Equal(t, before+1, blueCalls, "minute configuration polls cannot postpone the three-hour refresh")
		require.NoError(t, green.SaveVideoSuccessSource(ctx, VideoSuccessSource{}))
		time.Sleep(videoSuccessInterval + time.Minute)
		synctest.Wait()
		require.Equal(t, before+1, blueCalls, "peer disable suppresses the next scheduled request")
		cancel()
		synctest.Wait()
	})
}

func TestSupervisedVideoSuccessUnconfirmedAutomaticResultsAreHidden(t *testing.T) {
	ctx := context.Background()
	blue, green, cache := newSharedVideoWorkers(t)
	require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{Sites: []VideoStatsSiteInput{{Host: "stats.example.test", Metric: "success"}}, ShowCounts: true}))
	fail := false
	httpFixture := videoPricingFixtureTransport{do: func(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
		if fail {
			return &http.Response{StatusCode: 502, Body: io.NopCloser(strings.NewReader("fixture failure"))}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"models":[{"model_name":"video","success_rate":90}]}}`))}, nil
	}}
	a := &OpenAIGatewayService{settingService: blue, httpUpstream: httpFixture}
	b := &OpenAIGatewayService{settingService: green, httpUpstream: httpFixture}
	require.NoError(t, a.refreshVideoSuccessSite(ctx, "stats.example.test"))
	require.NotEmpty(t, a.readVideoSuccessCatalogSnapshot(ctx).sites)
	require.NotEmpty(t, b.readVideoSuccessCatalogSnapshot(ctx).sites)
	cache.readErr = errors.New("synthetic Redis error")
	state := a.readVideoSuccessCatalogSnapshot(ctx)
	require.Empty(t, state.sites)
	require.True(t, state.config.ShowCounts)
	require.False(t, state.unavailable)
	manual := &VideoSuccessManual{Supply: "fixture-supply", Manual: []VideoSuccessRecord{{Scope: "model", Kind: "output"}}}
	feed, fallback := state.records("fixture-supply", manual)
	require.Empty(t, feed)
	require.Equal(t, manual.Manual, fallback)
	cache.readErr = nil
	require.NotEmpty(t, a.readVideoSuccessCatalogSnapshot(ctx).sites)
	rev := videoSuccessRevisionKey(blue.readVideoSuccessConfig(ctx).revision)
	old := cache.data[rev][videoSuccessSiteField(0)]
	delete(cache.data[rev], videoSuccessSiteField(0))
	require.Empty(t, a.readVideoSuccessCatalogSnapshot(ctx).sites, "missing field cannot authorize the local old automatic result")
	cache.data[rev][videoSuccessSiteField(0)] = old
	require.NotEmpty(t, a.readVideoSuccessCatalogSnapshot(ctx).sites)
	fail = true
	require.NoError(t, b.refreshVideoSuccessSite(ctx, "stats.example.test"))
	failed := a.readVideoSuccessCatalogSnapshot(ctx).sites["stats.example.test"]
	require.Equal(t, "http", failed.reason)
	require.Empty(t, failed.models)
}

func TestSupervisedBuiltinVideoScheduleKeepsSlotThroughManualAndReadFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		blue, green, _ := newSharedVideoWorkers(t)
		require.NoError(t, blue.SaveVideoSuccessSource(ctx, VideoSuccessSource{Enabled: true, DailyRuns: 3, Sites: []VideoStatsSiteInput{{Host: "stats.example.test", Metric: "success"}}}))
		configSnapshot := blue.readVideoSuccessConfig(ctx).config
		due, _ := nextVideoStatsTime(time.Now(), nextVideoStatsWindow(time.Now()), configSnapshot)
		var calls atomic.Int32
		var holdManual atomic.Bool
		holdManual.Store(true)
		started, resume := make(chan struct{}), make(chan struct{})
		transport := func(manualWorker bool) videoPricingFixtureTransport {
			return videoPricingFixtureTransport{do: func(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
				calls.Add(1)
				if manualWorker && holdManual.CompareAndSwap(true, false) {
					close(started)
					<-resume
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"success":true,"data":{"models":[{"model_name":"video","success_rate":90}]}}`))}, nil
			}}
		}
		a := &OpenAIGatewayService{settingService: blue, httpUpstream: transport(false)}
		b := &OpenAIGatewayService{settingService: green, httpUpstream: transport(true)}
		go a.runVideoSuccessUpdates(ctx)
		go b.runVideoSuccessUpdates(ctx)
		synctest.Wait()
		time.Sleep(time.Until(due) - time.Second)
		manual := make(chan error, 1)
		go func() { manual <- b.refreshVideoSuccessSite(ctx, "stats.example.test") }()
		<-started
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 1, calls.Load(), "scheduled collection waits while peer manual request holds the lock")
		close(resume)
		require.NoError(t, <-manual)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 2, calls.Load(), "the pending slot is collected once, not dropped or duplicated")
		second := due.Add(configSnapshot.period())
		time.Sleep(time.Until(second) + time.Second)
		synctest.Wait()
		require.EqualValues(t, 3, calls.Load(), "a delayed prior slot cannot block the next fixed slot")
		third := second.Add(configSnapshot.period())
		time.Sleep(time.Until(third) - time.Second)
		repo := blue.settingRepo.(*sharedVideoSettingsFixture)
		repo.mu.Lock()
		repo.readErr = errors.New("synthetic setting read failure")
		repo.mu.Unlock()
		time.Sleep(3 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 3, calls.Load())
		repo.mu.Lock()
		repo.readErr = nil
		repo.mu.Unlock()
		time.Sleep(7 * time.Second)
		synctest.Wait()
		require.EqualValues(t, 4, calls.Load(), "a temporary configuration failure is not a confirmed disable or a new schedule")
		cancel()
		synctest.Wait()
	})
}
