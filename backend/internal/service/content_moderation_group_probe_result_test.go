//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type groupProbeAuditResult struct {
	allowed bool
	reason  string
}

func groupProbeAuditTestCache(t *testing.T) (*ContentModerationService, *contentModerationRuntimeSettingRepo) {
	t.Helper()
	repo := &contentModerationRuntimeSettingRepo{values: map[string]string{
		SettingKeyRiskControlEnabled:      "true",
		SettingKeyContentModerationConfig: `{"enabled":false,"mode":"off","all_groups":true}`,
	}}
	svc := runtimeCacheTestService(repo, time.Hour)
	_, err := svc.loadRuntimeSnapshot(context.Background())
	require.NoError(t, err)
	t.Cleanup(svc.waitRuntimeRefresh)
	return svc, repo
}

func expireGroupProbeAuditCache(svc *ContentModerationService) {
	expired := *svc.runtimeSnapshot.Load()
	expired.loadedAt = time.Now().Add(-2 * svc.runtimeSnapshotTTL())
	svc.runtimeSnapshot.Store(&expired)
}

func startGroupProbeAudit(svc *ContentModerationService, ctx context.Context) <-chan groupProbeAuditResult {
	done := make(chan groupProbeAuditResult, 1)
	go func() {
		allowed, reason := svc.GroupProbeAuditNotApplicable(ctx, nil, "text-model")
		done <- groupProbeAuditResult{allowed, reason}
	}()
	return done
}

func awaitGroupProbeAudit(t *testing.T, done <-chan groupProbeAuditResult) groupProbeAuditResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not finish")
		return groupProbeAuditResult{}
	}
}

func blockGroupProbeAuditRead(t *testing.T, repo *contentModerationRuntimeSettingRepo) (<-chan struct{}, func()) {
	t.Helper()
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	repo.blockNextMultiple(started, release)
	t.Cleanup(finish)
	return started, finish
}

func awaitGroupProbeAuditRead(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("settings read did not start")
	}
}

func TestGroupProbeAuditFreshAndApplicablePolicy(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	allowed, reason := svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.True(t, allowed)
	require.Empty(t, reason)
	_, calls := repo.calls()
	require.Equal(t, 1, calls, "fresh probe must reuse the warmed snapshot")

	raw := runtimeCacheTestConfig(t, "blocked")
	cfg, err := parseContentModerationConfig(raw)
	require.NoError(t, err)
	cfg.AllGroups = true
	svc.replaceRuntimeConfig(cfg, []byte(raw))
	allowed, reason = svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.False(t, allowed)
	require.Contains(t, reason, "启用了客户安全审查")
	_, calls = repo.calls()
	require.Equal(t, 1, calls, "adopt the existing configuration update without rereading")
}

func TestGroupProbeAuditColdReadHasOwnDeadline(t *testing.T) {
	repo := &contentModerationRuntimeSettingRepo{values: map[string]string{SettingKeyRiskControlEnabled: "false"}}
	svc := runtimeCacheTestService(repo, time.Hour)
	before := time.Now()
	allowed, reason := svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.True(t, allowed)
	require.Empty(t, reason)
	repo.mu.Lock()
	deadline := repo.getMultipleDeadline
	repo.mu.Unlock()
	require.False(t, deadline.IsZero())
	require.True(t, deadline.After(before))
	require.LessOrEqual(t, deadline.Sub(before), contentModerationRuntimeRefreshTimeout+time.Second)
}

func TestGroupProbeAuditSharesRefreshAndDoesNotBlockWarmCustomer(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	expireGroupProbeAuditCache(svc)
	old := svc.runtimeSnapshot.Load()
	started, finish := blockGroupProbeAuditRead(t, repo)
	leader := startGroupProbeAudit(svc, context.Background())
	awaitGroupProbeAuditRead(t, started)

	customer := make(chan *contentModerationRuntimeSnapshot, 1)
	go func() {
		snapshot, _ := svc.loadRuntimeSnapshot(context.Background())
		customer <- snapshot
	}()
	select {
	case snapshot := <-customer:
		require.Same(t, old, snapshot)
	case <-time.After(time.Second):
		t.Fatal("warm customer waited for the management refresh")
	}
	followers := make([]<-chan groupProbeAuditResult, 8)
	for i := range followers {
		followers[i] = startObservedGroupProbeAudit(t, svc)
	}
	for _, done := range followers {
		requireGroupProbeAuditPending(t, done)
	}
	finish()
	result := awaitGroupProbeAudit(t, leader)
	require.True(t, result.allowed)
	require.Empty(t, result.reason)
	for _, done := range followers {
		require.True(t, awaitGroupProbeAudit(t, done).allowed)
	}
	_, calls := repo.calls()
	require.Equal(t, 2, calls, "warmup and one shared settings query")
}

func TestGroupProbeAuditWaitsForExistingAsyncRefresh(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	expireGroupProbeAuditCache(svc)
	started, finish := blockGroupProbeAuditRead(t, repo)
	_, err := svc.loadRuntimeSnapshot(context.Background())
	require.NoError(t, err)
	awaitGroupProbeAuditRead(t, started)
	done := startObservedGroupProbeAudit(t, svc)
	requireGroupProbeAuditPending(t, done)
	finish()
	require.True(t, awaitGroupProbeAudit(t, done).allowed)
	_, calls := repo.calls()
	require.Equal(t, 2, calls)
}

func TestGroupProbeAuditConcurrentFailureSharesBackoff(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	expireGroupProbeAuditCache(svc)
	repo.mu.Lock()
	repo.values[SettingKeyContentModerationConfig] = "synthetic invalid config"
	repo.mu.Unlock()
	started, finish := blockGroupProbeAuditRead(t, repo)
	leader := startGroupProbeAudit(svc, context.Background())
	awaitGroupProbeAuditRead(t, started)
	followers := make([]<-chan groupProbeAuditResult, 8)
	for i := range followers {
		followers[i] = startObservedGroupProbeAudit(t, svc)
	}
	for _, done := range followers {
		requireGroupProbeAuditPending(t, done)
	}
	finish()
	require.False(t, awaitGroupProbeAudit(t, leader).allowed)
	for _, done := range followers {
		result := awaitGroupProbeAudit(t, done)
		require.False(t, result.allowed)
		require.Contains(t, result.reason, "无法确认")
	}
	_, calls := repo.calls()
	require.Equal(t, 2, calls, "warmup and one failed shared query")
	require.True(t, svc.runtimeRefreshDeferred())
}

func TestGroupProbeAuditRefreshFailureBacksOff(t *testing.T) {
	for _, failure := range []error{errors.New("synthetic settings failure"), context.DeadlineExceeded} {
		t.Run(failure.Error(), func(t *testing.T) {
			svc, repo := groupProbeAuditTestCache(t)
			expireGroupProbeAuditCache(svc)
			repo.failMultiple(failure)
			allowed, reason := svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
			require.False(t, allowed)
			require.Contains(t, reason, "无法确认")
			require.True(t, svc.runtimeRefreshDeferred(), "query timeout with live parent must back off")
			for range 8 {
				allowed, _ = svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
				require.False(t, allowed)
			}
			_, calls := repo.calls()
			require.Equal(t, 2, calls)
		})
	}
}

// The first Err captures its result before signaling. Cancellation after that
// signal therefore cannot be caught by the entry check and must be caught once
// the probe acquires runtimeRefreshMu.
type groupProbeAuditObservedContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *groupProbeAuditObservedContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func startObservedGroupProbeAudit(t *testing.T, svc *ContentModerationService) <-chan groupProbeAuditResult {
	t.Helper()
	ctx := &groupProbeAuditObservedContext{Context: context.Background(), checked: make(chan struct{})}
	done := startGroupProbeAudit(svc, ctx)
	select {
	case <-ctx.checked:
	case <-time.After(2 * time.Second):
		t.Fatal("probe did not enter its audit check")
	}
	return done
}

func requireGroupProbeAuditPending(t *testing.T, done <-chan groupProbeAuditResult) {
	t.Helper()
	select {
	case <-done:
		t.Fatal("probe returned before the shared settings read was released")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestGroupProbeAuditCanceledWhileWaitingDoesNotRead(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	expireGroupProbeAuditCache(svc)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	observed := &groupProbeAuditObservedContext{Context: ctx, checked: make(chan struct{})}
	svc.runtimeRefreshMu.Lock()
	done := startGroupProbeAudit(svc, observed)
	select {
	case <-observed.checked:
	case <-time.After(2 * time.Second):
		svc.runtimeRefreshMu.Unlock()
		t.Fatal("probe did not pass its entry cancellation check")
	}
	cancel()
	svc.runtimeRefreshMu.Unlock()
	result := awaitGroupProbeAudit(t, done)
	require.False(t, result.allowed)
	require.Contains(t, result.reason, "取消")
	require.Zero(t, svc.runtimeRefreshRetryAt.Load())
	_, calls := repo.calls()
	require.Equal(t, 1, calls)
}

func TestGroupProbeAuditParentCancellationAllowsSubsequentRead(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	expireGroupProbeAuditCache(svc)
	started, finish := blockGroupProbeAuditRead(t, repo)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startGroupProbeAudit(svc, ctx)
	awaitGroupProbeAuditRead(t, started)
	cancel()
	result := awaitGroupProbeAudit(t, done)
	require.False(t, result.allowed)
	require.Contains(t, result.reason, "取消")
	require.Zero(t, svc.runtimeRefreshRetryAt.Load())
	finish()
	allowed, reason := svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.True(t, allowed)
	require.Empty(t, reason)
	_, calls := repo.calls()
	require.Equal(t, 3, calls, "warmup, canceled read, then a valid fresh read")
}

func TestGroupProbeAuditStoppedServiceDoesNotRead(t *testing.T) {
	svc, repo := groupProbeAuditTestCache(t)
	svc.stopCh = make(chan struct{})
	svc.Stop()
	allowed, reason := svc.GroupProbeAuditNotApplicable(context.Background(), nil, "text-model")
	require.False(t, allowed)
	require.Contains(t, reason, "无法确认")
	_, calls := repo.calls()
	require.Equal(t, 1, calls)
}
