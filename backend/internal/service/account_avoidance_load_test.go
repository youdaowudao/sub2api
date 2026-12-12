//go:build unit && !red_old

package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const avoidanceTarget = "gpt-5.6-sol"

// Deterministic inputs: the winner has no matching restriction. Account 2
// is blocked only on the target model, account 3 only on the current proxy.
func avoidanceLoad(t *testing.T, n int, shape string, advanced bool) (*OpenAIGatewayService, []Account) {
	t.Helper()
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	t.Cleanup(resetOpenAIAdvancedSchedulerSettingCacheForTest)
	svc, limits, seed := avoidanceFixture()
	repo := &openAIAdvancedSchedulerSettingRepoStub{values: map[string]string{openAIAdvancedSchedulerSettingKey: strconv.FormatBool(advanced)}}
	limits.settingService = NewSettingService(repo, svc.cfg)
	svc.rateLimitService = limits
	svc.concurrencyService = NewConcurrencyService(schedulerTestConcurrencyCache{})
	page := make([]Account, n)
	for i := range page {
		page[i] = seed[0]
		page[i].ID = int64(i + 1)
	}
	page[0].Priority = 5
	models, proxies := svc.getOpenAIAccountModelTransientState(), svc.getOpenAIProxyStreamCircuit()
	candidates := 1
	if shape != "empty" {
		candidates = 3
		now := time.Now()
		modelEntry := openAIAccountModelTransientEntry{failureStreak: 3, lastFailure: now, blockUntil: now.Add(45 * time.Second), lastTouched: now}
		proxyEntry := openAIProxyStreamCircuitEntry{failureCount: 2, lastFailureAt: now, blockedUntil: now.Add(10 * time.Minute), lastTouched: now}
		models.entries[openAIAccountModelKey{2, avoidanceTarget}] = modelEntry
		proxies.entries[openAIProxyStreamCircuitKey{3, 17}] = proxyEntry
		if shape != "sparse" {
			prefix := "other-"
			if shape == "long" {
				prefix = strings.Repeat("a", 500)
			}
			for i := 1; i < 4096; i++ {
				id := int64(i%n + 1)
				models.entries[openAIAccountModelKey{id, prefix + strconv.Itoa(i)}] = modelEntry
				key := openAIProxyStreamCircuitKey{int64(i), 17}
				if i <= 3 {
					key.proxyID = 18
				}
				proxies.entries[key] = proxyEntry
			}
		}
		require.True(t, models.isBlocked(2, avoidanceTarget, now))
		require.True(t, proxies.isBlocked(openAIProxyStreamCircuitKey{3, 17}, now))
	}
	svc.accountRepo = schedulerTestOpenAIAccountRepo{accounts: page[:candidates]}
	require.Equal(t, advanced, svc.isOpenAIAdvancedSchedulerEnabled(context.Background()))
	return svc, page
}

func avoidancePercentile(d []time.Duration, p int) time.Duration {
	slices.Sort(d)
	return d[(len(d)*p+99)/100-1]
}

func measureAvoidancePage(t *testing.T, svc *OpenAIGatewayService, page []Account) {
	ids := map[int64]struct{}{}
	var keys []openAIProxyStreamCircuitKey
	for i := range page {
		ids[page[i].ID] = struct{}{}
		keys = append(keys, openAIProxyStreamCircuitKey{page[i].ID, 17})
	}
	models, proxies := svc.getOpenAIAccountModelTransientState(), svc.getOpenAIProxyStreamCircuit()
	ms := make([]avoidanceSample, 0, 4096)
	ps := make([]avoidanceProxySample, 0, len(keys))
	var m, p, all []time.Duration
	var before, after runtime.MemStats
	var body []byte
	now := time.Now()
	runtime.ReadMemStats(&before)
	for range 30 {
		// Enclose the whole critical section including lock/unlock. No hooks inside the lock.
		start := time.Now()
		models.copyAvoidanceInto(ids, ms)
		m = append(m, time.Since(start))
		start = time.Now()
		proxies.copyAvoidanceInto(keys, ps)
		p = append(p, time.Since(start))
		start = time.Now()
		snapshot := BuildAccountAvoidanceSnapshot(page, svc.rateLimitService, now)
		stable := *snapshot
		stable.CollectedAt = time.Time{}
		content, err := json.Marshal(stable)
		require.NoError(t, err)
		_ = sha256.Sum256(content)
		all = append(all, time.Since(start))
		body, err = json.Marshal(snapshot)
		require.NoError(t, err)
	}
	runtime.ReadMemStats(&after)
	lockLimit, totalLimit := 2*time.Millisecond, 10*time.Millisecond
	if len(page) > 100 {
		lockLimit, totalLimit = 5*time.Millisecond, 50*time.Millisecond
	}
	t.Logf("30 samples: model=%s proxy=%s snapshot+hash=%s p95; allocated incl response=%d B/op, response delta=%d B", avoidancePercentile(m, 95), avoidancePercentile(p, 95), avoidancePercentile(all, 95), (after.TotalAlloc-before.TotalAlloc)/30, len(body)+len(`,"avoidance_snapshot":`))
	for _, v := range [][]time.Duration{m, p} {
		require.LessOrEqual(t, avoidancePercentile(v, 95), lockLimit)
	}
	require.LessOrEqual(t, avoidancePercentile(all, 95), totalLimit)
}

func measureAvoidanceSelection(t *testing.T, svc *OpenAIGatewayService, page []Account) {
	pick := func() time.Duration {
		start := time.Now()
		result, _, err := svc.SelectAccountWithScheduler(context.Background(), nil, "", "", avoidanceTarget, nil, OpenAIUpstreamTransportAny, false)
		elapsed := time.Since(start)
		if err != nil || result == nil || result.Account == nil || result.Account.ID != 1 {
			t.Fatalf("winner changed: %+v, err=%v", result, err)
		}
		if result.ReleaseFunc != nil {
			result.ReleaseFunc()
		}
		return elapsed
	}
	for range 8 {
		pick()
	}
	var durations [3][]time.Duration
	var reads, overlaps [3]int
	type interval struct {
		first, last time.Time
		samples     int
	}
	for batch := 0; batch < 30; batch++ {
		for step := range 3 {
			index := (step + batch) % 3
			readers := []int{0, 1, 3}[index]
			stop, started := make(chan struct{}), make(chan struct{}, readers)
			done := make(chan interval, readers)
			var once sync.Once
			cancel := func() { once.Do(func() { close(stop) }) }
			defer cancel()
			for range readers {
				rows := slices.Clone(page)
				go func() {
					run := interval{}
					for {
						select {
						case <-stop:
							done <- run
							return
						default:
						}
						if run.samples == 0 {
							run.first = time.Now()
							started <- struct{}{}
						}
						data, err := json.Marshal(BuildAccountAvoidanceSnapshot(rows, svc.rateLimitService, time.Now()))
						if err != nil || len(data) == 0 {
							done <- interval{}
							return
						}
						run.samples++
						run.last = time.Now()
					}
				}()
			}
			for range readers {
				<-started
			}
			firstPick := time.Now()
			for range 34 {
				durations[index] = append(durations[index], pick())
			}
			lastPick := time.Now()
			cancel()
			for range readers {
				run := <-done
				require.Positive(t, run.samples)
				require.True(t, run.first.Before(lastPick) && run.last.After(firstPick), "reader did not overlap selection")
				overlaps[index]++
				reads[index] += run.samples
			}
		}
	}
	for j, n := range []int{0, 1, 3} {
		for k, p := range []int{95, 99} {
			bound := []time.Duration{2, 5}[k] * time.Millisecond
			if len(page) > 100 {
				bound = []time.Duration{5, 10}[k] * time.Millisecond
			}
			elapsed := avoidancePercentile(durations[j], p)
			diff := elapsed - avoidancePercentile(durations[0], p)
			t.Logf("readers=%d snapshots=%d overlappingReaders=%d batches=30 winner=1 picks=%d p%d=%s delta=%s", n, reads[j], overlaps[j], len(durations[j]), p, elapsed, diff)
			require.LessOrEqual(t, diff, bound)
		}
	}
}

func TestAccountAvoidanceLoad(t *testing.T) {
	t.Logf("fixed fixture, %s/%s %s procs=%d", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.GOMAXPROCS(0))
	for _, n := range []int{20, 100, 1000} {
		for _, shape := range []string{"empty", "sparse", "full", "long"} {
			for _, advanced := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/%s/advanced=%t", n, shape, advanced), func(t *testing.T) {
					svc, page := avoidanceLoad(t, n, shape, advanced)
					if !advanced {
						measureAvoidancePage(t, svc, page)
					}
					measureAvoidanceSelection(t, svc, page)
				})
			}
		}
	}
}
