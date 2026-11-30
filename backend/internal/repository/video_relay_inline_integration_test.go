//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func inlineReserveFixture(task service.VideoRelayTask, material string) service.VideoRelayTask {
	task.QueuedPayload = []byte(`{"format":2}`) // The repository stores bytes; sender validates the full manifest.
	task.QueuedInlinePayload = material
	return task
}

func requireInlineColumns(t *testing.T, db *sql.DB, id string, pending bool, size int64) {
	t.Helper()
	var actualPending bool
	var actualSize int64
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT queued_payload IS NOT NULL,COALESCE(octet_length(queued_inline_payload),0) FROM video_relay_tasks WHERE task_id=$1`, id).Scan(&actualPending, &actualSize))
	require.Equal(t, pending, actualPending)
	require.Equal(t, size, actualSize)
}

func TestVideoRelayInlineReserveKeepsOriginalFundsAndWriteOrder(t *testing.T) {
	ctx := context.Background()
	db := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(db)
	insufficient := inlineReserveFixture(newVideoRelayTask(t, 1, 2), "AQID")
	require.ErrorIs(t, repo.Reserve(ctx, &insufficient), service.ErrBatchImageInsufficientBalance)
	_, err := repo.Get(ctx, insufficient.TaskID, insufficient.UserID, insufficient.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	assertVideoRelayFunds(t, db, insufficient, 1, 0, 0)

	free := inlineReserveFixture(newVideoRelayTask(t, 1, 0), "AQID")
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at=clock_timestamp() WHERE id=$1`, free.UserID)
	require.NoError(t, err)
	require.Error(t, repo.Reserve(ctx, &free))
	_, err = repo.Get(ctx, free.TaskID, free.UserID, free.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	assertVideoRelayFunds(t, db, free, 1, 0, 0)

	// A duplicate primary key proves the INSERT happens before attempting the
	// already-locked balance row, not just that both operations roll back.
	collision := newVideoRelayTask(t, 10, 0)
	require.NoError(t, repo.Reserve(ctx, &collision))
	lock, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = lock.Rollback() }()
	_, err = lock.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, collision.UserID)
	require.NoError(t, err)
	candidate := inlineReserveFixture(collision, "AQID")
	candidate.HoldAmount = 1
	writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err = NewVideoRelayRepository(videoRelayIndependentDB(t)).Reserve(writeCtx, &candidate)
	var pgErr *pq.Error
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, pq.ErrorCode("23505"), pgErr.Code)
	require.NoError(t, lock.Rollback())
	assertVideoRelayFunds(t, db, collision, 10, 0, 0)
	requireInlineColumns(t, db, collision.TaskID, false, 0)
}

func TestVideoRelayInlineQueueExactByteCapsAndOldRefundCompatibility(t *testing.T) {
	ctx := context.Background()
	db := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(db)
	inlineRepo := repo.(service.VideoRelayInlineQueueRepository)
	var fills []string
	// Use bounded, server-generated TEXT fixtures. The production 128/256MiB
	// values are exercised without downloading or allocating 256MiB in Go.
	fill := func(base service.VideoRelayTask) service.VideoRelayTask {
		base.TaskID = videoRelayFixtureID()
		base = queuedFixture(t, repo, base, 0)
		fills = append(fills, base.TaskID)
		t.Cleanup(func() {
			_, e := db.ExecContext(ctx, `DELETE FROM video_relay_tasks WHERE task_id=$1`, base.TaskID)
			require.NoError(t, e)
		})
		_, err := db.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_inline_payload=repeat('A',$2) WHERE task_id=$1`, base.TaskID, videoRelayInlineRowLimit)
		require.NoError(t, err)
		return base
	}
	firstSite := newVideoRelayTask(t, 10, 0)
	first := fill(firstSite)
	_ = fill(firstSite)
	_, err := db.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_inline_payload='' WHERE task_id=$1`, first.TaskID)
	require.Error(t, err, "length CHECK rejects zero-length non-null TEXT")
	_, err = db.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_inline_payload=repeat('A',$2) WHERE task_id=$1`, first.TaskID, videoRelayInlineRowLimit+1)
	require.Error(t, err, "length CHECK rejects more than the actual 64MiB row cap")
	candidate := inlineReserveFixture(firstSite, "AQID")
	candidate.HoldAmount = 1
	require.ErrorIs(t, repo.Reserve(ctx, &candidate), service.ErrVideoRelayQueueUnavailable)
	assertVideoRelayFunds(t, db, candidate, 10, 0, 0)
	_, err = repo.Get(ctx, candidate.TaskID, candidate.UserID, candidate.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)

	secondSite := newVideoRelayTask(t, 10, 0)
	_ = fill(secondSite)
	_ = fill(secondSite)
	thirdSite := inlineReserveFixture(newVideoRelayTask(t, 10, 1), "AQID")
	require.ErrorIs(t, repo.Reserve(ctx, &thirdSite), service.ErrVideoRelayInlineCapacity)
	assertVideoRelayFunds(t, db, thirdSite, 10, 0, 0)
	// The old worker's refund writes only the old manifest. It must still be
	// legal and no longer occupy capacity, even while the orphan awaits cleanup.
	_, err = db.ExecContext(ctx, `UPDATE video_relay_tasks SET status='failed',billing_state='refunded',failure_reason='not_sent',settled_at=clock_timestamp(),queued_payload=NULL WHERE task_id=$1`, first.TaskID)
	require.NoError(t, err)
	requireInlineColumns(t, db, first.TaskID, false, videoRelayInlineRowLimit)
	require.NoError(t, repo.Reserve(ctx, &thirdSite))
	assertVideoRelayFunds(t, db, thirdSite, 9, 1, 0)
	requireInlineColumns(t, db, thirdSite.TaskID, true, 4)
	require.NoError(t, inlineRepo.ClearQueueInlineOrphans(ctx))
	requireInlineColumns(t, db, first.TaskID, false, 0)
	requireInlineColumns(t, db, thirdSite.TaskID, true, 4)
	// Remove only these synthetic zero-amount size fixtures, then exercise the
	// real current-version queue settlement on the valid accepted order.
	_, err = db.ExecContext(ctx, `DELETE FROM video_relay_tasks WHERE task_id=ANY($1)`, pq.Array(fills))
	require.NoError(t, err)
	claim, err := repo.(service.VideoRelayQueueRepository).ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, thirdSite.TaskID, claim.TaskID)
	_, settled, err := repo.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
	require.NoError(t, err)
	require.True(t, settled.Applied)
	assertVideoRelayFunds(t, db, thirdSite, 10, 0, 0)
	requireInlineColumns(t, db, thirdSite.TaskID, false, 0)
}

func TestVideoRelayInlineGlobalContentionOnlyRejectsInlineOrders(t *testing.T) {
	ctx := context.Background()
	db := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(db)
	inline := inlineReserveFixture(newVideoRelayTask(t, 10, 1), "AQID")
	other := newVideoRelayTask(t, 10, 1)
	other.QueuedPayload = []byte(`{"prompt":"normal","ip_policy":"no-ip-rules-v1"}`)
	gate, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = gate.Rollback() }()
	_, err = gate.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('video-relay-inline-global-v1',0))`)
	require.NoError(t, err)
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	require.ErrorIs(t, repo.Reserve(short, &inline), service.ErrVideoRelayInlineCapacity)
	assertVideoRelayFunds(t, db, inline, 10, 0, 0)
	require.NoError(t, repo.Reserve(short, &other), "normal queue must not wait on inline global lock")
	require.NoError(t, gate.Rollback())
	require.NoError(t, repo.Reserve(ctx, &inline))
	for _, accepted := range []service.VideoRelayTask{other, inline} {
		claim, err := repo.(service.VideoRelayQueueRepository).ClaimQueue(ctx)
		require.NoError(t, err)
		require.NotNil(t, claim)
		require.Equal(t, accepted.TaskID, claim.TaskID)
		_, result, err := repo.Settle(ctx, claim, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
		require.NoError(t, err)
		require.True(t, result.Applied)
		assertVideoRelayFunds(t, db, accepted, 10, 0, 0)
		requireInlineColumns(t, db, accepted.TaskID, false, 0)
	}
}

func TestVideoRelayInlineOrphanCleanupIsBoundedAndSkipsBusyRows(t *testing.T) {
	ctx := context.Background()
	db := videoRelayIndependentDB(t)
	repo := NewVideoRelayRepository(db)
	task := newVideoRelayTask(t, 10, 0)
	require.NoError(t, repo.Reserve(ctx, &task))
	_, err := db.ExecContext(ctx, `INSERT INTO video_relay_tasks (
		task_id,user_id,api_key_id,group_id,account_id,model,upstream_model,seconds,resolution,total_cost,hold_amount,rate_multiplier,
		upstream_site_fingerprint,upstream_credential_fingerprint,upstream_route_fingerprint,status,billing_state,failure_reason,queued_inline_payload)
		SELECT 'video_'||md5(task_id||n::text),user_id,api_key_id,group_id,account_id,model,upstream_model,seconds,resolution,0,0,0,
		upstream_site_fingerprint,upstream_credential_fingerprint,upstream_route_fingerprint,'failed','refunded','not_sent','AQID'
		FROM video_relay_tasks CROSS JOIN generate_series(1,102) n WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := db.ExecContext(ctx, `DELETE FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND task_id<>$2`, task.SiteFingerprint, task.TaskID)
		require.NoError(t, e)
	})
	busy, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = busy.Rollback() }()
	var busyID string
	require.NoError(t, busy.QueryRowContext(ctx, `SELECT task_id FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND queued_inline_payload IS NOT NULL ORDER BY task_id LIMIT 1 FOR UPDATE`, task.SiteFingerprint).Scan(&busyID))
	countLeft := func() int {
		var n int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND queued_inline_payload IS NOT NULL`, task.SiteFingerprint).Scan(&n))
		return n
	}
	inline := repo.(service.VideoRelayInlineQueueRepository)
	require.NoError(t, inline.ClearQueueInlineOrphans(ctx))
	require.Equal(t, 2, countLeft())
	requireInlineColumns(t, db, busyID, false, 4)
	require.NoError(t, inline.ClearQueueInlineOrphans(ctx))
	require.Equal(t, 1, countLeft())
	require.NoError(t, busy.Rollback())
	require.NoError(t, inline.ClearQueueInlineOrphans(ctx))
	require.Zero(t, countLeft())
	assertVideoRelayFunds(t, db, task, 10, 0, 0)
}

// Observes the real production repository rather than substituting its money,
// claim, preparation or grant operations.
type inlineQueueProbe struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	service.VideoRelayInlineQueueRepository
	prepares, reads, grants atomic.Int32
	beforeRead              func()
	afterRead               func()
	beforeGrant             func()
	uncertainGrant          bool
}

func (p *inlineQueueProbe) PrepareQueueInline(ctx context.Context, task *service.VideoRelayTask) (*service.VideoRelayQueueSources, error) {
	p.prepares.Add(1)
	return p.VideoRelayInlineQueueRepository.PrepareQueueInline(ctx, task)
}
func (p *inlineQueueProbe) ReadQueueInline(ctx context.Context, task *service.VideoRelayTask) (string, error) {
	p.reads.Add(1)
	if p.beforeRead != nil {
		p.beforeRead()
	}
	body, err := p.VideoRelayInlineQueueRepository.ReadQueueInline(ctx, task)
	if err == nil && p.afterRead != nil {
		p.afterRead()
	}
	return body, err
}
func (p *inlineQueueProbe) AcquireQueueSend(ctx context.Context, task *service.VideoRelayTask, callback func(*service.VideoRelayQueueSources) error) (*service.VideoRelayTask, error) {
	p.grants.Add(1)
	if p.beforeGrant != nil {
		p.beforeGrant()
	}
	sent, err := p.VideoRelayQueueRepository.AcquireQueueSend(ctx, task, callback)
	if err == nil && p.uncertainGrant {
		return sent, service.ErrVideoRelayGrantUncertain
	}
	return sent, err
}

func configureInlineRelayFixture(t *testing.T, task service.VideoRelayTask, endpoint, key string) {
	t.Helper()
	setupVideoRelayAuditRoute(t, task, endpoint, key)
	ctx := context.Background()
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	a, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	a.Concurrency = 1
	settings := a.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	settings["reference_format"] = "arrays"
	settings["reference_limits"] = map[string]any{
		"max_images": 2, "max_total": 2, "allow_image_base64": true,
		"image_base64_max_bytes": 100000, "base64_total_max_bytes": 100000,
		"reference_resolutions": []string{"480p"},
	}
	require.NoError(t, accounts.Update(ctx, a))
}

func inlineAcceptedID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var accepted struct{ ID, Status string }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &accepted))
	require.Equal(t, service.VideoRelayStatusQueued, accepted.Status)
	return accepted.ID
}

func TestVideoRelayInlineActualPreparationSlotsLeaseBudgetAndHTTP(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	material := strings.Repeat("A", 64*1024)
	var posts atomic.Int32
	providerBodies := make(chan []byte, 2)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		providerBody, _ := io.ReadAll(io.LimitReader(r.Body, 128*1024))
		providerBodies <- providerBody
		_, _ = io.WriteString(w, `{"id":"inline-fixture-provider","status":"queued"}`)
	}))
	defer provider.Close()
	configureInlineRelayFixture(t, task, provider.URL, "inline-actual-fixture")
	_, err := integrationDB.ExecContext(ctx, `UPDATE users SET concurrency=1 WHERE id=$1`, task.UserID)
	require.NoError(t, err)
	actual := NewVideoRelayRepository(integrationDB)
	probe := &inlineQueueProbe{VideoRelayRepository: actual, VideoRelayQueueRepository: actual.(service.VideoRelayQueueRepository), VideoRelayInlineQueueRepository: actual.(service.VideoRelayInlineQueueRepository)}
	sharedRedis := testRedis(t)
	h := newVideoRelayAuditRouterConfigured(t, integrationDB, probe, sharedRedis, func(cfg *config.Config) {
		cfg.Gateway.MaxBodySize = 512 * 1024
		cfg.Gateway.TextMaxBodySize = 512 * 1024
		cfg.Gateway.RequestBodyMemoryBudgetBytes = 1024 * 1024
		cfg.Gateway.ImageConcurrency.Enabled = true
		cfg.Gateway.ImageConcurrency.MaxConcurrentRequests = 1
	})
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	accepted := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"inline @图片1 fixture","seconds":5,"resolution":"480p","images":["`+material+`","https://example.invalid/second.png"]}`)
	task.TaskID = inlineAcceptedID(t, accepted)
	requireInlineColumns(t, integrationDB, task.TaskID, true, int64(len(material)))
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
	claim := func() *service.VideoRelayTask {
		makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
		c, e := probe.ClaimQueue(ctx)
		require.NoError(t, e)
		require.NotNil(t, c)
		require.Equal(t, task.TaskID, c.TaskID)
		require.Empty(t, c.QueuedInlinePayload)
		require.Equal(t, int64(len(material)), c.QueuedInlineLength)
		require.Less(t, len(c.QueuedPayload), 4096)
		return c
	}
	budget := h.gateway.RequestBodyMemoryBudget()
	heldBudget, unholdBudget := httputil.WithRequestBodyMemoryBudget(ctx, budget)
	defer unholdBudget()
	require.NoError(t, httputil.ReserveRequestBodyMemory(heldBudget, 900*1024))
	old := claim()
	h.tracker.ProcessQueueClaim(ctx, old)
	require.Zero(t, probe.prepares.Load())
	require.Zero(t, probe.reads.Load())
	unholdBudget()

	imageRelease, ok := h.gateway.ImageGenerationLimiter().TryAcquire(true, 1)
	require.True(t, ok)
	imageRelease = sync.OnceFunc(imageRelease)
	defer imageRelease()
	h.tracker.ProcessQueueClaim(ctx, claim())
	require.Zero(t, probe.prepares.Load(), "the original image slot is required before preparation")
	imageRelease()

	slots := service.NewConcurrencyService(NewConcurrencyCache(sharedRedis, 1, 10))
	accountSlot, err := slots.AcquireAccountSlot(ctx, task.AccountID, 1)
	require.NoError(t, err)
	require.True(t, accountSlot.Acquired)
	releaseAccount := sync.OnceFunc(accountSlot.ReleaseFunc)
	defer releaseAccount()
	h.tracker.ProcessQueueClaim(ctx, claim())
	require.EqualValues(t, 1, probe.prepares.Load())
	require.Zero(t, probe.reads.Load(), "account capacity failure must not pull the inline TEXT")
	releaseAccount()

	// The unlocked preparation can inspect a source despite a conflicting row
	// lock; the real final grant still performs its original locked revalidation.
	current := claim()
	locked, err := videoRelayIndependentDB(t).BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = locked.Rollback() }()
	_, err = locked.ExecContext(ctx, `SELECT id FROM accounts WHERE id=$1 FOR UPDATE`, task.AccountID)
	require.NoError(t, err)
	prepareCtx, cancelPrepare := context.WithTimeout(ctx, 2*time.Second)
	defer cancelPrepare()
	_, err = probe.VideoRelayInlineQueueRepository.PrepareQueueInline(prepareCtx, current)
	require.NoError(t, err)
	_, err = probe.VideoRelayQueueRepository.AcquireQueueSend(prepareCtx, current, func(*service.VideoRelayQueueSources) error { return nil })
	require.ErrorIs(t, err, service.ErrVideoRelayQueueSourceChanged)
	require.NoError(t, locked.Rollback())
	_, err = probe.VideoRelayInlineQueueRepository.ReadQueueInline(ctx, old)
	require.ErrorIs(t, err, service.ErrVideoRelayLeaseLost)

	probe.beforeRead = func() {
		// At the actual read, worker preparation holds both real Redis slots
		// and its fourfold construction reservation on the shared budget.
		a, e := slots.AcquireAccountSlot(ctx, task.AccountID, 1)
		require.NoError(t, e)
		require.False(t, a.Acquired)
		u, e := slots.AcquireUserSlot(ctx, task.UserID, 1)
		require.NoError(t, e)
		require.False(t, u.Acquired)
		p, release := httputil.WithRequestBodyMemoryBudget(ctx, budget)
		defer release()
		require.ErrorIs(t, httputil.ReserveRequestBodyMemory(p, 800*1024), httputil.ErrRequestBodyMemoryBudget)
	}
	probe.beforeGrant = func() {
		// Lock-free construction is complete before the original two-second
		// grant. Only the independently formed body remains reserved.
		p, release := httputil.WithRequestBodyMemoryBudget(ctx, budget)
		defer release()
		require.NoError(t, httputil.ReserveRequestBodyMemory(p, 800*1024))
		require.ErrorIs(t, httputil.ReserveRequestBodyMemory(p, 220*1024), httputil.ErrRequestBodyMemoryBudget)
	}
	probe.afterRead = func() {
		_, e := integrationDB.ExecContext(ctx, `UPDATE accounts SET concurrency=2 WHERE id=$1`, task.AccountID)
		require.NoError(t, e)
	}
	h.tracker.ProcessQueueClaim(ctx, current)
	require.EqualValues(t, 1, probe.reads.Load())
	require.EqualValues(t, 1, probe.grants.Load())
	require.Zero(t, posts.Load(), "slot snapshot change cannot authorize a read body")
	requireInlineColumns(t, integrationDB, task.TaskID, true, int64(len(material)))
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)
	allBudget, releaseAll := httputil.WithRequestBodyMemoryBudget(ctx, budget)
	require.NoError(t, httputil.ReserveRequestBodyMemory(allBudget, 1024*1024), "failed authorization releases worker budget")
	releaseAll()
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET concurrency=1 WHERE id=$1`, task.AccountID)
	require.NoError(t, err)
	probe.afterRead = nil
	granted := claim()
	h.tracker.ProcessQueueClaim(ctx, granted)
	require.EqualValues(t, 2, probe.reads.Load())
	require.EqualValues(t, 2, probe.grants.Load())
	require.EqualValues(t, 1, posts.Load())
	var sent struct {
		Model, Prompt string
		Images        []string
	}
	require.NoError(t, json.Unmarshal(<-providerBodies, &sent))
	require.Equal(t, task.UpstreamModel, sent.Model)
	require.Equal(t, "inline @图片1 fixture", sent.Prompt)
	require.Equal(t, []string{material, "https://example.invalid/second.png"}, sent.Images)
	requireInlineColumns(t, integrationDB, task.TaskID, false, 0)
	h.tracker.ProcessQueueClaim(ctx, granted)
	require.EqualValues(t, 1, posts.Load(), "a confirmed grant consumes both representations and cannot replay")
	finalBudget, releaseFinal := httputil.WithRequestBodyMemoryBudget(ctx, budget)
	defer releaseFinal()
	require.NoError(t, httputil.ReserveRequestBodyMemory(finalBudget, 1024*1024))
}

func TestVideoRelayInlineOnlyOneWorkerPullsMediaAndSmallQueueContinues(t *testing.T) {
	ctx := context.Background()
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := posts.Add(1)
		_, _ = fmt.Fprintf(w, `{"id":"inline-parallel-fixture-%d","status":"queued"}`, n)
	}))
	defer provider.Close()
	actual := NewVideoRelayRepository(integrationDB)
	probe := &inlineQueueProbe{VideoRelayRepository: actual, VideoRelayQueueRepository: actual.(service.VideoRelayQueueRepository), VideoRelayInlineQueueRepository: actual.(service.VideoRelayInlineQueueRepository)}
	h := newVideoRelayAuditRouterConfigured(t, integrationDB, probe, testRedis(t), func(cfg *config.Config) {
		cfg.Gateway.RequestBodyMemoryBudgetBytes = 1024 * 1024
		cfg.Gateway.ImageConcurrency.Enabled = true
		cfg.Gateway.ImageConcurrency.MaxConcurrentRequests = 2
	})
	submit := func(keyName string, inline bool) service.VideoRelayTask {
		task := newVideoRelayTask(t, 10, 0.5)
		configureInlineRelayFixture(t, task, provider.URL, keyName)
		key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
		require.NoError(t, err)
		body := videoRelayQueueFixtureBody
		if inline {
			body = `{"model":"video-public","prompt":"inline fixture","seconds":5,"resolution":"480p","images":["AQID"]}`
		}
		response := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", body)
		task.TaskID = inlineAcceptedID(t, response)
		return task
	}
	first := submit("inline-first", true)
	second := submit("inline-second", true)
	small := submit("ordinary-third", false)
	claim := func(task service.VideoRelayTask) *service.VideoRelayTask {
		c, err := probe.ClaimQueue(ctx)
		require.NoError(t, err)
		require.NotNil(t, c)
		require.Equal(t, task.TaskID, c.TaskID)
		return c
	}
	entered, resume := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(resume) })
	defer unblock()
	var blocked atomic.Bool
	probe.beforeRead = func() {
		if blocked.CompareAndSwap(false, true) {
			close(entered)
			<-resume
		}
	}
	c := claim(first)
	done := make(chan struct{})
	go func() { h.tracker.ProcessQueueClaim(ctx, c); close(done) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inline worker did not reach its one media read")
	}
	h.tracker.ProcessQueueClaim(ctx, claim(second))
	require.EqualValues(t, 1, probe.reads.Load())
	require.EqualValues(t, 1, probe.prepares.Load())
	requireInlineColumns(t, integrationDB, second.TaskID, true, 4)
	h.tracker.ProcessQueueClaim(ctx, claim(small))
	require.EqualValues(t, 1, posts.Load(), "ordinary queue can send while an independent inline queue is preparing")
	require.EqualValues(t, 1, probe.prepares.Load(), "ordinary queue must not run the inline source read")
	unblock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("inline worker did not finish")
	}
	require.EqualValues(t, 2, posts.Load())
	requireInlineColumns(t, integrationDB, first.TaskID, false, 0)
	requireInlineColumns(t, integrationDB, small.TaskID, false, 0)
	probe.beforeRead = nil

	// Corrupt the fixture's stored content without changing its recorded byte
	// length. Full pre-grant validation must detect the damage and refund once.
	_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET queued_inline_payload='!!!!' WHERE task_id=$1`, second.TaskID)
	require.NoError(t, err)
	makeVideoRelayTaskDue(t, integrationDB, second.TaskID)
	h.tracker.ProcessQueueClaim(ctx, claim(second))
	require.EqualValues(t, 2, posts.Load())
	requireInlineColumns(t, integrationDB, second.TaskID, false, 0)
	assertVideoRelayFunds(t, integrationDB, second, 10, 0, 0)

	uncertain := submit("inline-uncertain", true)
	probe.uncertainGrant = true
	h.tracker.ProcessQueueClaim(ctx, claim(uncertain))
	require.EqualValues(t, 2, posts.Load(), "an uncertain commit cannot authorize an HTTP POST")
	requireInlineColumns(t, integrationDB, uncertain.TaskID, false, 0)
	assertVideoRelayFunds(t, integrationDB, uncertain, 10, 0, 0)
	probe.uncertainGrant = false

	expired := submit("inline-expired", true)
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '11 minutes' WHERE task_id=$1`, expired.TaskID)
	require.NoError(t, err)
	readsBefore := probe.reads.Load()
	h.tracker.ProcessQueueClaim(ctx, claim(expired))
	require.Equal(t, readsBefore, probe.reads.Load(), "expired orders refund without pulling media")
	require.EqualValues(t, 2, posts.Load())
	requireInlineColumns(t, integrationDB, expired.TaskID, false, 0)
	assertVideoRelayFunds(t, integrationDB, expired, 10, 0, 0)

	revoked := submit("inline-revoked", true)
	_, err = integrationDB.ExecContext(ctx, `DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2`, revoked.AccountID, revoked.GroupID)
	require.NoError(t, err)
	readsBefore = probe.reads.Load()
	h.tracker.ProcessQueueClaim(ctx, claim(revoked))
	require.Equal(t, readsBefore, probe.reads.Load(), "revoked binding refunds without pulling media")
	require.EqualValues(t, 2, posts.Load())
	requireInlineColumns(t, integrationDB, revoked.TaskID, false, 0)
	assertVideoRelayFunds(t, integrationDB, revoked, 10, 0, 0)

	mature := submit("inline-mature-user-busy", true)
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET created_at=clock_timestamp()-interval '40 seconds' WHERE task_id=$1`, mature.TaskID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE users SET concurrency=1 WHERE id=$1`, mature.UserID)
	require.NoError(t, err)
	slots := service.NewConcurrencyService(NewConcurrencyCache(h.redis, 1, 10))
	user, err := slots.AcquireUserSlot(ctx, mature.UserID, 1)
	require.NoError(t, err)
	require.True(t, user.Acquired)
	defer user.ReleaseFunc()
	preparesBefore := probe.prepares.Load()
	readsBefore = probe.reads.Load()
	h.tracker.ProcessQueueClaim(ctx, claim(mature))
	require.EqualValues(t, preparesBefore+2, probe.prepares.Load(), "two actual mature-user denials, not a DB/Redis error, justify cancellation")
	require.Equal(t, readsBefore, probe.reads.Load())
	requireInlineColumns(t, integrationDB, mature.TaskID, false, 0)
	assertVideoRelayFunds(t, integrationDB, mature, 10, 0, 0)
}

func TestVideoRelayInlineConcurrentReserveHoldsCapacityUntilFundsCommit(t *testing.T) {
	ctx := context.Background()
	var firstPosts, otherPosts atomic.Int32
	firstProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstPosts.Add(1)
		_, _ = io.WriteString(w, `{"id":"contention-head","status":"completed","delivery_status":"ready"}`)
	}))
	defer firstProvider.Close()
	otherProvider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherPosts.Add(1)
		_, _ = io.WriteString(w, `{"id":"contention-other","status":"completed","delivery_status":"ready"}`)
	}))
	defer otherProvider.Close()
	head := newVideoRelayTask(t, 10, 0.5)
	small := newVideoRelayTask(t, 10, 0.5)
	setupVideoRelayAuditRoute(t, head, firstProvider.URL, "contention-first-key")
	setupVideoRelayAuditRoute(t, small, otherProvider.URL, "contention-other-key")
	keys := NewAPIKeyRepository(testEntClient(t), integrationDB)
	headKey, err := keys.GetByID(ctx, head.APIKeyID)
	require.NoError(t, err)
	smallKey, err := keys.GetByID(ctx, small.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	queue := repo.(service.VideoRelayQueueRepository)
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	headAccepted := videoRelayAuditRequest(h, headKey.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	head.TaskID = inlineAcceptedID(t, headAccepted)
	headStored, err := repo.Get(ctx, head.TaskID, head.UserID, head.APIKeyID)
	require.NoError(t, err)
	assertVideoRelayFunds(t, integrationDB, head, 9.5, 0.5, 0)

	// This actual Reserve will hold both locks while its own positive balance
	// UPDATE waits on a separate transaction. It shares the head's site/key,
	// but its user is different, so the ordinary sender's only contention is
	// the existing site/key admission lock, not its own user balance row.
	writer := inlineReserveFixture(newVideoRelayTask(t, 10, 1), strings.Repeat("A", 64*1024))
	writer.SiteFingerprint = headStored.SiteFingerprint
	writer.CredentialFingerprint = headStored.CredentialFingerprint
	writer.RouteFingerprint = headStored.RouteFingerprint
	competing := inlineReserveFixture(newVideoRelayTask(t, 10, 1), "AQID")
	require.NotEqual(t, writer.SiteFingerprint, competing.SiteFingerprint)
	writerDB := videoRelayIndependentDB(t)
	writerDB.SetMaxOpenConns(1)
	var writerPID int
	require.NoError(t, writerDB.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&writerPID))
	lockDB := videoRelayIndependentDB(t)
	balanceLock, err := lockDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = balanceLock.Rollback() }()
	var lockPID int
	require.NoError(t, balanceLock.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&lockPID))
	_, err = balanceLock.ExecContext(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, writer.UserID)
	require.NoError(t, err)

	writeCtx, cancelWrite := context.WithTimeout(ctx, 15*time.Second)
	writerDone := make(chan struct{})
	var writerErr error
	writerCandidate := writer
	go func() {
		writerErr = NewVideoRelayRepository(writerDB).Reserve(writeCtx, &writerCandidate)
		close(writerDone)
	}()
	defer func() {
		_ = balanceLock.Rollback()
		cancelWrite()
		<-writerDone
	}()
	// Observe the actual PG lock wait (rather than sleeping and assuming an
	// ordering). RowExclusiveLock on the task table plus the UPDATE users wait
	// proves the inline INSERT was reached before attempting the balance write.
	require.Eventually(t, func() bool {
		var waiting bool
		err := integrationDB.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM pg_stat_activity a WHERE a.pid=$1 AND a.wait_event_type='Lock'
			AND a.query ILIKE '%UPDATE users%' AND $2=ANY(pg_blocking_pids(a.pid))
			AND EXISTS(SELECT 1 FROM pg_locks l WHERE l.pid=a.pid AND l.relation='video_relay_tasks'::regclass AND l.mode='RowExclusiveLock' AND l.granted)
		)`, writerPID, lockPID).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 20*time.Millisecond, "inline admission must reach its earlier INSERT then wait for its own balance row")
	_, err = repo.Get(ctx, writer.TaskID, writer.UserID, writer.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound, "uncommitted inline row is invisible")

	// A second *actual Reserve* at a different site sees global contention
	// immediately, has no task/funds, and cannot wait for that first commit.
	shortCtx, stopShort := context.WithTimeout(ctx, 2*time.Second)
	err = repo.Reserve(shortCtx, &competing)
	stopShort()
	require.ErrorIs(t, err, service.ErrVideoRelayInlineCapacity)
	_, err = repo.Get(ctx, competing.TaskID, competing.UserID, competing.APIKeyID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	assertVideoRelayFunds(t, integrationDB, competing, 10, 0, 0)

	// The old sender's real two-second site authorization waits and fails
	// temporarily. It neither POSTs nor refunds its own already accepted order.
	claim, err := queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, head.TaskID, claim.TaskID)
	start := time.Now()
	h.tracker.ProcessQueueClaim(ctx, claim)
	require.GreaterOrEqual(t, time.Since(start), 1800*time.Millisecond)
	require.Zero(t, firstPosts.Load())
	current, err := repo.Get(ctx, head.TaskID, head.UserID, head.APIKeyID)
	require.NoError(t, err)
	require.Nil(t, current.SentAt)
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	require.NotNil(t, current.NextCheckAt)
	require.True(t, current.NextCheckAt.After(time.Now().Add(45*time.Second)), "the original temporary one-minute finish is retained")
	requireInlineColumns(t, integrationDB, head.TaskID, true, 0)
	assertVideoRelayFunds(t, integrationDB, head, 9.5, 0.5, 0)

	// A regular small order from an independent site can both Reserve and use
	// its real sender while the two inline admissions are contending.
	smallAccepted := videoRelayAuditRequest(h, smallKey.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	small.TaskID = inlineAcceptedID(t, smallAccepted)
	requireInlineColumns(t, integrationDB, small.TaskID, true, 0)
	h.sendAccepted(t, smallAccepted)
	require.EqualValues(t, 1, otherPosts.Load())
	assertVideoRelayFunds(t, integrationDB, small, 9.5, 0, 1)
	select {
	case <-writerDone:
		t.Fatal("writer admission unexpectedly finished before its own balance lock was released")
	default:
	}

	require.NoError(t, balanceLock.Rollback())
	select {
	case <-writerDone:
		require.NoError(t, writerErr)
	case <-time.After(5 * time.Second):
		t.Fatal("inline writer did not commit after releasing its balance lock")
	}
	assertVideoRelayFunds(t, integrationDB, writer, 9, 1, 0)
	requireInlineColumns(t, integrationDB, writer.TaskID, true, 64*1024)
	// Now the previously rejected independent-site inline admission can retry.
	require.NoError(t, repo.Reserve(ctx, &competing))
	assertVideoRelayFunds(t, integrationDB, competing, 9, 1, 0)
	requireInlineColumns(t, integrationDB, competing.TaskID, true, 4)

	// Releasing the admission lock restores the original head and its normal
	// one-time success. Clear the two repository-level pending fixtures via
	// their actual leases and original not-sent settlement transaction.
	makeVideoRelayTaskDue(t, integrationDB, head.TaskID)
	h.sendAccepted(t, headAccepted)
	require.EqualValues(t, 1, firstPosts.Load())
	assertVideoRelayFunds(t, integrationDB, head, 9.5, 0, 1)
	for _, accepted := range []service.VideoRelayTask{writer, competing} {
		claimed, err := queue.ClaimQueue(ctx)
		require.NoError(t, err)
		require.NotNil(t, claimed)
		require.Equal(t, accepted.TaskID, claimed.TaskID)
		_, settled, err := repo.Settle(ctx, claimed, service.VideoRelaySettlement{FailureReason: service.VideoRelayNotSent})
		require.NoError(t, err)
		require.True(t, settled.Applied)
		requireInlineColumns(t, integrationDB, accepted.TaskID, false, 0)
		assertVideoRelayFunds(t, integrationDB, accepted, 10, 0, 0)
	}
}
