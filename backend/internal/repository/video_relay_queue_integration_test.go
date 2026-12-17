//go:build integration

package repository

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

const videoRelayQueueFixtureBody = `{"model":"video-public","prompt":"queue fixture","seconds":5,"resolution":"480p"}`

func queuedFixture(t *testing.T, repo service.VideoRelayRepository, task service.VideoRelayTask, limit int) service.VideoRelayTask {
	t.Helper()
	task.QueuedPayload = []byte(`{"prompt":"fixture","ip_policy":"no-ip-rules-v1"}`)
	task.QueueUserLimit = limit
	require.NoError(t, repo.Reserve(context.Background(), &task))
	return task
}
func expireFixtureQueue(t *testing.T, repo service.VideoRelayRepository, db *sql.DB, site string) {
	t.Helper()
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '11 minutes',next_check_at=NULL WHERE upstream_site_fingerprint=$1 AND queued_payload IS NOT NULL`, site)
	require.NoError(t, err)
	queue := repo.(service.VideoRelayQueueRepository)
	for {
		var left int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND queued_payload IS NOT NULL`, site).Scan(&left))
		if left == 0 {
			return
		}
		claim, err := queue.ClaimQueue(ctx)
		require.NoError(t, err)
		require.NotNil(t, claim)
		require.Equal(t, site, claim.SiteFingerprint)
		final, result, err := repo.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
		require.NoError(t, err)
		require.NotNil(t, result)
		require.True(t, result.Applied)
		require.Equal(t, service.VideoRelayRefunded, final.BillingState)
	}
}

func TestVideoRelayQueueAdmissionCountsAndOriginalGate(t *testing.T) {
	ctx := context.Background()
	db := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(db)
	task := newVideoRelayTask(t, 10, 5)
	first := queuedFixture(t, repo, task, 1)
	extra := task
	extra.TaskID = videoRelayFixtureID()
	extra.QueuedPayload = []byte(`{}`)
	extra.QueueUserLimit = 1
	require.ErrorIs(t, repo.Reserve(ctx, &extra), service.ErrVideoRelayQueueUnavailable)
	_, err := repo.Get(ctx, extra.TaskID, extra.UserID, extra.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	assertVideoRelayFunds(t, db, first, 5, 5, 0)
	// The count includes claimed and free orders, and aliases of the same key.
	claim, err := repo.(service.VideoRelayQueueRepository).ClaimQueue(ctx)
	require.NoError(t, err)
	require.Equal(t, first.TaskID, claim.TaskID)
	extra.HoldAmount = 0
	extra.AccountID++
	require.ErrorIs(t, repo.Reserve(ctx, &extra), service.ErrVideoRelayQueueUnavailable)
	_, err = repo.AcquireSend(ctx, &first)
	require.ErrorIs(t, err, service.ErrVideoRelayNoSend)
	// A zero or negative user limit means only the total queue cap applies.
	extra.QueueUserLimit = 0
	require.NoError(t, repo.Reserve(ctx, &extra))
	expireFixtureQueue(t, repo, db, task.SiteFingerprint)
	assertVideoRelayFunds(t, db, task, 10, 0, 0)

	legacy := task
	legacy.TaskID = videoRelayFixtureID()
	legacy.HoldAmount = 0
	require.NoError(t, repo.Reserve(ctx, &legacy))
	marked, err := repo.AcquireSend(ctx, &legacy)
	require.NoError(t, err)
	_, err = repo.RecordSubmission(ctx, marked, "fixture-unresolved", "")
	require.NoError(t, err)
	pending := task
	pending.TaskID = videoRelayFixtureID()
	pending = queuedFixture(t, repo, pending, 0)
	require.Nil(t, pending.SentAt)
	blocked, err := repo.(service.VideoRelayQueueRepository).ClaimQueue(ctx)
	require.NoError(t, err)
	require.Nil(t, blocked)
	_, err = db.ExecContext(ctx, `UPDATE video_relay_tasks SET sent_at=clock_timestamp()-interval '31 minutes' WHERE task_id=$1`, legacy.TaskID)
	require.NoError(t, err)
	ticket, ok, err := repo.ClaimLookup(ctx, legacy.TaskID)
	require.NoError(t, err)
	require.True(t, ok)
	_, _, err = repo.Settle(ctx, ticket, service.VideoRelaySettlement{FailureReason: service.VideoRelayUnconfirmed})
	require.NoError(t, err)
	extra = task
	extra.TaskID = videoRelayFixtureID()
	extra.QueuedPayload = []byte(`{}`)
	require.ErrorIs(t, repo.Reserve(ctx, &extra), service.ErrVideoRelayQueueUnavailable)
	assertVideoRelayFunds(t, db, pending, 5, 5, 0)
	expireFixtureQueue(t, repo, db, task.SiteFingerprint)
	assertVideoRelayFunds(t, db, task, 10, 0, 0)
}

func TestVideoRelayQueueConcurrentHundredCap(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	other := NewVideoRelayRepository(videoRelayIndependentDB(t))
	task := newVideoRelayTask(t, 10, 0)
	for range 99 {
		a := task
		a.TaskID = videoRelayFixtureID()
		queuedFixture(t, repo, a, 0)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, writer := range []service.VideoRelayRepository{repo, other} {
		go func() {
			<-start
			a := task
			a.TaskID = videoRelayFixtureID()
			a.QueuedPayload = []byte(`{}`)
			results <- writer.Reserve(ctx, &a)
		}()
	}
	close(start)
	accepted := 0
	for range 2 {
		if err := <-results; err == nil {
			accepted++
		} else {
			require.ErrorIs(t, err, service.ErrVideoRelayQueueUnavailable)
		}
	}
	require.Equal(t, 1, accepted)
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND queued_payload IS NOT NULL`, task.SiteFingerprint).Scan(&count))
	require.Equal(t, 100, count)
	expireFixtureQueue(t, repo, integrationDB, task.SiteFingerprint)
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
}

func TestVideoRelayQueueActualHTTPAndFIFOAcrossConnections(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var posts, gets atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			n := posts.Add(1)
			if n == 1 {
				close(entered)
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
			}
			_, _ = fmt.Fprintf(w, `{"id":"fixture-queue-%d","status":"queued"}`, n)
			return
		}
		gets.Add(1)
		_, _ = io.WriteString(w, `{"id":"fixture-queue-1","status":"queued"}`)
	}))
	t.Cleanup(func() { unblock(); provider.Close() })
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-fifo-fixture")
	_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=2 WHERE id=$1", task.UserID)
	require.NoError(t, err)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	one := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	two := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	id := func(resp *httptest.ResponseRecorder) string {
		require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
		var r struct{ ID, Status string }
		require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &r))
		require.Equal(t, service.VideoRelayStatusQueued, r.Status)
		return r.ID
	}
	first, second := id(one), id(two)
	require.Zero(t, posts.Load())
	queue := repo.(service.VideoRelayQueueRepository)
	claim, err := queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, first, claim.TaskID)
	db2 := videoRelayIndependentDB(t)
	repo2 := NewVideoRelayRepository(db2)
	queue2 := repo2.(service.VideoRelayQueueRepository)
	next, err := queue2.ClaimQueue(ctx)
	require.NoError(t, err)
	require.Nil(t, next, "a live head lease cannot be skipped")
	finished := make(chan struct{})
	go func() { router.tracker.ProcessQueueClaim(ctx, claim); close(finished) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("sender never reached isolated provider")
	}
	for _, id := range []string{first, second} {
		result := videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos/"+id, "")
		require.Equal(t, http.StatusOK, result.Code)
		require.Contains(t, result.Body.String(), service.VideoRelayStatusQueued)
		_ = videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos/"+id+"/content", "")
	}
	require.Zero(t, gets.Load(), "waiting and in-flight no-number tasks cannot poll upstream")
	next, err = queue2.ClaimQueue(ctx)
	require.NoError(t, err)
	require.Nil(t, next, "a durable unresolved send still blocks its queue")
	unblock()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("sender did not settle its evidence")
	}
	known := videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos/"+first, "")
	require.Equal(t, http.StatusOK, known.Code)
	require.EqualValues(t, 1, gets.Load(), "a reliable task ID may be checked immediately")
	next, err = queue2.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, next)
	require.Equal(t, second, next.TaskID)
	fresh := newVideoRelayAuditRouterWithRedis(t, db2, repo2, router.redis)
	fresh.tracker.ProcessQueueClaim(ctx, next)
	require.EqualValues(t, 2, posts.Load())
	router.tracker.ProcessQueueClaim(ctx, claim)
	require.EqualValues(t, 2, posts.Load(), "stale worker cannot replay a durable authorization")
	for _, id := range []string{first, second} {
		var clear bool
		require.NoError(t, db2.QueryRowContext(ctx, "SELECT queued_payload IS NULL FROM video_relay_tasks WHERE task_id=$1", id).Scan(&clear))
		require.True(t, clear)
	}
}

type queueReserveLostReply struct {
	service.VideoRelayRepository
	committed bool
	readFails bool
	reads     atomic.Int32
}

func (r *queueReserveLostReply) Reserve(ctx context.Context, task *service.VideoRelayTask) error {
	if err := r.VideoRelayRepository.Reserve(ctx, task); err != nil {
		return err
	}
	if r.committed {
		return service.ErrVideoRelayReserveUncertain
	}
	return errors.New("fixture expected the database to roll back")
}
func (r *queueReserveLostReply) Get(ctx context.Context, id string, user, key int64) (*service.VideoRelayTask, error) {
	r.reads.Add(1)
	if r.readFails {
		return nil, errors.New("fixture read failed")
	}
	return r.VideoRelayRepository.Get(ctx, id, user, key)
}

type queueCacheProbe struct {
	balanceKey, authKey, authDigest            string
	balanceDeletes, authDeletes, authPublishes atomic.Int32
	beforeBalanceDelete                        func(context.Context)
}

func (h *queueCacheProbe) DialHook(next redis.DialHook) redis.DialHook { return next }
func (h *queueCacheProbe) inspect(ctx context.Context, cmd redis.Cmder) {
	args := cmd.Args()
	if len(args) < 2 {
		return
	}
	switch cmd.Name() {
	case "del":
		for _, a := range args[1:] {
			k := fmt.Sprint(a)
			if h.balanceKey != "" && strings.HasSuffix(k, h.balanceKey) {
				h.balanceDeletes.Add(1)
				if h.beforeBalanceDelete != nil {
					h.beforeBalanceDelete(ctx)
				}
			}
			if h.authKey != "" && strings.HasSuffix(k, h.authKey) {
				h.authDeletes.Add(1)
			}
		}
	case "publish":
		if len(args) > 2 && fmt.Sprint(args[1]) == authCacheInvalidateChannel && fmt.Sprint(args[2]) == h.authDigest {
			h.authPublishes.Add(1)
		}
	}
}
func (h *queueCacheProbe) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error { h.inspect(ctx, cmd); return next(ctx, cmd) }
}
func (h *queueCacheProbe) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		for _, cmd := range cmds {
			h.inspect(ctx, cmd)
		}
		return next(ctx, cmds)
	}
}

func TestVideoRelayQueueAcceptanceUncertainReturnsOriginalNumber(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		committed, failRead, free bool
	}{{"positive committed", true, false, false}, {"positive read fails", true, true, false}, {"zero read fails", true, true, true}, {"real commit rollback", false, false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			setupVideoRelayAuditRoute(t, task, "https://queue-fixture.invalid", "fixture-only")
			if tc.free {
				_, err := integrationDB.ExecContext(ctx, "UPDATE groups SET video_rate_multiplier=0 WHERE id=$1", task.GroupID)
				require.NoError(t, err)
				task.HoldAmount = 0
			}
			if !tc.committed {
				// Deferred constraint runs at the real COMMIT, after the
				// wallet UPDATE and INSERT. SQLSTATE 23514 proves rollback.
				_, err := integrationDB.ExecContext(ctx, `CREATE FUNCTION fixture_video_queue_commit_reject() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'fixture commit rollback' USING ERRCODE='23514'; END; $$`)
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := integrationDB.ExecContext(ctx, `DROP FUNCTION IF EXISTS fixture_video_queue_commit_reject()`)
					require.NoError(t, err)
				})
				_, err = integrationDB.ExecContext(ctx, fmt.Sprintf(`CREATE CONSTRAINT TRIGGER fixture_video_queue_commit_reject AFTER INSERT ON video_relay_tasks DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.user_id=%d) EXECUTE FUNCTION fixture_video_queue_commit_reject()`, task.UserID))
				require.NoError(t, err)
				t.Cleanup(func() {
					_, err := integrationDB.ExecContext(ctx, `DROP TRIGGER IF EXISTS fixture_video_queue_commit_reject ON video_relay_tasks`)
					require.NoError(t, err)
				})
			}
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			underlying := NewVideoRelayRepository(integrationDB)
			repo := &queueReserveLostReply{VideoRelayRepository: underlying, committed: tc.committed, readFails: tc.failRead}
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			sum := sha256.Sum256([]byte(key.Key))
			digest := hex.EncodeToString(sum[:])
			probe := &queueCacheProbe{balanceKey: billingBalanceKey(task.UserID), authKey: apiKeyAuthCacheKey(digest), authDigest: digest}
			router.redis.AddHook(probe)
			wallet := NewBillingCache(router.redis)
			authCache := NewAPIKeyCache(router.redis)
			require.NoError(t, wallet.SetUserBalance(ctx, task.UserID, 10))
			require.NoError(t, authCache.SetAuthCache(ctx, digest, &service.APIKeyAuthCacheEntry{NotFound: true}, time.Minute))
			response := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			var count int
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&count))
			expectedInvalidations := 0
			if tc.committed && !tc.free {
				expectedInvalidations = 1
			}
			require.EqualValues(t, expectedInvalidations, probe.balanceDeletes.Load())
			require.EqualValues(t, expectedInvalidations, probe.authDeletes.Load())
			require.EqualValues(t, expectedInvalidations, probe.authPublishes.Load())
			require.EqualValues(t, expectedInvalidations, router.authLists.Load())
			if expectedInvalidations == 0 {
				balance, err := wallet.GetUserBalance(ctx, task.UserID)
				require.NoError(t, err)
				require.Equal(t, 10.0, balance)
				_, err = authCache.GetAuthCache(ctx, digest)
				require.NoError(t, err)
			} else {
				_, err := wallet.GetUserBalance(ctx, task.UserID)
				require.ErrorIs(t, err, redis.Nil)
				_, err = authCache.GetAuthCache(ctx, digest)
				require.ErrorIs(t, err, redis.Nil)
			}
			if !tc.committed {
				require.Equal(t, http.StatusServiceUnavailable, response.Code)
				require.Zero(t, count)
				require.Zero(t, repo.reads.Load())
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
				return
			}
			require.Equal(t, 1, count)
			require.EqualValues(t, 1, repo.reads.Load())
			if tc.failRead {
				require.Equal(t, http.StatusServiceUnavailable, response.Code)
				require.Contains(t, response.Body.String(), "受理结果不确定")
				require.NotContains(t, response.Body.String(), "未扣费")
			} else {
				require.Equal(t, http.StatusOK, response.Code)
			}
			id := regexp.MustCompile(`video_[0-9a-f]{32}`).FindString(response.Body.String())
			require.True(t, service.ValidVideoRelayTaskID(id))
			stored, err := underlying.Get(ctx, id, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Nil(t, stored.SentAt)
			require.Equal(t, service.VideoRelayHeld, stored.BillingState)
			task.TaskID = id
			require.Equal(t, task.HoldAmount, stored.HoldAmount)
			assertVideoRelayFunds(t, integrationDB, task, 10-task.HoldAmount, task.HoldAmount, 0)
			expireFixtureQueue(t, underlying, integrationDB, stored.SiteFingerprint)
		})
	}
}

func TestVideoRelayQueueFinalSnapshotRejectsConcurrentNonKeyChange(t *testing.T) {
	for _, change := range []string{"status='disabled'", "concurrency=concurrency+1", "restrict_public_groups=true", "ip_whitelist='[\"192.0.2.5\"]'::jsonb", "ip_blacklist='[\"192.0.2.6\"]'::jsonb"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			setupVideoRelayAuditRoute(t, task, "https://fixture.invalid", "queue-current-permission")
			db2 := videoRelayIndependentDB(t)
			repo := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			queue := repo.(service.VideoRelayQueueRepository)
			claim, err := queue.ClaimQueue(ctx)
			require.NoError(t, err)
			require.NotNil(t, claim)
			task.TaskID = claim.TaskID
			// The authorization read owns KEY SHARE, not a balance-writing lock.
			// Both a wallet non-key UPDATE and the permission update can commit.
			_, err = queue.AcquireQueueSend(ctx, claim, func(sources *service.VideoRelayQueueSources) error {
				update, cancel := context.WithTimeout(ctx, time.Second)
				defer cancel()
				_, err := db2.ExecContext(update, "UPDATE users SET balance=balance WHERE id=$1", task.UserID)
				require.NoError(t, err, "authorization must not lock out a balance update")
				if strings.HasPrefix(change, "ip_") {
					_, err = db2.ExecContext(update, "UPDATE api_keys SET "+change+" WHERE id=$1", task.APIKeyID)
				} else {
					_, err = db2.ExecContext(update, "UPDATE users SET "+change+" WHERE id=$1", task.UserID)
				}
				return err
			})
			require.ErrorIs(t, err, service.ErrVideoRelayQueueSourceChanged)
			current, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Nil(t, current.SentAt)
			require.Equal(t, service.VideoRelayHeld, current.BillingState)
			assertVideoRelayFunds(t, db2, task, 9.5, 0.5, 0)
			// Revoke explicitly before processing; the previous snapshot never grants.
			_, err = db2.ExecContext(ctx, "UPDATE users SET status='disabled' WHERE id=$1", task.UserID)
			require.NoError(t, err)
			router.tracker.ProcessQueueClaim(ctx, claim)
			current, err = repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayRefunded, current.BillingState)
			require.Nil(t, current.SentAt)
			require.Contains(t, service.VideoRelayTaskFailureMessage(current), "发送前权限或线路配置已变化")
			assertVideoRelayFunds(t, db2, task, 10, 0, 0)
		})
	}
}

type queuePauseAfterCommit struct {
	service.VideoRelayRepository
	committed chan string
	resume    chan struct{}
}

func (r *queuePauseAfterCommit) Reserve(ctx context.Context, task *service.VideoRelayTask) error {
	if err := r.VideoRelayRepository.Reserve(ctx, task); err != nil {
		return err
	}
	r.committed <- task.TaskID
	select {
	case <-r.resume:
		return nil
	case <-ctx.Done():
		return service.ErrVideoRelayReserveUncertain
	}
}

func TestVideoRelayQueueForegroundHandoffDoesNotRefundOwnSlot(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"handoff-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "handoff-queue-fixture")
	_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=1 WHERE id=$1", task.UserID)
	require.NoError(t, err)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	paused := &queuePauseAfterCommit{VideoRelayRepository: repo, committed: make(chan string, 1), resume: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(paused.resume) })
	defer resume()
	foreground := newVideoRelayAuditRouter(t, integrationDB, paused)
	responses := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		responses <- videoRelayAuditRequest(foreground, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	}()
	select {
	case task.TaskID = <-paused.committed:
	case <-time.After(5 * time.Second):
		t.Fatal("durable admission did not complete")
	}
	db2 := videoRelayIndependentDB(t)
	repo2 := NewVideoRelayRepository(db2)
	other := newVideoRelayAuditRouterWithRedis(t, db2, repo2, foreground.redis)
	claim, err := other.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	other.tracker.ProcessQueueClaim(ctx, claim)
	current, err := repo2.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	require.Nil(t, current.SentAt)
	require.NotNil(t, current.NextCheckAt)
	require.WithinDuration(t, current.CreatedAt.Add(30*time.Second), *current.NextCheckAt, time.Second)
	require.Zero(t, posts.Load())
	resume()
	select {
	case response := <-responses:
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("foreground acceptance did not return")
	}
	// Only the scheduling time changes in this fixture, not the original deadline.
	makeVideoRelayTaskDue(t, db2, task.TaskID)
	claim, err = other.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	other.tracker.ProcessQueueClaim(ctx, claim)
	require.EqualValues(t, 1, posts.Load())
	assertVideoRelayFunds(t, db2, task, 9.5, 0.5, 0)
}

func TestVideoRelayQueueMaturePersonalCapacityDoesNotBlockNextUser(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	second := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"personal-free-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "personal-busy-queue-fixture")
	_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=1 WHERE id IN ($1,$2)", task.UserID, second.UserID)
	require.NoError(t, err)
	keys := NewAPIKeyRepository(testEntClient(t), integrationDB)
	firstKey, err := keys.GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	secondKey := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: second.UserID, GroupID: &task.GroupID, Key: "second-queue-user-" + second.TaskID})
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	first := videoRelayAuditRequest(router, firstKey.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	last := videoRelayAuditRequest(router, secondKey.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	require.Equal(t, http.StatusOK, last.Code, last.Body.String())
	claim, err := router.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.UserID, claim.UserID)
	task.TaskID = claim.TaskID
	// Age the original stored acceptance rather than sleeping thirty seconds.
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '31 seconds',next_check_at=NULL WHERE task_id=$1", claim.TaskID)
	require.NoError(t, err)
	claim, err = router.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	slots := service.NewConcurrencyService(NewConcurrencyCache(router.redis, 1, 10))
	held, err := slots.AcquireUserSlot(ctx, task.UserID, 1)
	require.NoError(t, err)
	require.True(t, held.Acquired)
	defer held.ReleaseFunc()
	started := time.Now()
	router.tracker.ProcessQueueClaim(ctx, claim)
	require.GreaterOrEqual(t, time.Since(started), time.Second)
	refunded, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, refunded.BillingState)
	require.Contains(t, service.VideoRelayTaskFailureMessage(refunded), "并发额度已满")
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
	router.sendAccepted(t, last)
	require.EqualValues(t, 1, posts.Load())
}

func TestVideoRelayQueueClaimPlanWithConfirmedHistory(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	task := newVideoRelayTask(t, 10, 0)
	// Representative long confirmed history has no logical entry in the gate
	// index. All actual pending records use the real admission transaction.
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO video_relay_tasks(task_id,user_id,api_key_id,group_id,account_id,model,upstream_model,seconds,resolution,total_cost,hold_amount,rate_multiplier,
        upstream_site_fingerprint,upstream_credential_fingerprint,upstream_route_fingerprint,upstream_task_id,status,billing_state,sent_at,created_at,next_check_at)
        SELECT 'video_'||md5($1::text||':'||s::text),$2,$3,$4,$5,'history-fixture','history-fixture',5,'480p',0,0,0,$1,$6,$7,'history-'||s::text,'completed','charged',clock_timestamp()-interval '1 day',clock_timestamp()-interval '1 day',NULL
        FROM generate_series(1,3000) s`, task.SiteFingerprint, task.UserID, task.APIKeyID, task.GroupID, task.AccountID, task.CredentialFingerprint, task.RouteFingerprint)
	require.NoError(t, err)
	legacy := task
	legacy.TaskID = videoRelayFixtureID()
	require.NoError(t, repo.Reserve(ctx, &legacy))
	sent, err := repo.AcquireSend(ctx, &legacy)
	require.NoError(t, err)
	for range 100 {
		pending := task
		pending.TaskID = videoRelayFixtureID()
		queuedFixture(t, repo, pending, 0)
	}
	for _, blocked := range []bool{true, false} {
		if !blocked {
			_, err = repo.RecordSubmission(ctx, sent, "fixture-confirmed", "known-history-gate")
			require.NoError(t, err)
		}
		_, err = integrationDB.ExecContext(ctx, "ANALYZE video_relay_tasks")
		require.NoError(t, err)
		tx, err := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		var plan string
		err = tx.QueryRowContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+videoRelayClaimQueueSQL).Scan(&plan)
		rollbackErr := tx.Rollback()
		require.NoError(t, err)
		require.NoError(t, rollbackErr)
		t.Logf("actual queue claim execution plan (blocked=%v): %s", blocked, plan)
		require.Contains(t, plan, "video_relay_tasks_unresolved_send_idx", "repeated gate check must not scan all confirmed history")
		require.Contains(t, plan, "video_relay_tasks_pending_queue_idx")
	}
	expireFixtureQueue(t, repo, integrationDB, task.SiteFingerprint)
}

func TestVideoRelayQueueUsesActualAuthenticatedIPPolicy(t *testing.T) {
	for _, acl := range []bool{true, false} {
		t.Run(fmt.Sprint(acl), func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				_, _ = io.WriteString(w, `{"id":"ip-fixture-provider","status":"queued"}`)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "queue-ip-policy")
			if acl {
				_, err := integrationDB.ExecContext(ctx, "UPDATE api_keys SET ip_whitelist='[\"192.0.2.1\"]'::jsonb WHERE id=$1", task.APIKeyID)
				require.NoError(t, err)
			}
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			underlying := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, underlying)
			router.cfg.SetForwardedClientIPSettings(false, []string{"X-Fixture-Original-Source"})
			actualAuthThenChange := gin.New()
			require.NoError(t, actualAuthThenChange.SetTrustedProxies(nil))
			actualAuthThenChange.Use(middleware.SessionBindingContext(router.cfg))
			actualAuthThenChange.POST("/v1/videos", router.auth, func(c *gin.Context) {
				// The real ACL has already accepted this request, but the
				// handler has not yet encoded its original policy snapshot.
				router.cfg.SetForwardedClientIPSettings(true, []string{"X-Fixture-Changed-Source"})
				router.cfg.Server.TrustedProxiesConfigured = true
				router.cfg.Server.TrustedProxies = []string{"127.0.0.1/32"}
				require.NoError(t, actualAuthThenChange.SetTrustedProxies(router.cfg.Server.TrustedProxies))
				c.Next()
			}, router.submit)
			accepted := videoRelayAuditRequest(actualAuthThenChange, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			require.Zero(t, posts.Load())
			router.sendAccepted(t, accepted)
			var result struct{ ID string }
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &result))
			task.TaskID = result.ID
			stored, err := underlying.Get(ctx, result.ID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			if acl {
				require.Nil(t, stored.SentAt)
				require.Equal(t, service.VideoRelayRefunded, stored.BillingState)
				require.Zero(t, posts.Load())
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			} else {
				require.NotNil(t, stored.SentAt)
				require.EqualValues(t, 1, posts.Load())
				assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
			}
		})
	}
}

type queueGrantProbe struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	after    func(error)
	attempts int
}

func (r *queueGrantProbe) AcquireQueueSend(ctx context.Context, claim *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	r.attempts++
	sent, err := r.VideoRelayQueueRepository.AcquireQueueSend(ctx, claim, authorize)
	if r.after != nil {
		r.after(err)
	}
	return sent, err
}
func TestVideoRelayQueueRealSourceLockConflictRetriesWithoutHoldingLocks(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"lock-fixture-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-lock-fixture")
	db2 := videoRelayIndependentDB(t)
	lock, err := db2.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = lock.Rollback() }()
	_, err = lock.ExecContext(ctx, "UPDATE accounts SET concurrency=concurrency WHERE id=$1", task.AccountID)
	require.NoError(t, err)
	underlying := NewVideoRelayRepository(integrationDB)
	repo := &queueGrantProbe{VideoRelayRepository: underlying, VideoRelayQueueRepository: underlying.(service.VideoRelayQueueRepository)}
	// Admission needs a fresh account read but not a row lock; the concurrent
	// account writer does not grant a sender permission until it releases.
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	repo.after = func(err error) {
		if repo.attempts == 1 {
			require.ErrorIs(t, err, service.ErrVideoRelayQueueSourceChanged)
			require.NoError(t, lock.Commit())
			require.Zero(t, posts.Load())
		}
	}
	start := time.Now()
	router.sendAccepted(t, accepted)
	require.GreaterOrEqual(t, time.Since(start), time.Second)
	require.Equal(t, 2, repo.attempts)
	require.EqualValues(t, 1, posts.Load())
}

func TestVideoRelayQueueAccountCapacityPreservesHoldAndFixedRoute(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"account-capacity-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-account-capacity")
	_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET concurrency=1 WHERE id=$1", task.AccountID)
	require.NoError(t, err)
	shared := testRedis(t)
	slots := service.NewConcurrencyService(NewConcurrencyCache(shared, 1, 10))
	held, err := slots.AcquireAccountSlot(ctx, task.AccountID, 1)
	require.NoError(t, err)
	require.True(t, held.Acquired)
	release := sync.OnceFunc(held.ReleaseFunc)
	defer release()
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouterWithRedis(t, integrationDB, repo, shared)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	router.sendAccepted(t, accepted)
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	task.TaskID = response.ID
	current, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Nil(t, current.SentAt)
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
	release()
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	router.sendAccepted(t, accepted)
	require.EqualValues(t, 1, posts.Load())
}

type queueLostGrantIdentity struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	mismatch bool
}

func (r *queueLostGrantIdentity) AcquireQueueSend(ctx context.Context, claim *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	sent, err := r.VideoRelayQueueRepository.AcquireQueueSend(ctx, claim, authorize)
	if err != nil {
		return sent, err
	}
	if !r.mismatch {
		return nil, service.ErrVideoRelayGrantUncertain
	}
	invalid := *sent
	other := sent.SentAt.Add(time.Second)
	invalid.SentAt = &other
	return &invalid, service.ErrVideoRelayGrantUncertain
}
func TestVideoRelayQueueUnknownGrantIdentityNeverRefundsAsNotSent(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(fmt.Sprint(mismatch), func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "queue-unproved-mark")
			underlying := NewVideoRelayRepository(integrationDB)
			repo := &queueLostGrantIdentity{VideoRelayRepository: underlying, VideoRelayQueueRepository: underlying.(service.VideoRelayQueueRepository), mismatch: mismatch}
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			router.sendAccepted(t, accepted)
			var response struct{ ID string }
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
			task.TaskID = response.ID
			current, err := underlying.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.NotNil(t, current.SentAt)
			require.Equal(t, service.VideoRelayHeld, current.BillingState)
			require.Empty(t, current.FailureReason)
			require.Zero(t, posts.Load())
			assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
			next, err := router.queue.ClaimQueue(ctx)
			require.NoError(t, err)
			require.Nil(t, next, "a durable ambiguous mark is never a pending send")
			// Only the existing confirmation deadline may settle this unknown order.
			_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET sent_at=clock_timestamp()-interval '31 minutes' WHERE task_id=$1", task.TaskID)
			require.NoError(t, err)
			ticket, ok, err := underlying.ClaimLookup(ctx, task.TaskID)
			require.NoError(t, err)
			require.True(t, ok)
			final, _, err := underlying.Settle(ctx, ticket, service.VideoRelaySettlement{FailureReason: service.VideoRelayUnconfirmed})
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayUnconfirmed, final.FailureReason)
			assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
		})
	}
}

func TestVideoRelayQueueDeletedProxyDoesNotBecomeDirectOrUsable(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"proxy-restored-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-proxy-fixture")
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	endpoint, err := url.Parse(provider.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(endpoint.Port())
	require.NoError(t, err)
	proxy := mustCreateProxy(t, testEntClient(t), &service.Proxy{Name: "queue-soft-deleted-proxy", Host: endpoint.Hostname(), Port: port, Protocol: "http"})
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET proxy_id=$1 WHERE id=$2", proxy.ID, task.AccountID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE proxies SET deleted_at=clock_timestamp() WHERE id=$1", proxy.ID)
	require.NoError(t, err)
	router.sendAccepted(t, accepted)
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	task.TaskID = response.ID
	current, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Nil(t, current.SentAt)
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET proxy_id=NULL WHERE id=$1", task.AccountID)
	require.NoError(t, err)
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	router.sendAccepted(t, accepted)
	require.EqualValues(t, 1, posts.Load())
}

func TestVideoRelayQueuePermanentAccountErrorAndPersonalBlockDoNotBlockOtherUser(t *testing.T) {
	for _, permanent := range []bool{true, false} {
		t.Run(fmt.Sprint(permanent), func(t *testing.T) {
			ctx := context.Background()
			first := newVideoRelayTask(t, 10, 0.5)
			second := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				_, _ = io.WriteString(w, `{"id":"next-healthy-provider","status":"queued"}`)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, first, provider.URL, "queue-customer-block-fixture")
			setupVideoRelayAuditRoute(t, second, provider.URL, "queue-customer-block-fixture")
			keys := NewAPIKeyRepository(testEntClient(t), integrationDB)
			key1, err := keys.GetByID(ctx, first.APIKeyID)
			require.NoError(t, err)
			key2, err := keys.GetByID(ctx, second.APIKeyID)
			require.NoError(t, err)
			if !permanent {
				key2 = mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: second.UserID, GroupID: &first.GroupID, Key: "queue-personal-block-" + second.TaskID})
			}
			repo := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			a := videoRelayAuditRequest(router, key1.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			b := videoRelayAuditRequest(router, key2.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, a.Code, a.Body.String())
			require.Equal(t, http.StatusOK, b.Code, b.Body.String())
			if permanent {
				_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET status='error',schedulable=false WHERE id=$1", first.AccountID)
				require.NoError(t, err)
			} else {
				blocks := service.NewUserAccountBlockService(NewUserAccountBlockCache(router.redis), service.NewSettingService(NewSettingRepository(testEntClient(t)), router.cfg))
				router.gateway.SetUserAccountBlockService(blocks)
				_, err = blocks.Block(ctx, first.UserID, first.AccountID)
				require.NoError(t, err)
			}
			router.sendAccepted(t, a)
			var response struct{ ID string }
			require.NoError(t, json.Unmarshal(a.Body.Bytes(), &response))
			first.TaskID = response.ID
			refunded, err := repo.Get(ctx, first.TaskID, first.UserID, first.APIKeyID)
			require.NoError(t, err)
			require.Nil(t, refunded.SentAt)
			require.Equal(t, service.VideoRelayRefunded, refunded.BillingState)
			require.Zero(t, posts.Load())
			assertVideoRelayFunds(t, integrationDB, first, 10, 0, 0)
			router.sendAccepted(t, b)
			require.EqualValues(t, 1, posts.Load())
		})
	}
}

func TestVideoRelayQueueRedisFailureDoesNotSendOrRefund(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"redis-restored-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-redis-fixture")
	_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=1 WHERE id=$1", task.UserID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	front := newVideoRelayAuditRouter(t, integrationDB, repo)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	accepted := videoRelayAuditRequest(front, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	task.TaskID = response.ID
	disconnected := redis.NewClient(&redis.Options{Network: "unix", Addr: filepath.Join(t.TempDir(), "unavailable.sock"), MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
	defer disconnected.Close()
	require.Error(t, disconnected.Ping(ctx).Err())
	sender := newVideoRelayAuditRouterWithRedis(t, integrationDB, repo, disconnected)
	sender.sendAccepted(t, accepted)
	waiting, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayHeld, waiting.BillingState)
	require.Nil(t, waiting.SentAt)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	front.sendAccepted(t, accepted)
	require.EqualValues(t, 1, posts.Load())
}

func TestVideoRelayQueueTemporaryUserCapacityRecoversOnShortRecheck(t *testing.T) {
	for _, mature := range []bool{false, true} {
		t.Run(fmt.Sprint(mature), func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				_, _ = io.WriteString(w, `{"id":"user-short-recheck-provider","status":"queued"}`)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "queue-short-recheck")
			_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=1 WHERE id=$1", task.UserID)
			require.NoError(t, err)
			underlying := NewVideoRelayRepository(integrationDB)
			probe := &queueGrantProbe{VideoRelayRepository: underlying, VideoRelayQueueRepository: underlying.(service.VideoRelayQueueRepository)}
			router := newVideoRelayAuditRouter(t, integrationDB, probe)
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			var response struct{ ID string }
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
			task.TaskID = response.ID
			if mature {
				_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '31 seconds' WHERE task_id=$1", task.TaskID)
				require.NoError(t, err)
			}
			slots := service.NewConcurrencyService(NewConcurrencyCache(router.redis, 1, 10))
			held, err := slots.AcquireUserSlot(ctx, task.UserID, 1)
			require.NoError(t, err)
			require.True(t, held.Acquired)
			release := sync.OnceFunc(held.ReleaseFunc)
			defer release()
			probe.after = func(err error) {
				if probe.attempts == 1 {
					require.ErrorIs(t, err, service.ErrVideoRelayQueueUserBusy)
					require.Zero(t, posts.Load())
					release()
				}
			}
			router.sendAccepted(t, accepted)
			require.Equal(t, 2, probe.attempts)
			require.EqualValues(t, 1, posts.Load())
			assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
		})
	}
}

func TestVideoRelayQueueForegroundReleasePrecedesSlowCacheInvalidation(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		_, _ = io.WriteString(w, `{"id":"slow-cache-provider","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-cache-handoff")
	_, err := integrationDB.ExecContext(ctx, "UPDATE users SET concurrency=1 WHERE id=$1", task.UserID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	front := newVideoRelayAuditRouter(t, integrationDB, repo)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	front.redis.AddHook(&queueCacheProbe{balanceKey: billingBalanceKey(task.UserID), beforeBalanceDelete: func(ctx context.Context) {
		close(entered)
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}})
	responses := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		responses <- videoRelayAuditRequest(front, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("foreground did not reach original cache invalidation")
	}
	otherDB := videoRelayIndependentDB(t)
	other := newVideoRelayAuditRouterWithRedis(t, otherDB, NewVideoRelayRepository(otherDB), front.redis)
	claim, err := other.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.UserID, claim.UserID)
	task.TaskID = claim.TaskID
	other.tracker.ProcessQueueClaim(ctx, claim)
	require.EqualValues(t, 1, posts.Load(), "sender must acquire the real shared user slot before the slow response returns")
	select {
	case <-responses:
		t.Fatal("acceptance unexpectedly returned before the blocked cache call")
	default:
	}
	release()
	select {
	case response := <-responses:
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	case <-time.After(5 * time.Second):
		t.Fatal("acceptance did not return")
	}
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
}

func TestVideoRelayQueueCurrentSourceRevocationAndDeletionPriority(t *testing.T) {
	for _, change := range []string{"key-disabled", "key-expired", "key-group-changed", "group-permission", "account-unbound", "credential-changed", "specification-changed", "channel-restriction", "expired-and-key-deleted", "expired-and-user-deleted", "expired-and-account-deleted"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			task := newVideoRelayTask(t, 10, 0.5)
			var posts atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, task, provider.URL, "queue-revocation-fixture")
			repo := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
			var output struct{ ID string }
			require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &output))
			task.TaskID = output.ID
			reason := service.VideoRelayNotSent
			switch change {
			case "key-disabled":
				_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET status='disabled' WHERE id=$1", task.APIKeyID)
			case "key-expired":
				_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1", task.APIKeyID)
			case "key-group-changed":
				other := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "queue-new-group-" + task.TaskID, Platform: service.PlatformOpenAI})
				_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET group_id=$1 WHERE id=$2", other.ID, task.APIKeyID)
			case "group-permission":
				_, err = integrationDB.ExecContext(ctx, "UPDATE groups SET allow_image_generation=false WHERE id=$1", task.GroupID)
			case "account-unbound":
				_, err = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", task.AccountID, task.GroupID)
			case "credential-changed":
				_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=jsonb_set(credentials,'{api_key}','"other-fixture"'::jsonb) WHERE id=$1`, task.AccountID)
			case "specification-changed":
				_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_videos,resolutions}','["720p"]'::jsonb) WHERE id=$1`, task.AccountID)
			case "channel-restriction":
				err = NewChannelRepository(integrationDB).Create(ctx, &service.Channel{Name: "queue-restrict-" + task.TaskID, Status: service.StatusActive, RestrictModels: true, BillingModelSource: service.BillingModelSourceRequested, GroupIDs: []int64{task.GroupID}, ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"other-model"}, BillingMode: service.BillingModeVideo}}})
			case "expired-and-key-deleted":
				reason = service.VideoRelayAPIKeyDeleted
				_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET deleted_at=clock_timestamp() WHERE id=$1", task.APIKeyID)
			case "expired-and-user-deleted":
				reason = service.VideoRelayUserDeleted
				_, err = integrationDB.ExecContext(ctx, "UPDATE users SET deleted_at=clock_timestamp() WHERE id=$1", task.UserID)
			case "expired-and-account-deleted":
				reason = service.VideoRelayAccountDeleted
				_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET deleted_at=clock_timestamp() WHERE id=$1", task.AccountID)
			}
			require.NoError(t, err)
			if strings.HasPrefix(change, "expired-") {
				_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '11 minutes' WHERE task_id=$1", task.TaskID)
				require.NoError(t, err)
			}
			router.sendAccepted(t, accepted)
			require.Zero(t, posts.Load())
			final, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayRefunded, final.BillingState)
			require.Equal(t, reason, final.FailureReason)
			require.Nil(t, final.SentAt)
			assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
		})
	}
}

func TestVideoRelayQueueDatabaseRejectsInvalidPayloadState(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 5)
	repo := NewVideoRelayRepository(integrationDB)
	oversized := task
	oversized.QueuedPayload = make([]byte, 65537)
	require.Error(t, repo.Reserve(ctx, &oversized))
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
	require.NoError(t, repo.Reserve(ctx, &task))
	_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_payload=$1 WHERE task_id=$2`, oversized.QueuedPayload, task.TaskID)
	require.Error(t, err)
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_payload=$1 WHERE task_id=$2`, []byte(`{}`), task.TaskID)
	require.Error(t, err)
	_, _, err = repo.Settle(ctx, sent, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
	require.NoError(t, err)
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
}

type queueLifecycleRepo struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	tracked    atomic.Bool
	startAfter <-chan struct{}
}

func (r *queueLifecycleRepo) ClaimDue(ctx context.Context) (*service.VideoRelayTask, error) {
	if !r.tracked.CompareAndSwap(false, true) {
		return nil, nil
	}
	select {
	case <-r.startAfter:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return r.VideoRelayRepository.ClaimDue(ctx)
}

func TestVideoRelayQueueSlowPOSTDoesNotBlockTrackingAndStopDoesNotReplay(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	entered, canceled := make(chan struct{}), make(chan struct{})
	forceRelease := make(chan struct{})
	release := sync.OnceFunc(func() { close(forceRelease) })
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if posts.Add(1) == 1 {
			_, _ = io.Copy(io.Discard, r.Body)
			close(entered)
			select {
			case <-r.Context().Done():
				close(canceled)
			case <-forceRelease:
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer provider.Close()
	defer release()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-shutdown-fixture")
	trackedGET := make(chan struct{}, 1)
	knownProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trackedGET <- struct{}{}
		_, _ = io.WriteString(w, `{"id":"tracking-fixture-video","status":"completed","delivery_status":"ready"}`)
	}))
	defer knownProvider.Close()
	known, _, _ := newTrackingVideoRelayFixture(t, knownProvider.URL, time.Minute)
	_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET next_check_at='1900-01-01 00:00 UTC' WHERE task_id=$1", known.TaskID)
	require.NoError(t, err)
	underlying := NewVideoRelayRepository(integrationDB)
	repo := &queueLifecycleRepo{VideoRelayRepository: underlying, VideoRelayQueueRepository: underlying.(service.VideoRelayQueueRepository), startAfter: entered}
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	task.TaskID = response.ID
	router.tracker.Start()
	defer func() { release(); router.tracker.Stop() }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("sender did not start the isolated POST")
	}
	select {
	case <-trackedGET:
	case <-time.After(5 * time.Second):
		t.Fatal("the slow POST prevented the original tracker from fetching status")
	}
	require.Eventually(t, func() bool {
		current, err := underlying.Get(ctx, known.TaskID, known.UserID, known.APIKeyID)
		return err == nil && current.BillingState == service.VideoRelayCharged
	}, 5*time.Second, 50*time.Millisecond)
	select {
	case <-canceled:
		t.Fatal("POST was not still blocked when the original tracker settled")
	default:
	}
	stopped := make(chan struct{})
	go func() { router.tracker.Stop(); close(stopped) }()
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not cancel the in-flight request")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not wait for evidence cleanup and workers")
	}
	current, err := underlying.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.NotNil(t, current.SentAt)
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	require.EqualValues(t, 1, posts.Load())
	next, err := router.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.Nil(t, next, "a canceled but durably marked POST cannot be replayed")
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
}

type queueAdmissionProbe struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	attempted []int64
}

func (r *queueAdmissionProbe) Reserve(ctx context.Context, task *service.VideoRelayTask) error {
	r.attempted = append(r.attempted, task.AccountID)
	return r.VideoRelayRepository.Reserve(ctx, task)
}

func TestVideoRelayQueueRealAdmissionReselectsPricedRouteAndExhaustionIs503(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0)
	var posts atomic.Int32
	bodySeen := make(chan map[string]any, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		bodySeen <- body
		_, _ = io.WriteString(w, `{"id":"queue-chosen-alternate","status":"queued"}`)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "queue-primary-fixture")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	credentials := func(bearer string, seconds int, cost float64) map[string]any {
		return map[string]any{"base_url": provider.URL, "api_key": bearer, "openai_capabilities": []string{"videos"}, "model_mapping": map[string]any{task.Model: task.UpstreamModel}, "openai_videos": map[string]any{"resolutions": []string{"480p"}, "min_seconds": seconds, "max_seconds": seconds, "default_seconds": seconds, "cost_rules": []map[string]any{{"resolution": "480p", "min_seconds": seconds, "max_seconds": seconds, "unit": "per_item", "price": cost}}}}
	}
	first, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	first.Priority = 1
	first.Credentials = credentials("queue-primary-fixture", 5, 0.2)
	require.NoError(t, accounts.Update(ctx, first))
	alias := mustCreateAccount(t, client, &service.Account{Name: "queue-alias-" + task.TaskID, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Priority: 2, Credentials: credentials("queue-primary-fixture", 5, 0.4)})
	alternate := mustCreateAccount(t, client, &service.Account{Name: "queue-alternate-" + task.TaskID, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Priority: 3, Credentials: credentials("queue-alternate-fixture", 10, 0.7)})
	require.NoError(t, accounts.BindGroups(ctx, alias.ID, []int64{task.GroupID}))
	require.NoError(t, accounts.BindGroups(ctx, alternate.ID, []int64{task.GroupID}))
	underlying := NewVideoRelayRepository(integrationDB)
	queue := underlying.(service.VideoRelayQueueRepository)
	// Fill the true first queue. A previously held unresolved marker prevents
	// dispatching it during the test, but does not reject its legal admissions.
	task.SiteFingerprint = fixtureVideoRelayFingerprint(provider.URL + "/v1/videos")
	task.CredentialFingerprint = fixtureVideoRelayFingerprint("queue-primary-fixture")
	task.RouteFingerprint = fixtureVideoRelayFingerprint(task.SiteFingerprint, task.CredentialFingerprint)
	prior := task
	prior.TaskID = videoRelayFixtureID()
	require.NoError(t, underlying.Reserve(ctx, &prior))
	marked, err := underlying.AcquireSend(ctx, &prior)
	require.NoError(t, err)
	for range 100 {
		pending := task
		pending.TaskID = videoRelayFixtureID()
		queuedFixture(t, underlying, pending, 0)
	}
	probe := &queueAdmissionProbe{VideoRelayRepository: underlying, VideoRelayQueueRepository: queue}
	router := newVideoRelayAuditRouter(t, integrationDB, probe)
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	const prompt = `{"model":"video-public","prompt":"choose actual price and route"}`
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", prompt)
	require.Equal(t, http.StatusOK, accepted.Code, accepted.Body.String())
	require.Zero(t, posts.Load())
	require.Equal(t, []int64{first.ID, alternate.ID}, probe.attempted, "same-credential alias must not repeat the real reject transaction")
	var response struct{ ID string }
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &response))
	actual, err := underlying.Get(ctx, response.ID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, alternate.ID, actual.AccountID)
	require.Equal(t, 10, actual.Seconds)
	require.Equal(t, 1.0, actual.HoldAmount)
	require.NotNil(t, actual.UpstreamCost)
	require.Equal(t, 0.7, *actual.UpstreamCost)
	assertVideoRelayFunds(t, integrationDB, *actual, 9, 1, 0)
	router.sendAccepted(t, accepted)
	require.EqualValues(t, 1, posts.Load())
	require.Len(t, bodySeen, 1)
	require.Equal(t, "10", (<-bodySeen)["seconds"])
	// The alternate queue can now also contain an old non-held unresolved
	// marker. The original gate must reject new admissions there before hold.
	old := *actual
	old.TaskID = videoRelayFixtureID()
	old.HoldAmount = 0
	require.NoError(t, underlying.Reserve(ctx, &old))
	unknown, err := underlying.AcquireSend(ctx, &old)
	require.NoError(t, err)
	_, err = underlying.RecordSubmission(ctx, unknown, "original-unconfirmed-fixture", "")
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET sent_at=clock_timestamp()-interval '31 minutes' WHERE task_id=$1", old.TaskID)
	require.NoError(t, err)
	ticket, ok, err := underlying.ClaimLookup(ctx, old.TaskID)
	require.NoError(t, err)
	require.True(t, ok)
	_, _, err = underlying.Settle(ctx, ticket, service.VideoRelaySettlement{FailureReason: service.VideoRelayUnconfirmed})
	require.NoError(t, err)
	var before, after int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&before))
	probe.attempted = nil
	denied := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", prompt)
	require.Equal(t, http.StatusServiceUnavailable, denied.Code, denied.Body.String())
	require.Contains(t, denied.Body.String(), "No video route is available")
	require.Equal(t, []int64{first.ID, alternate.ID}, probe.attempted)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&after))
	require.Equal(t, before, after)
	require.EqualValues(t, 1, posts.Load())
	assertVideoRelayFunds(t, integrationDB, *actual, 9, 1, 0)
	expireFixtureQueue(t, underlying, integrationDB, task.SiteFingerprint)
	_, _, err = underlying.Settle(ctx, marked, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
	require.NoError(t, err)
}

func TestVideoRelayQueueCompositeAndOpenAIFixedChargeParity(t *testing.T) {
	ctx := context.Background()
	for _, platform := range []string{service.PlatformOpenAI, service.PlatformComposite} {
		t.Run(platform, func(t *testing.T) {
			upstreamID := "fixture-fixed-video-" + platform
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					_, _ = fmt.Fprintf(w, `{"id":%q,"status":"queued"}`, upstreamID)
					return
				}
				_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed","delivery_status":"ready"}`, upstreamID)
			}))
			defer provider.Close()
			fixture := newVideoRelayTask(t, 10, 0.5)
			setupVideoRelayAuditRoute(t, fixture, provider.URL, "fixture-fixed-"+platform)
			groups := NewGroupRepository(testEntClient(t), integrationDB)
			g, err := groups.GetByID(ctx, fixture.GroupID)
			require.NoError(t, err)
			g.Platform = platform
			price := 0.1
			g.ModelPricing[0].PerRequestPrice = nil
			g.ModelPricing[0].VideoRules = []service.VideoRelayPriceRule{{
				Resolution: "480p", MinSeconds: 5, MaxSeconds: 30,
				Unit: service.VideoRelayPricePerSecond, Price: &price,
			}}
			require.NoError(t, groups.Update(ctx, g))
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, fixture.APIKeyID)
			require.NoError(t, err)
			repo := NewVideoRelayRepository(integrationDB)
			h := newVideoRelayAuditRouter(t, integrationDB, repo)
			accepted := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			fixture.TaskID = inlineAcceptedID(t, accepted)
			current, err := repo.Get(ctx, fixture.TaskID, fixture.UserID, fixture.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, "0.50000000", current.HoldAmountText)
			assertVideoRelayFunds(t, integrationDB, fixture, 9.5, 0.5, 0)

			h.sendAccepted(t, accepted)
			current, err = repo.Get(ctx, fixture.TaskID, fixture.UserID, fixture.APIKeyID)
			require.NoError(t, err)
			require.NotNil(t, current.SentAt)
			makeVideoRelayTaskDue(t, integrationDB, current.TaskID)
			claim, err := repo.ClaimDue(ctx)
			require.NoError(t, err)
			require.NotNil(t, claim)
			require.Equal(t, current.TaskID, claim.TaskID)
			h.tracker.ProcessClaim(ctx, claim)
			current, err = repo.Get(ctx, fixture.TaskID, fixture.UserID, fixture.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayCharged, current.BillingState)
			require.NotNil(t, current.ChargedAmountText)
			require.Equal(t, "0.50000000", *current.ChargedAmountText)
			assertVideoRelayFunds(t, integrationDB, fixture, 9.5, 0, 1)
		})
	}
}
