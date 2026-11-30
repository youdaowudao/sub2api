//go:build unit && !red_old

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type runningSlotCache struct {
	ConcurrencyCache
	acquire, release, userAcquire, userRelease int
	deny                                       bool
	err                                        error
}

func (c *runningSlotCache) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	c.acquire++
	return !c.deny && c.err == nil, c.err
}
func (c *runningSlotCache) ReleaseAccountSlot(context.Context, int64, string) error {
	c.release++
	return c.err
}
func (c *runningSlotCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	c.userAcquire++
	return true, nil
}
func (c *runningSlotCache) ReleaseUserSlot(context.Context, int64, string) error {
	c.userRelease++
	return nil
}

func runningTestScope(svc *ConcurrencyService, uid, kid, gid int64, model, kind string) context.Context {
	key := &APIKey{ID: kid, UserID: uid, Name: fmt.Sprintf("key-%d", kid), User: &User{ID: uid, Username: fmt.Sprintf("user-%d", uid)}}
	if gid > 0 {
		key.GroupID = &gid
		key.Group = &Group{ID: gid, Name: fmt.Sprintf("group-%d", gid)}
	}
	return BindRunningRequest(WithRunningTracker(context.Background(), svc.RunningTracker()), key, model, kind)
}

func TestRunningRequestsRealSlotLifecycleAndIO(t *testing.T) {
	cache := &runningSlotCache{}
	svc := NewConcurrencyService(cache)
	account := &Account{ID: 7, Platform: PlatformOpenAI, Name: "shared"}
	ctx := runningTestScope(svc, 1, 2, 10, "public", RunningRequest)
	ctx = WithRunningAccount(ctx, account)
	tracker := svc.RunningTracker()

	cache.deny = true
	rejected, err := svc.AcquireAccountSlot(ctx, 7, 2)
	require.NoError(t, err)
	require.False(t, rejected.Acquired)
	require.Empty(t, tracker.Snapshot().Rows)
	cache.deny = false
	cache.err = errors.New("unavailable")
	_, err = svc.AcquireAccountSlot(ctx, 7, 2)
	require.Error(t, err)
	require.Empty(t, tracker.Snapshot().Rows)
	cache.err = nil

	user, err := svc.AcquireUserSlot(ctx, 1, 2)
	require.NoError(t, err)
	require.Empty(t, tracker.Snapshot().Rows)
	old, err := svc.AcquireAccountSlot(ctx, 7, 2)
	require.NoError(t, err)
	require.True(t, old.Acquired)
	ObserveRunningUpstreamModel(ctx, "actual")
	first := tracker.Snapshot().Rows
	require.Len(t, first, 1)
	require.Equal(t, "actual", first[0].UpstreamModel)
	require.Equal(t, "shared", first[0].AccountName)
	require.EqualValues(t, 10, *first[0].GroupID)
	old.ReleaseFunc()

	// The same logical request retries using the effective fallback Key.
	group := int64(20)
	UpdateRunningIdentity(ctx, &APIKey{ID: 2, UserID: 1, GroupID: &group})
	nextAccount := &Account{ID: 8, Name: "other", Platform: PlatformGemini}
	retry, err := svc.AcquireAccountSlot(WithRunningAccount(ctx, nextAccount), 8, 0)
	require.NoError(t, err)
	require.True(t, retry.Acquired)
	old.ReleaseFunc() // Old release keeps its existing cache semantics.
	rows := tracker.Snapshot().Rows
	require.Len(t, rows, 1)
	require.NotEqual(t, first[0].ExecutionID, rows[0].ExecutionID)
	require.EqualValues(t, 8, rows[0].AccountID)
	require.EqualValues(t, 20, *rows[0].GroupID)
	require.Empty(t, rows[0].UpstreamModel)
	EndRunningScope(ctx)
	require.Empty(t, tracker.Snapshot().Rows)
	retry.ReleaseFunc()
	user.ReleaseFunc()

	// No extra Redis/cache operations. Zero maximum and observation-only cleanup
	// do not enter the cache; unscoped management slots stay control-only.
	control, err := svc.AcquireAccountSlot(context.Background(), 7, 2)
	require.NoError(t, err)
	require.Empty(t, tracker.Snapshot().Rows)
	control.ReleaseFunc()
	require.Equal(t, 4, cache.acquire)
	require.Equal(t, 3, cache.release)
	require.Equal(t, 1, cache.userAcquire)
	require.Equal(t, 1, cache.userRelease)
}

type runningOpsUserRepo struct{ UserRepository }

func (*runningOpsUserRepo) ListWithFilters(context.Context, pagination.PaginationParams, UserListFilters) ([]User, *pagination.PaginationResult, error) {
	return []User{{ID: 11, Concurrency: 8}, {ID: 21, Concurrency: 8}, {ID: 88, Concurrency: 8}}, nil, nil
}

type runningOpsUserCache struct{ runningRedOpsCache }

func (*runningOpsUserCache) GetUsersLoadBatch(_ context.Context, users []UserWithConcurrency) (map[int64]*UserLoadInfo, error) {
	out := map[int64]*UserLoadInfo{}
	for _, u := range users {
		out[u.ID] = &UserLoadInfo{UserID: u.ID, CurrentConcurrency: 3, WaitingCount: 2}
	}
	return out, nil
}
func TestRunningRequestsThreeGroupsSharedAccountAndOps(t *testing.T) {
	cache := &runningOpsUserCache{}
	concurrency := NewConcurrencyService(cache)
	account := Account{ID: 7, Name: "shared", Platform: PlatformOpenAI, Concurrency: 8,
		Groups: []*Group{{ID: 10, Platform: PlatformOpenAI}, {ID: 20, Platform: PlatformOpenAI}}}
	for _, gid := range []int64{10, 10, 20, 20, 20, 30, 0} {
		ctx := WithRunningAccount(runningTestScope(concurrency, gid+1, 2, gid, "model", RunningRequest), &account)
		slot, err := concurrency.AcquireAccountSlot(ctx, account.ID, 0)
		require.NoError(t, err)
		defer slot.ReleaseFunc()
	}
	capacity := NewGroupCapacityService(
		&groupCapacityAccountRepoStub{rows: []GroupAccountCapacityRow{{GroupID: 10, AccountID: 7, Concurrency: 8}, {GroupID: 20, AccountID: 7, Concurrency: 8}}},
		&groupCapacityGroupRepoStub{groupIDs: []int64{10, 20, 30}}, concurrency, nil, nil)
	groups, err := capacity.GetAllGroupCapacity(context.Background())
	require.NoError(t, err)
	require.Len(t, groups, 3)
	for _, g := range groups {
		require.Equal(t, map[int64]int{10: 2, 20: 3, 30: 1}[g.GroupID], *g.ConcurrencyUsed)
	}
	ops := &OpsService{accountRepo: &runningRedOpsAccounts{accounts: []Account{account}}, userRepo: &runningOpsUserRepo{}, concurrencyService: concurrency}
	platform, opGroups, accounts, _, err := ops.GetConcurrencyStats(context.Background(), "", nil)
	require.NoError(t, err)
	require.EqualValues(t, 7, *platform[PlatformOpenAI].RunningCount)
	require.EqualValues(t, 7, *accounts[7].RunningCount)
	require.EqualValues(t, 3, accounts[7].CurrentInUse)
	for id, count := range map[int64]int64{10: 2, 20: 3, 30: 1} {
		require.Equal(t, count, *opGroups[id].CurrentInUse)
	}
	groupID := int64(30)
	_, scopedGroups, scopedAccounts, _, err := ops.GetConcurrencyStats(context.Background(), PlatformOpenAI, &groupID)
	require.NoError(t, err)
	require.EqualValues(t, 1, *scopedGroups[30].CurrentInUse)
	require.EqualValues(t, 1, *scopedAccounts[7].RunningCount)
	require.True(t, scopedAccounts[7].ObservationOnly)
	users, _, available, err := ops.GetUserConcurrencyStats(context.Background(), RunningFilter{GroupID: 20})
	require.NoError(t, err)
	require.True(t, available)
	require.Len(t, users, 1)
	require.EqualValues(t, 3, *users[21].RunningCount)
	require.False(t, users[21].ObservationOnly)
	_, ok := users[88]
	require.False(t, ok, "global control slots from other groups must not show in scoped views")
}

func TestRunningRequestsRemoteOperationAndVideoSlots(t *testing.T) {
	cache := &runningSlotCache{}
	concurrency := NewConcurrencyService(cache)
	ctx := runningTestScope(concurrency, 5, 6, 7, "requested", RunningRequest)
	account := &Account{ID: 99, Platform: PlatformOpenAI, Concurrency: 2}
	end := BeginRunningRemoteOperation(ctx, account, "mapped", RunningTokenCount)
	rows := concurrency.RunningTracker().Snapshot().Rows
	require.Len(t, rows, 1)
	require.Equal(t, RunningTokenCount, rows[0].Kind)
	require.Equal(t, "mapped", rows[0].UpstreamModel)
	require.Zero(t, cache.acquire)
	end()
	end()
	require.Empty(t, concurrency.RunningTracker().Snapshot().Rows)

	// Exercise the actual sender acquisition path, not a second video-specific
	// counter. The queued task alone has no current execution.
	svc := &VideoRelayService{gateway: &OpenAIGatewayService{concurrencyService: concurrency}}
	task := &VideoRelayTask{UserID: 5, APIKeyID: 6, GroupID: 7, Model: "video", UpstreamModel: "mapped-video"}
	require.Empty(t, concurrency.RunningTracker().Snapshot().Rows)
	releaseUser, releaseAccount, err := svc.acquireQueueSlots(context.Background(), context.Background, task,
		&VideoRelayQueueSources{User: &User{ID: 5, Concurrency: 1}}, &videoRelayRoute{account: account})
	require.NoError(t, err)
	rows = concurrency.RunningTracker().Snapshot().Rows
	require.Len(t, rows, 1)
	require.Equal(t, RunningVideo, rows[0].Kind)
	require.Equal(t, "video", rows[0].RequestedModel)
	require.Equal(t, "mapped-video", rows[0].UpstreamModel)
	require.EqualValues(t, 7, *rows[0].GroupID)
	releaseAccount()
	releaseUser()
	require.Empty(t, concurrency.RunningTracker().Snapshot().Rows)
	require.Equal(t, 1, cache.acquire)
	require.Equal(t, 1, cache.release)
	require.Equal(t, 1, cache.userAcquire)
	require.Equal(t, 1, cache.userRelease)
}

func TestRunningRequestsLiveHandoffExpiryAndLateRefresh(t *testing.T) {
	concurrency := NewConcurrencyService(nil)
	tracker := concurrency.RunningTracker()
	account := &Account{ID: 7, Name: "live", Platform: PlatformOpenAI}
	ctx := WithRunningAccount(runningTestScope(concurrency, 5, 6, 7, "requested", RunningLive), account)
	ObserveRunningUpstreamModel(ctx, "mapped")
	tmp, err := concurrency.AcquireAccountSlot(ctx, account.ID, 0)
	require.NoError(t, err)
	began := time.Now()
	tracker.acquireLive(ctx, account, "lease", began)
	tmp.ReleaseFunc()
	EndRunningScope(ctx)
	rows := tracker.Snapshot().Rows
	require.Len(t, rows, 1)
	require.Equal(t, RunningLive, rows[0].Kind)
	require.Equal(t, began, rows[0].StartedAt)
	require.Equal(t, "mapped", rows[0].UpstreamModel)
	record := &LiveCallRecord{LeaseID: "lease", CreatedAt: began, ExpiresAt: began.Add(time.Hour)}
	handle := tracker.beginLiveRefresh(record, began.Add(time.Second))
	require.NotNil(t, handle)
	tracker.endLive(record.LeaseID)
	tracker.finishLiveRefresh(record, handle, began.Add(time.Second), true)
	require.Empty(t, tracker.Snapshot().Rows)

	restarted := newRunningRequestTracker()
	restarted.markStarted(began)
	require.False(t, restarted.Snapshot().Available)
	restarted.markStarted(began.Add(-2 * runningLiveTTL))
	old := &LiveCallRecord{LeaseID: "old", CreatedAt: began.Add(-3 * runningLiveTTL), ExpiresAt: began.Add(time.Hour), AccountID: 7, UserID: 5, APIKeyID: 6, GroupID: 9}
	handle = restarted.beginLiveRefresh(old, began)
	require.NotNil(t, handle)
	restarted.finishLiveRefresh(old, handle, began, true)
	rows = restarted.Snapshot().Rows
	require.Len(t, rows, 1)
	require.True(t, rows[0].StartedAtApproximate)
	require.Empty(t, rows[0].RequestedModel)
	require.Empty(t, rows[0].UpstreamModel)
	restarted.mu.Lock()
	restarted.pruneLiveLocked(began.Add(runningLiveTTL + time.Second))
	restarted.mu.Unlock()
	require.Empty(t, restarted.Snapshot().Rows)
}

func TestRunningRequestsSnapshotFilterAndScale(t *testing.T) {
	for _, size := range []int{0, 100, 1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			svc := NewConcurrencyService(nil)
			tracker := svc.RunningTracker()
			releases := make([]func(), 0, size)
			account := &Account{ID: 7, Name: "shared", Platform: PlatformOpenAI}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			for i := 0; i < size; i++ {
				ctx := WithRunningAccount(runningTestScope(svc, int64(i+1), 2, 10, fmt.Sprintf("model-%d", i%3), RunningRequest), account)
				result, err := svc.AcquireAccountSlot(ctx, 7, 0)
				require.NoError(t, err)
				releases = append(releases, result.ReleaseFunc)
			}
			registerDuration := time.Since(start)
			runtime.ReadMemStats(&after)
			start = time.Now()
			snapshot := tracker.Snapshot()
			rows := snapshot.Filter(RunningFilter{GroupID: 10, AccountID: 7, Platform: PlatformOpenAI, APIKeyID: 2})
			SortRunningRequests(rows)
			require.Len(t, rows, size)
			require.Empty(t, snapshot.Filter(RunningFilter{GroupID: 20}))
			summary := snapshot.AccountSummaries([]int64{7}, 10)[7]
			require.Equal(t, size, summary.Count)
			if size >= 100 {
				require.Len(t, summary.Models, 2)
				require.Equal(t, 1, summary.OtherModelCount)
			}
			raw, err := json.Marshal(rows[:min(len(rows), 50)])
			require.NoError(t, err)
			readDuration := time.Since(start)
			allocations := testing.AllocsPerRun(3, func() {
				_ = tracker.Snapshot().AccountSummaries([]int64{7}, 10)
			})
			start = time.Now()
			var wg sync.WaitGroup
			for _, release := range releases {
				wg.Add(1)
				go func(release func()) { defer wg.Done(); release() }(release)
			}
			_ = tracker.Snapshot()
			wg.Wait()
			require.Empty(t, tracker.Snapshot().Rows)
			t.Logf("active=%d register=%s total_alloc_delta=%d snapshot_filter_summary=%s snapshot_allocs=%.0f page_bytes=%d concurrent_release=%s", size, registerDuration, after.TotalAlloc-before.TotalAlloc, readDuration, allocations, len(raw), time.Since(start))
		})
	}
}

// The existing remote count endpoint is observed only around its transport.
type runningCountUpstream struct {
	HTTPUpstream
	calls int
	check func(*http.Request)
}

func (u *runningCountUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	u.calls++
	u.check(req)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"object":"response.input_tokens","input_tokens":42}`))}, nil
}
func TestRunningRequestsRemoteCountActualTransport(t *testing.T) {
	concurrency := NewConcurrencyService(nil)
	tracker := concurrency.RunningTracker()
	ctx := runningTestScope(concurrency, 1, 2, 10, "claude-sonnet-4-5", RunningRequest)
	body := []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hello"}]}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages/count_tokens", bytes.NewReader(body)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	upstream := &runningCountUpstream{check: func(req *http.Request) {
		rows := tracker.Snapshot().Rows
		require.Len(t, rows, 1)
		require.Equal(t, RunningTokenCount, rows[0].Kind)
		require.Equal(t, "claude-sonnet-4-5", rows[0].RequestedModel)
		require.Equal(t, "gpt-5.3-codex", rows[0].UpstreamModel)
		require.Equal(t, "/v1/responses/input_tokens", req.URL.Path)
	}}
	svc := &OpenAIGatewayService{cfg: &config.Config{Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{Enabled: false, AllowInsecureHTTP: true}}}, httpUpstream: upstream}
	account := &Account{ID: 101, Name: "fixture", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"api_key": "fixture", "base_url": "http://upstream.example"}, Status: StatusActive, Schedulable: true}
	require.NoError(t, svc.ForwardCountTokensAsAnthropic(ctx, c, account, body, "gpt-5.3-codex"))
	require.Equal(t, 200, rec.Code)
	require.Equal(t, 1, upstream.calls)
	require.Empty(t, tracker.Snapshot().Rows)
}

func TestRunningRequestsRealLiveRefreshAndFinalize(t *testing.T) {
	cache := &liveTestConcurrencyCache{}
	concurrency := NewConcurrencyService(cache)
	tracker := concurrency.RunningTracker()
	now := time.Now()
	tracker.markStarted(now.Add(-2 * runningLiveTTL))
	record := &LiveCallRecord{CallID: "fixture-call", CallHash: hashLiveCallID("fixture-call"), AccountID: 7, UserID: 8, APIKeyID: 9, GroupID: 10, LeaseID: "fixture-lease", CreatedAt: now.Add(-3 * runningLiveTTL), ExpiresAt: now.Add(time.Hour), Controller: LiveControllerPending, Model: "gpt-live"}
	store := &liveTestStore{}
	require.NoError(t, store.SaveLiveCall(context.Background(), record, time.Hour))
	usage := &liveTestUsageRepo{}
	svc := &OpenAIGatewayService{cache: store, concurrencyService: concurrency, usageLogRepo: usage}
	require.True(t, svc.refreshLiveLease(record))
	rows := tracker.Snapshot().Rows
	require.Len(t, rows, 1)
	require.Equal(t, RunningLive, rows[0].Kind)
	require.True(t, rows[0].StartedAtApproximate)
	require.Empty(t, rows[0].RequestedModel, "old persisted billing default is not evidence of sent model")
	svc.finalizeLiveCall(record)
	svc.finalizeLiveCall(record)
	require.Empty(t, tracker.Snapshot().Rows)
	require.Equal(t, 1, cache.releases)
	require.Len(t, usage.logs, 1)
}

func TestRunningRequestsVideoLookupStorageDownloadAndCharge(t *testing.T) {
	cache := &runningSlotCache{}
	concurrency := NewConcurrencyService(cache)
	tracker := concurrency.RunningTracker()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	cfg.Gateway.ConcurrencySlotTTLMinutes = 30
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Concurrency: 1, Credentials: map[string]any{"base_url": "https://fixture.test", "api_key": "fixture-key"}}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: &videoRelayIdentityAccounts{account: account}, concurrencyService: concurrency}
	route, err := gateway.videoRelayRoute(account)
	require.NoError(t, err)
	now := time.Now()
	task := storageTaskFixture(now)
	task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint = route.site, route.credential, route.fingerprint
	task.Model, task.UpstreamModel = "public-video", "actual-model"
	calls := 0
	observe := func() {
		calls++
		rows := tracker.Snapshot().Rows
		require.Len(t, rows, 1)
		require.Equal(t, RunningVideo, rows[0].Kind)
		require.Equal(t, task.AccountID, rows[0].AccountID)
		require.Equal(t, task.UserID, rows[0].UserID)
		require.Equal(t, task.GroupID, *rows[0].GroupID)
		require.Equal(t, task.Model, rows[0].RequestedModel)
	}
	gateway.httpUpstream = &chargeCheckUnitHTTP{call: func(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
		observe()
		if strings.HasSuffix(req.URL.Path, "/content") {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"video/mp4"}}, ContentLength: int64(len(videoStorageFixtureMP4)), Body: io.NopCloser(bytes.NewReader(videoStorageFixtureMP4))}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"id":"fixture-movie","status":"running","progress":30}`))}, nil
	}}
	svc := NewVideoRelayService(nil, gateway, nil)
	download, failure := svc.downloadOwned(context.Background(), nil, task, nil, true, now.Add(time.Minute))
	require.Nil(t, failure)
	require.NotNil(t, download)
	require.Len(t, tracker.Snapshot().Rows, 1)
	download.Close()
	require.Empty(t, tracker.Snapshot().Rows)
	file, size, cleanup, reason := svc.copyVideoToTemp(context.Background(), task)
	require.Empty(t, reason)
	require.NotNil(t, file)
	defer cleanup()
	require.EqualValues(t, len(videoStorageFixtureMP4), size)
	require.Empty(t, tracker.Snapshot().Rows)
	// A real original-route status transport, for both user lookup and worker.
	task.Status, task.BillingState = VideoRelayStatusQueued, VideoRelayHeld
	task.SettledAt = nil
	task.UpstreamRequestID = "fixture-request"
	task.SentAt, task.TrackingStartedAt = &now, now
	task.CreatedAt = now
	store := &videoRelayStatusWriteStore{videoRelaySubmissionStore: videoRelaySubmissionStore{task: *task}}
	svc = NewVideoRelayService(store, gateway, nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/videos/"+task.TaskID, nil)
	key := &APIKey{ID: task.APIKeyID, UserID: task.UserID}
	_, failure = svc.Lookup(c, key, task.TaskID)
	require.Nil(t, failure)
	require.Empty(t, tracker.Snapshot().Rows)
	claim := store.task
	NewVideoRelayTracker(svc).ProcessClaim(context.Background(), &claim)
	require.Empty(t, tracker.Snapshot().Rows)
	require.GreaterOrEqual(t, calls, 4)
	// Charge lookup has the same task identity but is a separate execution.
	task.BillingState = VideoRelayRefunded
	task.FailureReason = VideoRelayTrackingExpired
	chargeRepo := &chargeCheckUnitRepo{snapshot: &VideoRelayChargeSnapshot{Task: task}}
	gateway.accountRepo = &chargeCheckUnitAccounts{account: account}
	gateway.httpUpstream = &chargeCheckUnitHTTP{call: func(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
		observe()
		body := chargeCheckLog(chargeCheckFixtureLog("2", "500000", "fixture-request", "fixture-movie", "actual-model", "/v1/videos"))
		if strings.HasSuffix(req.URL.Path, "/api/status") {
			body = `{"success":true,"data":{"quota_per_unit":500000,"quota_display_type":"USD"}}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	}}
	_, err = NewVideoRelayService(chargeRepo, gateway, nil).CheckUpstreamCharge(context.Background(), task.TaskID)
	require.NoError(t, err)
	require.GreaterOrEqual(t, calls, 5)
	require.Empty(t, tracker.Snapshot().Rows)
	require.Equal(t, cache.acquire, cache.release)
}

type runningBedrockUpstream struct {
	HTTPUpstream
	check func(*http.Request)
}

func (u *runningBedrockUpstream) DoWithTLS(req *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	u.check(req)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
}
func TestRunningRequestsBedrockUsesRealTransportModel(t *testing.T) {
	concurrency := NewConcurrencyService(nil)
	ctx := runningTestScope(concurrency, 1, 2, 3, "claude-public", RunningRequest)
	account := &Account{ID: 4, Platform: PlatformAnthropic, Type: AccountTypeBedrock, Credentials: map[string]any{"auth_mode": "apikey"}}
	ctx = WithRunningAccount(ctx, account)
	slot, err := concurrency.AcquireAccountSlot(ctx, account.ID, 0)
	require.NoError(t, err)
	defer slot.ReleaseFunc()
	actual := "us.anthropic.claude-sonnet-4-5"
	upstream := &runningBedrockUpstream{check: func(req *http.Request) {
		rows := concurrency.RunningTracker().Snapshot().Rows
		require.Len(t, rows, 1)
		require.Equal(t, actual, rows[0].UpstreamModel)
	}}
	svc := &GatewayService{httpUpstream: upstream}
	resp, err := svc.executeBedrockUpstream(ctx, nil, account, []byte("{}"), actual, "us-east-1", false, nil, "synthetic", "")
	require.NoError(t, err)
	defer resp.Body.Close()
	slot.ReleaseFunc()
	require.Empty(t, concurrency.RunningTracker().Snapshot().Rows)
}

func TestRunningRequestsNeverRetainsOversizedModelNames(t *testing.T) {
	concurrency := NewConcurrencyService(nil)
	large := strings.Repeat("模型", 2000)
	ctx := runningTestScope(concurrency, 1, 2, 3, large, RunningRequest)
	slot, err := concurrency.AcquireAccountSlot(ctx, 4, 0)
	require.NoError(t, err)
	defer slot.ReleaseFunc()
	ObserveRunningUpstreamModel(ctx, large)
	snap := concurrency.RunningTracker().Snapshot()
	require.Len(t, snap.Rows, 1)
	require.Empty(t, snap.Rows[0].RequestedModel)
	require.Empty(t, snap.Rows[0].UpstreamModel)
	require.True(t, snap.Rows[0].RequestedModelTooLong)
	require.True(t, snap.Rows[0].UpstreamModelTooLong)
	require.Empty(t, snap.Filter(RunningFilter{Model: large}))
}

// Real Live creation with only the existing control ports stubbed. The fake
// scheduler acquires the real temporary ConcurrencyService slot.
type runningLiveCreateCache struct {
	runningSlotCache
	liveReleases int
}

func (*runningLiveCreateCache) AcquireLiveLease(context.Context, int64, int, int64, int, int64, string, bool) (bool, error) {
	return true, nil
}
func (*runningLiveCreateCache) RefreshLiveLease(context.Context, int64, int64, int64, string) (bool, error) {
	return true, nil
}
func (c *runningLiveCreateCache) ReleaseLiveLease(context.Context, int64, int64, int64, string) error {
	c.liveReleases++
	return nil
}

type runningLiveCreateStore struct{ liveTestStore }

func (*runningLiveCreateStore) GetSessionAccountID(context.Context, int64, string) (int64, error) {
	return 0, ErrStickySessionNotFound
}

// Simulate a different controller owning the valid lease; no background
// goroutine runs past this test. The termination path is still real.
func (*runningLiveCreateStore) ClaimLiveController(context.Context, string, string, string) (bool, error) {
	return false, nil
}

type runningLiveCreateScheduler struct {
	OpenAIAccountScheduler
	account     *Account
	concurrency *ConcurrencyService
}

func (s *runningLiveCreateScheduler) Select(ctx context.Context, _ OpenAIAccountScheduleRequest) (*AccountSelectionResult, OpenAIAccountScheduleDecision, error) {
	slot, err := s.concurrency.AcquireAccountSlot(WithRunningAccount(ctx, s.account), s.account.ID, s.account.Concurrency)
	if err != nil {
		return nil, OpenAIAccountScheduleDecision{}, err
	}
	return &AccountSelectionResult{Account: s.account, Acquired: slot.Acquired, ReleaseFunc: slot.ReleaseFunc}, OpenAIAccountScheduleDecision{}, nil
}

type runningLiveCreateUpstream struct {
	liveHTTPUpstreamStub
	observe func()
}

func (u *runningLiveCreateUpstream) Do(req *http.Request, proxy string, id int64, limit int) (*http.Response, error) {
	u.observe()
	return u.liveHTTPUpstreamStub.Do(req, proxy, id, limit)
}
func (u *runningLiveCreateUpstream) DoWithTLS(req *http.Request, proxy string, id int64, limit int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return u.Do(req, proxy, id, limit)
}

func TestRunningRequestsLiveCreateTransfersActualLeasePastHandlerReturn(t *testing.T) {
	resetOpenAIAdvancedSchedulerSettingCacheForTest()
	defer resetOpenAIAdvancedSchedulerSettingCacheForTest()
	cache := &runningLiveCreateCache{}
	concurrency := NewConcurrencyService(cache)
	tracker := concurrency.RunningTracker()
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "synthetic-live-fixture"}}
	settings := NewSettingService(&openAIAdvancedSchedulerSettingRepoStub{values: map[string]string{openAIAdvancedSchedulerSettingKey: "true"}}, cfg)
	account := &Account{ID: 7, Name: "live-fixture", Platform: PlatformOpenAI, Type: AccountTypeOAuth, Concurrency: 2, Credentials: map[string]any{"access_token": "synthetic-access", "chatgpt_account_id": "fixture"}}
	store := &runningLiveCreateStore{}
	upstream := &runningLiveCreateUpstream{observe: func() {
		rows := tracker.Snapshot().Rows
		require.Len(t, rows, 1, "temporary account slot must be replaced by the lease")
		require.Equal(t, RunningLive, rows[0].Kind)
		require.Equal(t, "live-public", rows[0].RequestedModel)
		require.Equal(t, "live-actual", rows[0].UpstreamModel)
		require.Equal(t, "live-fixture", rows[0].AccountName)
		require.Zero(t, cache.release, "the existing temporary slot is still held during upstream create")
	}}
	svc := &OpenAIGatewayService{cfg: cfg, cache: store, concurrencyService: concurrency, settingService: settings, rateLimitService: &RateLimitService{settingService: settings},
		openaiScheduler: &runningLiveCreateScheduler{account: account, concurrency: concurrency},
		httpUpstream:    upstream, liveAttestation: liveAttestationStub{header: `{"v":1,"s":0,"t":"fixture"}`},
		liveAttestationCipher: newLiveAttestationCipher(cfg), usageLogRepo: &liveTestUsageRepo{}}
	ctx := runningTestScope(concurrency, 8, 9, 10, "live-public", RunningLive)
	require.NotNil(t, svc.getOpenAIAccountScheduler(ctx), "the fixture must use its injected scheduler")
	ObserveRunningUpstreamModel(ctx, "live-actual")
	gid := int64(10)
	created, err := svc.CreateLiveCall(ctx, &LiveCallRequest{SDP: "v=offer\r\n", Session: json.RawMessage(`{"model":"live-actual"}`)}, LiveCallIdentity{APIKeyID: 9, UserID: 8, GroupID: &gid}, 2)
	require.NoError(t, err)
	require.NotNil(t, created)
	EndRunningScope(ctx) // the request-scope defer when the create handler returns
	rows := tracker.Snapshot().Rows
	require.Len(t, rows, 1)
	require.EqualValues(t, 10, *rows[0].GroupID)
	require.EqualValues(t, 8, rows[0].UserID)
	require.EqualValues(t, 9, rows[0].APIKeyID)
	require.Equal(t, 1, cache.acquire)
	require.Equal(t, 1, cache.release)
	record, err := store.GetLiveCall(context.Background(), hashLiveCallID(created.CallID))
	require.NoError(t, err)
	svc.finalizeLiveCall(record)
	require.Equal(t, 1, cache.liveReleases)
	require.Empty(t, tracker.Snapshot().Rows)
}
