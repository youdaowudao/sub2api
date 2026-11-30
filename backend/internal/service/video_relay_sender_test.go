//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoRelayUnitQueue struct {
	*videoRelaySubmissionStore
	sources VideoRelayQueueSources
}

func (r *videoRelayUnitQueue) ClaimQueue(context.Context) (*VideoRelayTask, error) {
	if len(r.task.QueuedPayload) == 0 || r.task.SentAt != nil {
		return nil, nil
	}
	now := time.Now()
	until := now.Add(VideoRelayTrackingLease)
	r.task.TrackingLease = &until
	r.task.NextCheckAt = &until
	r.task.TrackingStartedAt = now
	r.task.QueuePending = true
	claim := r.task
	return &claim, nil
}
func (r *videoRelayUnitQueue) FinishQueue(_ context.Context, _ *VideoRelayTask, _ time.Duration, _ bool) error {
	return nil
}
func (r *videoRelayUnitQueue) AcquireQueueSend(_ context.Context, claim *VideoRelayTask, validate func(*VideoRelayQueueSources) error) (*VideoRelayTask, error) {
	r.sources.Now = time.Now()
	if err := validate(&r.sources); err != nil {
		return nil, err
	}
	requireSame := r.task.TrackingLease != nil && claim.TrackingLease != nil && r.task.TrackingLease.Equal(*claim.TrackingLease)
	if !requireSame || len(r.task.QueuedPayload) == 0 || r.task.SentAt != nil {
		return nil, ErrVideoRelayLeaseLost
	}
	now := time.Now()
	r.task.SentAt = &now
	r.task.QueuedPayload = nil
	r.task.QueuePending = false
	r.task.TrackingLease = nil
	sent := r.task
	return &sent, nil
}

type videoRelayUnitSlots struct {
	ConcurrencyCache
	release func()
}

func (s videoRelayUnitSlots) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (s videoRelayUnitSlots) ReleaseAccountSlot(context.Context, int64, string) error {
	if s.release != nil {
		s.release()
	}
	return nil
}

func runVideoRelayUnitSender(t *testing.T, svc *VideoRelayService, store *videoRelaySubmissionStore, account *Account, group *Group, key *APIKey, task *VideoRelayTask, release func()) {
	t.Helper()
	group.Status = StatusActive
	group.AllowImageGeneration = true
	key.Status = StatusActive
	key.User = &User{ID: task.UserID, Status: StatusActive}
	key.GroupID = &group.ID
	key.Group = group
	if release != nil {
		account.Concurrency = 1
		svc.gateway.concurrencyService = NewConcurrencyService(videoRelayUnitSlots{release: release})
	}
	queue := &videoRelayUnitQueue{videoRelaySubmissionStore: store, sources: VideoRelayQueueSources{User: key.User, Key: key, Group: group, Account: account, BoundAccount: true}}
	svc.repo = queue
	claim, err := queue.ClaimQueue(context.Background())
	require.NoError(t, err)
	require.NotNil(t, claim)
	NewVideoRelayTracker(svc).ProcessQueueClaim(context.Background(), claim)
}

// Existing response/evidence tests now enter the actual background sender
// after a simulated durable acceptance. The separate PG tests exercise the
// real transaction and source locks.
func runVideoRelayUnitQueued(t *testing.T, svc *VideoRelayService, _ *gin.Context, input VideoRelayRequest, route *videoRelayRoute, task *VideoRelayTask, release func()) (*VideoRelayTask, *VideoRelayError) {
	t.Helper()
	if svc.gateway.cfg == nil {
		svc.gateway.cfg = &config.Config{}
	}
	svc.gateway.cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	a := route.account
	a.Status = StatusActive
	a.Schedulable = true
	a.Credentials = map[string]any{"base_url": strings.TrimSuffix(route.collection.String(), "/videos"), "api_key": route.bearer, "openai_capabilities": []any{"videos"}, OpenAIVideoRelayCredentialsKey: OpenAIVideoRelaySettings{Resolutions: []string{task.Resolution}, MinSeconds: task.Seconds, MaxSeconds: task.Seconds, DefaultSeconds: task.Seconds}}
	task.AccountID = a.ID
	task.GroupID = 99
	task.Model = task.UpstreamModel
	actual, err := svc.gateway.videoRelayRoute(a)
	require.NoError(t, err)
	task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint = actual.site, actual.credential, actual.fingerprint
	raw, err := json.Marshal(videoRelayQueuePayload{Prompt: input.Prompt, AspectRatio: input.AspectRatio, Images: input.Images, IPPolicy: videoRelayNoIPRules})
	require.NoError(t, err)
	task.QueuedPayload = raw
	store := svc.repo.(*videoRelaySubmissionStore)
	require.NoError(t, store.Reserve(context.Background(), task))
	group := &Group{ID: task.GroupID, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true}
	key := &APIKey{ID: task.APIKeyID, UserID: task.UserID, Status: StatusActive, GroupID: &group.ID, Group: group}
	runVideoRelayUnitSender(t, svc, store, a, group, key, task, release)
	result := store.task
	return &result, nil
}

type videoRelayEmptyWorkerRepo struct {
	VideoRelayRepository
	claims chan time.Time
}

func (r *videoRelayEmptyWorkerRepo) ClaimDue(context.Context) (*VideoRelayTask, error) {
	return nil, nil
}
func (r *videoRelayEmptyWorkerRepo) ClaimQueue(context.Context) (*VideoRelayTask, error) {
	r.claims <- time.Now()
	return nil, nil
}
func (r *videoRelayEmptyWorkerRepo) FinishQueue(context.Context, *VideoRelayTask, time.Duration, bool) error {
	return nil
}
func (r *videoRelayEmptyWorkerRepo) AcquireQueueSend(context.Context, *VideoRelayTask, func(*VideoRelayQueueSources) error) (*VideoRelayTask, error) {
	return nil, ErrVideoRelayNoSend
}

func TestVideoRelayEmptyWorkerWakeIsBoundedAndStopJoinsAllWorkers(t *testing.T) {
	repo := &videoRelayEmptyWorkerRepo{claims: make(chan time.Time, 100)}
	relay := NewVideoRelayService(repo, nil, nil)
	tracker := NewVideoRelayTracker(relay)
	tracker.Start()
	defer tracker.Stop()
	var initial []time.Time
	for range 2 {
		select {
		case at := <-repo.claims:
			initial = append(initial, at)
		case <-time.After(time.Second):
			t.Fatal("both fixed workers must start")
		}
	}
	for range 1000 {
		relay.wakeQueue()
	}
	select {
	case <-repo.claims:
		t.Fatal("persistent wake traffic cannot immediately busy-poll an empty queue")
	case <-time.After(1200 * time.Millisecond):
	}
	for range 2 {
		select {
		case at := <-repo.claims:
			require.GreaterOrEqual(t, at.Sub(initial[0]), 1900*time.Millisecond)
		case <-time.After(2 * time.Second):
			t.Fatal("bounded wake did not reach both workers")
		}
	}
	tracker.Stop()
	for range 1000 {
		relay.wakeQueue()
	}
	select {
	case <-repo.claims:
		t.Fatal("claim started after workers were joined")
	case <-time.After(100 * time.Millisecond):
	}
}

type queueSettlementDeadlineFixture struct {
	videoRelayUnitQueue
	deadline time.Time
}

func (r *queueSettlementDeadlineFixture) Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.deadline, _ = ctx.Deadline()
	return r.videoRelaySubmissionStore.Settle(ctx, task, change)
}
func TestVideoRelayQueueSettlementUsesOriginalSingleWriteDeadline(t *testing.T) {
	now := time.Now()
	lease := now.Add(VideoRelayTrackingLease)
	task := VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 1, APIKeyID: 2, CreatedAt: now.Add(-11 * time.Minute), TrackingStartedAt: now, TrackingLease: &lease, QueuePending: true, QueuedPayload: []byte(`{}`), BillingState: VideoRelayHeld}
	store := &queueSettlementDeadlineFixture{videoRelayUnitQueue: videoRelayUnitQueue{videoRelaySubmissionStore: &videoRelaySubmissionStore{task: task}}}
	NewVideoRelayTracker(NewVideoRelayService(store, &OpenAIGatewayService{}, nil)).ProcessQueueClaim(context.Background(), &task)
	require.WithinDuration(t, now.Add(postUsageBillingTimeout), store.deadline, time.Second)
	require.Equal(t, VideoRelayRefunded, store.task.BillingState)
}

type queueReleaseDeadlineCache struct {
	ConcurrencyCache
	accountDeadline, userDeadline time.Time
}

func (r *queueReleaseDeadlineCache) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (r *queueReleaseDeadlineCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (r *queueReleaseDeadlineCache) ReleaseAccountSlot(ctx context.Context, _ int64, _ string) error {
	r.accountDeadline, _ = ctx.Deadline()
	return nil
}
func (r *queueReleaseDeadlineCache) ReleaseUserSlot(ctx context.Context, _ int64, _ string) error {
	r.userDeadline, _ = ctx.Deadline()
	return nil
}
func TestVideoRelaySlotsReleaseUnderActualCleanupDeadline(t *testing.T) {
	parent := context.WithValue(context.Background(), videoRelayTrackingContextKey{}, true)
	prep, stopPrep := context.WithTimeout(parent, 30*time.Second)
	defer stopPrep()
	chosen := prep
	resolve := func() context.Context { return chosen }
	cache := &queueReleaseDeadlineCache{}
	svc := NewConcurrencyService(cache)
	user, err := svc.acquireUserSlot(parent, resolve, 1, 1)
	require.NoError(t, err)
	require.True(t, user.Acquired)
	account, err := svc.acquireAccountSlotWithRelease(parent, resolve, 2, 1)
	require.NoError(t, err)
	require.True(t, account.Acquired)
	// A granted sender changes the cleanup deadline before release. Even
	// the ordinary 5s slot cleanup calls must not extend the final deadline.
	final, stopFinal := context.WithTimeout(parent, 2*time.Second)
	defer stopFinal()
	chosen = final
	account.ReleaseFunc()
	user.ReleaseFunc()
	deadline, _ := final.Deadline()
	require.Equal(t, deadline, cache.accountDeadline)
	require.Equal(t, deadline, cache.userDeadline)
}

type queueHealthWriteDeadlineRepo struct {
	AccountRepository
	deadline time.Time
	calls    int
}

func (r *queueHealthWriteDeadlineRepo) SetError(ctx context.Context, _ int64, _ string) error {
	r.deadline, _ = ctx.Deadline()
	r.calls++
	return nil
}
func TestVideoRelayActualAccountHealthWriteCannotEscapeSenderCleanup(t *testing.T) {
	for _, sender := range []bool{true, false} {
		t.Run(map[bool]string{true: "sender", false: "original"}[sender], func(t *testing.T) {
			parent := context.WithValue(context.Background(), videoRelayTrackingContextKey{}, true)
			if sender {
				parent = context.WithValue(parent, videoRelaySenderCleanupKey{}, true)
			}
			cleanup, cancel := context.WithTimeout(parent, 2*time.Second)
			defer cancel()
			repo := &queueHealthWriteDeadlineRepo{}
			gateway := &OpenAIGatewayService{rateLimitService: &RateLimitService{accountRepo: repo}}
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true}
			gateway.handleOpenAIAccountUpstreamError(cleanup, account, http.StatusUnauthorized, http.Header{}, []byte(`{"error":{"code":"invalid_api_key","message":"invalid key"}}`), "fixture")
			require.Equal(t, 1, repo.calls, "the original persistent account-error side effect still executes")
			originalDeadline, _ := cleanup.Deadline()
			if sender {
				require.Equal(t, originalDeadline, repo.deadline)
			} else {
				require.True(t, repo.deadline.After(originalDeadline), "old non-sender state writes keep their detached cleanup")
			}
		})
	}
}

type queueBlockingEvidenceStore struct {
	*videoRelayUnitQueue
	entered, resume chan struct{}
	once            sync.Once
	blockHeader     bool
}

func (r *queueBlockingEvidenceStore) RecordSubmission(ctx context.Context, sent *VideoRelayTask, requestID, upstreamID string) (*VideoRelayTask, error) {
	if (r.blockHeader && requestID != "" && upstreamID == "") || (!r.blockHeader && upstreamID != "") {
		var wait bool
		r.once.Do(func() { close(r.entered); wait = true })
		if wait {
			select {
			case <-r.resume:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return r.videoRelayUnitQueue.RecordSubmission(ctx, sent, requestID, upstreamID)
}

type queueActualReleaseCache struct {
	ConcurrencyCache
	account, user                 chan time.Time
	accountReleases, userReleases atomic.Int32
}

func (r *queueActualReleaseCache) AcquireAccountSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (r *queueActualReleaseCache) AcquireUserSlot(context.Context, int64, int, string) (bool, error) {
	return true, nil
}
func (r *queueActualReleaseCache) ReleaseAccountSlot(ctx context.Context, _ int64, _ string) error {
	r.accountReleases.Add(1)
	deadline, _ := ctx.Deadline()
	r.account <- deadline
	return nil
}
func (r *queueActualReleaseCache) ReleaseUserSlot(ctx context.Context, _ int64, _ string) error {
	r.userReleases.Add(1)
	deadline, _ := ctx.Deadline()
	r.user <- deadline
	return nil
}

func TestVideoRelayActualSenderReleasesSlotsBeforeSlowEvidenceOrOnNetworkCancel(t *testing.T) {
	for _, blockHeader := range []bool{false, true} {
		t.Run(map[bool]string{true: "cancel_with_early_header_evidence_pending", false: "body_completed_before_slow_evidence"}[blockHeader], func(t *testing.T) {
			cfg := &config.Config{}
			cfg.Gateway.ImageConcurrency.Enabled = true
			cfg.Gateway.ImageConcurrency.MaxConcurrentRequests = 1
			slots := &queueActualReleaseCache{account: make(chan time.Time, 4), user: make(chan time.Time, 4)}
			var posts atomic.Int32
			upstream := videoRelayTestTransport{client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				posts.Add(1)
				header := http.Header{}
				if blockHeader {
					header.Set("X-Oneapi-Request-Id", "fixture-request")
				}
				return &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader(`{"id":"fixture-provider","status":"queued"}`))}, nil
			})}}
			gateway := &OpenAIGatewayService{cfg: cfg, concurrencyService: NewConcurrencyService(slots), httpUpstream: upstream}
			a := &Account{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"base_url": "https://fixture.test", "api_key": "fixture-only", "openai_capabilities": []string{"videos"}, OpenAIVideoRelayCredentialsKey: OpenAIVideoRelaySettings{Resolutions: []string{"480p"}, MinSeconds: 5, MaxSeconds: 5, DefaultSeconds: 5}}}
			g := &Group{ID: 4, Platform: PlatformOpenAI, Status: StatusActive, AllowImageGeneration: true}
			u := &User{ID: 1, Status: StatusActive, Concurrency: 1}
			k := &APIKey{ID: 2, UserID: u.ID, User: u, GroupID: &g.ID, Group: g, Status: StatusActive}
			route, err := gateway.videoRelayRoute(a)
			require.NoError(t, err)
			payload, err := json.Marshal(videoRelayQueuePayload{Prompt: "fixture", IPPolicy: videoRelayNoIPRules})
			require.NoError(t, err)
			task := VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: u.ID, APIKeyID: k.ID, GroupID: g.ID, AccountID: a.ID, Model: "fixture-video", UpstreamModel: "fixture-video", Seconds: 5, Resolution: "480p", QueuedPayload: payload, SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint}
			store := &videoRelaySubmissionStore{}
			require.NoError(t, store.Reserve(context.Background(), &task))
			queue := &videoRelayUnitQueue{videoRelaySubmissionStore: store, sources: VideoRelayQueueSources{User: u, Key: k, Group: g, Account: a, BoundAccount: true}}
			blocked := &queueBlockingEvidenceStore{videoRelayUnitQueue: queue, entered: make(chan struct{}), resume: make(chan struct{}), blockHeader: blockHeader}
			unstick := sync.OnceFunc(func() { close(blocked.resume) })
			defer unstick()
			svc := NewVideoRelayService(blocked, gateway, nil)
			claim, err := queue.ClaimQueue(context.Background())
			require.NoError(t, err)
			require.NotNil(t, claim)
			parent, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() { NewVideoRelayTracker(svc).ProcessQueueClaim(parent, claim); close(done) }()
			select {
			case <-blocked.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("actual sender did not reach evidence persistence")
			}
			if blockHeader {
				require.Zero(t, slots.accountReleases.Load(), "early headers do not mean network use is complete")
				cancel() // forces the sendCtx AfterFunc while the independent evidence is blocked
			}
			for _, results := range []chan time.Time{slots.account, slots.user} {
				select {
				case deadline := <-results:
					require.True(t, deadline.After(time.Now()), "release must have a valid remaining cleanup budget")
				case <-time.After(5 * time.Second):
					t.Fatal("real slot release was delayed until evidence completion")
				}
			}
			require.Eventually(t, func() bool {
				release, ok := gateway.ImageGenerationLimiter().TryAcquire(true, 1)
				if release != nil {
					release()
				}
				return ok
			}, time.Second, 10*time.Millisecond, "the original shared image limiter must also be released")
			select {
			case <-done:
				t.Fatal("the test failed to keep evidence pending")
			default:
			}
			unstick()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("sender failed to join release and evidence cleanup")
			}
			require.EqualValues(t, 1, posts.Load())
			require.EqualValues(t, 1, slots.accountReleases.Load())
			require.EqualValues(t, 1, slots.userReleases.Load())
		})
	}
}
