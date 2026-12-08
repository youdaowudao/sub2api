//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"

	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
)

const videoDiagnosticFixture = `{"version":1,"phase":"submit","observed_at":"2026-12-08T00:00:00Z","http_status":502,"headers":{"Set-Cookie":["REDACTED"]},"headers_truncated":false,"redacted":true,"body":"private diagnostic fixture","body_read":"complete"}`

func storedVideoDiagnostic(t *testing.T, id string) string {
	t.Helper()
	var value sql.NullString
	require.NoError(t, integrationDB.QueryRowContext(context.Background(), "SELECT upstream_diagnostic FROM video_relay_tasks WHERE task_id=$1", id).Scan(&value))
	return value.String
}
func TestVideoDiagnosticAtomicSettlementAndGuards(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB).(*videoRelayRepository)
	task, accepted := newStatusIDAcceptedTask(t, repo)
	// A rejected atomic diagnostic write rolls the actual money operation back.
	_, err := integrationDB.ExecContext(ctx, "ALTER TABLE video_relay_tasks ADD CONSTRAINT video_diag_rollback CHECK (task_id<>"+pq.QuoteLiteral(task.TaskID)+" OR upstream_diagnostic IS NULL)")
	require.NoError(t, err)
	change := service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed, ErrorMessage: "safe failure", UpstreamDiagnostic: videoDiagnosticFixture}
	_, result, settleErr := repo.Settle(ctx, accepted, change)
	_, err = integrationDB.ExecContext(ctx, "ALTER TABLE video_relay_tasks DROP CONSTRAINT video_diag_rollback")
	require.NoError(t, err)
	require.Error(t, settleErr)
	require.Nil(t, result)
	require.Empty(t, storedVideoDiagnostic(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
	done, result, err := repo.Settle(ctx, accepted, change)
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Equal(t, service.VideoRelayRefunded, done.BillingState)
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
	change.UpstreamDiagnostic = "later"
	_, _, err = repo.Settle(ctx, accepted, change)
	require.NoError(t, err)
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	for _, kind := range []string{"completion", "deleted", "different_task"} {
		t.Run(kind, func(t *testing.T) {
			original, current := newStatusIDAcceptedTask(t, repo)
			switch kind {
			case "completion":
				_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_completion_observed_at=clock_timestamp() WHERE task_id=$1", original.TaskID)
			case "deleted":
				_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET deleted_at=clock_timestamp() WHERE id=$1", original.AccountID)
			case "different_task":
				copy := *current
				copy.UpstreamTaskID = "other"
				current = &copy
			}
			require.NoError(t, err)
			_, _, err = repo.Settle(ctx, current, change)
			require.NoError(t, err)
			require.Empty(t, storedVideoDiagnostic(t, original.TaskID))
		})
	}
}
func TestVideoDiagnosticSubmissionAndTrackingGuards(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB).(*videoRelayRepository)
	task := newVideoRelayTask(t, 10, 5)
	require.NoError(t, repo.Reserve(ctx, &task))
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	originalUpdated := sent.UpdatedAt
	require.NoError(t, repo.SaveSubmissionDiagnostic(ctx, sent, videoDiagnosticFixture))
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	current, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.True(t, originalUpdated.Equal(current.UpdatedAt))
	require.Equal(t, service.VideoRelayHeld, current.BillingState)
	stale := *sent
	different := sent.SentAt.Add(time.Second)
	stale.SentAt = &different
	require.NoError(t, repo.SaveSubmissionDiagnostic(ctx, &stale, "stale"))
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	accepted, err := repo.RecordSubmission(ctx, sent, "fixture-request", "original-query-id")
	require.NoError(t, err)
	require.NoError(t, repo.SaveSubmissionDiagnostic(ctx, sent, "stale"))
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	claim, err := repo.ClaimDue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	wrong := *claim
	wrong.UpstreamTaskID = "different"
	_, err = repo.FinishClaim(ctx, &wrong, service.VideoRelayTrackingFinish{UpstreamDiagnostic: "wrong"})
	require.NoError(t, err)
	require.Equal(t, videoDiagnosticFixture, storedVideoDiagnostic(t, task.TaskID))
	// The first finish moved the lease; the old claim cannot overwrite diagnostics.
	_, err = repo.FinishClaim(ctx, claim, service.VideoRelayTrackingFinish{UpstreamDiagnostic: "stale lease"})
	require.ErrorIs(t, err, service.ErrVideoRelayLeaseLost)
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	claim, err = repo.ClaimDue(ctx)
	require.NoError(t, err)
	_, err = repo.FinishClaim(ctx, claim, service.VideoRelayTrackingFinish{UpstreamDiagnostic: "new observation"})
	require.NoError(t, err)
	require.Equal(t, "new observation", storedVideoDiagnostic(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
	// General task reads still cannot fetch diagnostic data.
	raw, err := json.Marshal(accepted)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "diagnostic")
}
func TestVideoDiagnosticDetailsIsolationAndQueryCount(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB).(*videoRelayRepository)
	task, _ := newStatusIDAcceptedTask(t, repo)
	_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_diagnostic=$2 WHERE task_id=$1", task.TaskID, videoDiagnosticFixture)
	require.NoError(t, err)
	connector, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	counts := &videoReconcileIO{}
	counted := sql.OpenDB(videoReconcileSQLConnector{Connector: connector, counts: counts})
	defer counted.Close()
	countedRepo := NewVideoRelayRepository(counted)
	for _, detail := range []bool{false, true} {
		counts.queries.Store(0)
		rows, total, err := countedRepo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, IncludeUpstreamDiagnostic: detail}, 0, 20)
		require.NoError(t, err)
		require.EqualValues(t, 1, total)
		require.EqualValues(t, 1, counts.queries.Load(), "one SELECT, no COUNT")
		require.True(t, rows[0].HasUpstreamDiagnostic)
		require.Equal(t, detail, rows[0].UpstreamDiagnostic != nil)
		encoded, err := json.Marshal(rows)
		require.NoError(t, err)
		require.Equal(t, detail, strings.Contains(string(encoded), "private diagnostic fixture"))
	}
	principal := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read"}}}}}
	scoped := adminaccess.WithPrincipal(ctx, principal)
	// Reject explicit diagnostics before reaching either scoped SQL path.
	for _, query := range []string{"?task_id=" + task.TaskID + "&include_upstream_diagnostic=true", "?task_id=" + task.TaskID + "&page=1&page_size=20&include_upstream_diagnostic=true"} {
		router := gin.New()
		router.GET("/tasks", admin.NewVideoTaskHandler(countedRepo, nil, nil).List)
		counts.queries.Store(0)
		req := httptest.NewRequest("GET", "/tasks"+query, nil).WithContext(scoped)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		require.Equal(t, 403, response.Code)
		require.Zero(t, counts.queries.Load())
		require.NotContains(t, response.Body.String(), "private diagnostic fixture")
	}
	// A corrupted saved record is never returned verbatim.
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_diagnostic='corrupt private diagnostic fixture' WHERE task_id=$1", task.TaskID)
	require.NoError(t, err)
	rows, _, err := countedRepo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, IncludeUpstreamDiagnostic: true}, 0, 20)
	require.NoError(t, err)
	require.True(t, rows[0].UpstreamDiagnosticUnreadable)
	require.Nil(t, rows[0].UpstreamDiagnostic)
	badHeaders := strings.Replace(videoDiagnosticFixture, `"Set-Cookie":["REDACTED"]`, `"X-Fixture":null`, 1)
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_diagnostic=$2 WHERE task_id=$1", task.TaskID, badHeaders)
	require.NoError(t, err)
	rows, _, err = countedRepo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, IncludeUpstreamDiagnostic: true}, 0, 20)
	require.NoError(t, err)
	require.True(t, rows[0].UpstreamDiagnosticUnreadable)
	require.Nil(t, rows[0].UpstreamDiagnostic)
	for _, headers := range []string{`"X-Fixture":[null]`, `"X-Fixture":["ok",null]`, `"X-Fixture":[null],"X-Fixture":["ok"]`} {
		bad := strings.Replace(videoDiagnosticFixture, `"Set-Cookie":["REDACTED"]`, headers, 1)
		_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_diagnostic=$2 WHERE task_id=$1", task.TaskID, bad)
		require.NoError(t, err)
		rows, _, err = countedRepo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, IncludeUpstreamDiagnostic: true}, 0, 20)
		require.NoError(t, err)
		require.True(t, rows[0].UpstreamDiagnosticUnreadable)
		require.Nil(t, rows[0].UpstreamDiagnostic)
	}
	for _, bad := range []string{
		strings.TrimSuffix(videoDiagnosticFixture, "}") + `,"Body":"wrong case raw"}`,
		strings.TrimSuffix(videoDiagnosticFixture, "}") + `,"Headers":{"X-Fixture":[null]}}`,
		strings.TrimSuffix(videoDiagnosticFixture, "}") + `,"body":"duplicate raw"}`,
	} {
		_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_diagnostic=$2 WHERE task_id=$1", task.TaskID, bad)
		require.NoError(t, err)
		rows, _, err = countedRepo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, IncludeUpstreamDiagnostic: true}, 0, 20)
		require.NoError(t, err)
		require.True(t, rows[0].UpstreamDiagnosticUnreadable)
		require.Nil(t, rows[0].UpstreamDiagnostic)
	}

}

type diagnosticReadProbe struct {
	io.ReadCloser
	started chan struct{}
	once    sync.Once
	closes  *atomic.Int32
}

func (p *diagnosticReadProbe) Read(b []byte) (int, error) {
	p.once.Do(func() { close(p.started) })
	return p.ReadCloser.Read(b)
}
func (p *diagnosticReadProbe) Close() error { p.closes.Add(1); return p.ReadCloser.Close() }
func TestVideoDiagnosticCancellationReturnsRealHTTPPool(t *testing.T) {
	started := make(chan struct{})
	disconnected := make(chan struct{})
	var closes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(disconnected)
	}))
	defer server.Close()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	upstream := NewHTTPUpstream(cfg).(*httpUpstreamService)
	task, repo, tracker := newTrackingVideoRelayFixture(t, server.URL, time.Minute, trackingVideoRelayFixtureOptions{upstream: upstream})
	account, err := NewAccountRepository(testEntClient(t), integrationDB, nil).GetByID(context.Background(), task.AccountID)
	require.NoError(t, err)
	entry, err := upstream.getClientEntry("", task.AccountID, account.Concurrency, service.HTTPUpstreamProfileOpenAI, false, true)
	require.NoError(t, err)
	original := entry.client.Transport
	entry.client.Transport = videoRelayFixtureTransport(func(r *http.Request) (*http.Response, error) {
		response, e := original.RoundTrip(r)
		if e == nil {
			response.Body = &diagnosticReadProbe{ReadCloser: response.Body, started: started, closes: &closes}
		}
		return response, e
	})
	claim, err := repo.ClaimDue(context.Background())
	require.NoError(t, err)
	require.Equal(t, task.TaskID, claim.TaskID)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { tracker.ProcessClaim(ctx, claim); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("real status body read never started")
	}
	require.EqualValues(t, 1, atomic.LoadInt64(&entry.inFlight))
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("status body did not cancel")
	}
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream connection did not close")
	}
	require.EqualValues(t, 1, closes.Load())
	require.Zero(t, atomic.LoadInt64(&entry.inFlight))
	require.Empty(t, storedVideoDiagnostic(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
}

type diagnosticLookupCounter struct {
	service.VideoRelayRepository
	reads atomic.Int32
}

func (p *diagnosticLookupCounter) Get(ctx context.Context, id string, user, key int64) (*service.VideoRelayTask, error) {
	p.reads.Add(1)
	return p.VideoRelayRepository.Get(ctx, id, user, key)
}
func TestVideoDiagnosticWriteLockKeepsOneOriginalLookupFallback(t *testing.T) {
	ctx := context.Background()
	actual := NewVideoRelayRepository(integrationDB).(*videoRelayRepository)
	task := newVideoRelayTask(t, 10, 5)
	require.NoError(t, actual.Reserve(ctx, &task))
	sent, err := actual.AcquireSend(ctx, &task)
	require.NoError(t, err)
	// The external lock is advisory only. The diagnostic UPDATE itself owns the
	// task row while its trigger waits; lookup must wait on that writer's PID.
	blocker, err := videoRelayIndependentDB(t).BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	_, err = blocker.ExecContext(ctx, "SELECT pg_advisory_xact_lock(194276,1)")
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `CREATE FUNCTION video_diag_block_writer() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF NEW.task_id = `+pq.QuoteLiteral(task.TaskID)+` AND NEW.upstream_diagnostic IS DISTINCT FROM OLD.upstream_diagnostic THEN PERFORM pg_advisory_xact_lock(194276,1); END IF;
 RETURN NEW; END; $$`)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `CREATE TRIGGER video_diag_block_writer BEFORE UPDATE ON video_relay_tasks FOR EACH ROW EXECUTE FUNCTION video_diag_block_writer()`)
	require.NoError(t, err)
	defer func() {
		_, e := integrationDB.ExecContext(context.Background(), `DROP TRIGGER video_diag_block_writer ON video_relay_tasks; DROP FUNCTION video_diag_block_writer()`)
		require.NoError(t, e)
	}()
	writerDB := videoRelayIndependentDB(t)
	writerDB.SetMaxOpenConns(1)
	var writerPID int
	require.NoError(t, writerDB.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&writerPID))
	writer := NewVideoRelayRepository(writerDB).(*videoRelayRepository)
	writeCtx, cancelWrite := context.WithCancel(ctx)
	defer cancelWrite()
	writeDone := make(chan error, 1)
	go func() { writeDone <- writer.SaveSubmissionDiagnostic(writeCtx, sent, videoDiagnosticFixture) }()
	require.Eventually(t, func() bool {
		var n int
		e := integrationDB.QueryRowContext(ctx, `SELECT cardinality(pg_blocking_pids($1))`, writerPID).Scan(&n)
		return e == nil && n > 0
	}, 2*time.Second, 10*time.Millisecond)
	lookupDB := videoRelayIndependentDB(t)
	lookupDB.SetMaxOpenConns(1)
	var lookupPID int
	require.NoError(t, lookupDB.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&lookupPID))
	probe := &diagnosticLookupCounter{VideoRelayRepository: NewVideoRelayRepository(lookupDB)}
	relay := service.NewVideoRelayService(probe, nil, nil)
	lookupCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/v1/videos/"+task.TaskID, nil).WithContext(lookupCtx)
	type result struct {
		task    *service.VideoRelayTask
		failure *service.VideoRelayError
	}
	looked := make(chan result, 1)
	go func() {
		v, e := relay.Lookup(c, &service.APIKey{ID: task.APIKeyID, UserID: task.UserID}, task.TaskID)
		looked <- result{v, e}
	}()
	require.Eventually(t, func() bool {
		var blocked bool
		e := integrationDB.QueryRowContext(ctx, `SELECT $1=ANY(pg_blocking_pids($2))`, writerPID, lookupPID).Scan(&blocked)
		return e == nil && blocked
	}, 2*time.Second, 10*time.Millisecond)
	cancel()
	var got result
	select {
	case got = <-looked:
	case <-time.After(3 * time.Second):
		t.Fatal("lookup fallback did not finish")
	}
	require.Nil(t, got.failure)
	require.Equal(t, service.VideoRelayHeld, got.task.BillingState)
	require.EqualValues(t, 2, probe.reads.Load(), "one initial read and one existing fallback")
	cancelWrite()
	require.Error(t, <-writeDone)
	require.NoError(t, blocker.Rollback())
	require.Empty(t, storedVideoDiagnostic(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
}

func TestVideoDiagnosticDelayCrossesRealConfirmationPoint(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		if strings.Contains(r.URL.Path, "/videos/") {
			w.(http.Flusher).Flush()
			time.Sleep(1400 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "ordinary status error")
	}))
	defer server.Close()
	first, repo, tracker := newTrackingVideoRelayFixture(t, server.URL, time.Minute)
	delayed, _, _ := newTrackingVideoRelayFixture(t, server.URL+"/second", time.Minute)
	_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='',sent_at=clock_timestamp()-interval '30 minutes'+interval '1 second',last_lookup_at=clock_timestamp()-interval '7 minutes',next_check_at=clock_timestamp()+interval '1 minute' WHERE task_id=$1`, delayed.TaskID)
	require.NoError(t, err)
	before, err := repo.Get(ctx, delayed.TaskID, delayed.UserID, delayed.APIKeyID)
	require.NoError(t, err)
	point, _ := service.VideoRelayTrackingLookupPoints(before, time.Now())
	require.True(t, point.Equal(before.SentAt.Add(28*time.Minute)))
	makeVideoRelayTaskDue(t, integrationDB, first.TaskID)
	claim, err := repo.ClaimDue(ctx)
	require.NoError(t, err)
	require.Equal(t, first.TaskID, claim.TaskID)
	tracker.ProcessClaim(ctx, claim)
	makeVideoRelayTaskDue(t, integrationDB, delayed.TaskID)
	claim, err = repo.ClaimDue(ctx)
	require.NoError(t, err)
	require.Equal(t, delayed.TaskID, claim.TaskID)
	tracker.ProcessClaim(ctx, claim)
	after, err := repo.Get(ctx, delayed.TaskID, delayed.UserID, delayed.APIKeyID)
	require.NoError(t, err)
	require.False(t, after.LastLookupAt.Before(after.SentAt.Add(30*time.Minute)))
	require.Equal(t, service.VideoRelayUnconfirmed, after.FailureReason)
	require.Equal(t, service.VideoRelayRefunded, after.BillingState)
	assertVideoRelayFunds(t, integrationDB, delayed, 10, 0, 0)
}

type diagnosticInlineProbe struct {
	*inlineQueueProbe
	entered chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (p *diagnosticInlineProbe) SaveSubmissionDiagnostic(ctx context.Context, task *service.VideoRelayTask, raw string) error {
	p.once.Do(func() { close(p.entered); <-p.resume })
	return p.VideoRelayRepository.(interface {
		SaveSubmissionDiagnostic(context.Context, *service.VideoRelayTask, string) error
	}).SaveSubmissionDiagnostic(ctx, task, raw)
}
func TestVideoDiagnosticSlowSaveRetainsInlineBudgetAndBusyGuard(t *testing.T) {
	ctx := context.Background()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		_, _ = io.WriteString(w, "ordinary inline error")
	}))
	defer provider.Close()
	actual := NewVideoRelayRepository(integrationDB)
	probe := &diagnosticInlineProbe{inlineQueueProbe: &inlineQueueProbe{VideoRelayRepository: actual, VideoRelayQueueRepository: actual.(service.VideoRelayQueueRepository), VideoRelayInlineQueueRepository: actual.(service.VideoRelayInlineQueueRepository)}, entered: make(chan struct{}), resume: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(probe.resume) })
	defer unblock()
	h := newVideoRelayAuditRouterConfigured(t, integrationDB, probe, testRedis(t), func(cfg *config.Config) {
		cfg.Gateway.RequestBodyMemoryBudgetBytes = 1024 * 1024
		cfg.Gateway.MaxBodySize = 2 * 1024 * 1024
		cfg.Gateway.TextMaxBodySize = 2 * 1024 * 1024
	})
	material := strings.Repeat("A", 64*1024)
	submit := func(label string) (service.VideoRelayTask, string) {
		task := newVideoRelayTask(t, 10, .5)
		configureInlineRelayFixture(t, task, provider.URL, label)
		key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
		require.NoError(t, err)
		task.TaskID = inlineAcceptedID(t, videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"inline fixture","seconds":5,"resolution":"480p","images":["`+material+`"]}`))
		return task, key.Key
	}
	first, key := submit("diagnostic-inline-first")
	second, _ := submit("diagnostic-inline-second")
	makeVideoRelayTaskDue(t, integrationDB, first.TaskID)
	claim, err := probe.ClaimQueue(ctx)
	require.NoError(t, err)
	require.Equal(t, first.TaskID, claim.TaskID)
	done := make(chan struct{})
	go func() { h.tracker.ProcessQueueClaim(ctx, claim); close(done) }()
	select {
	case <-probe.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("inline response did not reach diagnostic save")
	}
	budgetCtx, release := httputil.WithRequestBodyMemoryBudget(ctx, h.gateway.RequestBodyMemoryBudget())
	require.ErrorIs(t, httputil.ReserveRequestBodyMemory(budgetCtx, 1024*1024), httputil.ErrRequestBodyMemoryBudget)
	release()
	makeVideoRelayTaskDue(t, integrationDB, second.TaskID)
	other, err := probe.ClaimQueue(ctx)
	require.NoError(t, err)
	require.Equal(t, second.TaskID, other.TaskID)
	reads := probe.reads.Load()
	h.tracker.ProcessQueueClaim(ctx, other)
	require.Equal(t, reads, probe.reads.Load(), "inlineBusy prevents the second inline read during diagnostic save")
	oversized := `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p","images":["` + strings.Repeat("A", 1000*1024) + `"]}`
	rejected := videoRelayAuditRequest(h, key, http.MethodPost, "/v1/videos", oversized)
	require.Equal(t, 503, rejected.Code, "the retained shared budget can trigger the original capacity response")
	unblock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("diagnostic save did not finish")
	}
	require.Contains(t, storedVideoDiagnostic(t, first.TaskID), "ordinary inline error")
	all, releaseAll := httputil.WithRequestBodyMemoryBudget(ctx, h.gateway.RequestBodyMemoryBudget())
	defer releaseAll()
	require.NoError(t, httputil.ReserveRequestBodyMemory(all, 1024*1024))
	assertVideoRelayFunds(t, integrationDB, first, 9.5, .5, 0)
	assertVideoRelayFunds(t, integrationDB, second, 9.5, .5, 0)
}

func TestVideoDiagnosticBoundSessionRevocationCosts(t *testing.T) {
	ctx := context.Background()
	connector, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	counts := &videoReconcileIO{}
	db := sql.OpenDB(videoReconcileSQLConnector{Connector: connector, counts: counts})
	defer db.Close()
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	task := newVideoRelayTask(t, 10, 5)
	repo := NewVideoRelayRepository(db)
	require.NoError(t, repo.Reserve(ctx, &task))
	operator := mustCreateUser(t, client, &service.User{Email: "video-diag-auth-" + uuid.NewString() + "@example.invalid", Role: service.RoleAdmin})
	settingsRepo := NewSettingRepository(client)
	require.NoError(t, settingsRepo.Set(ctx, service.SettingKeySessionBindingEnabled, "true"))
	defer func() {
		require.NoError(t, settingsRepo.Delete(context.Background(), service.SettingKeySessionBindingEnabled))
	}()
	settings := service.NewSettingService(settingsRepo, nil)
	users := service.NewUserService(NewUserRepository(client, db), nil, nil, nil)
	redis := testRedis(t)
	redis.AddHook(counts)
	cache := NewRefreshTokenCache(redis)
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "synthetic-diagnostic-jwt-signing-fixture", ExpireHour: 1, RefreshTokenExpireDays: 1}}
	auth := service.NewAuthService(client, NewUserRepository(client, db), nil, cache, cfg, settings, nil, nil, nil, nil, nil, nil, nil)
	authMiddleware := middleware.NewAdminAuthMiddleware(auth, users, settings, nil)
	list := &videoRelayAdminListProbe{VideoRelayRepository: repo}
	router := gin.New()
	pass := func(c *gin.Context) { c.Next() }
	routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{VideoTask: admin.NewVideoTaskHandler(list, nil, nil)}}, authMiddleware, middleware.AuditLogMiddleware(pass), middleware.StepUpAuthMiddleware(pass), settings, middleware.NewPanelRateLimiter(redis, settings))
	bound := service.WithSessionBinding(ctx, &service.SessionBinding{IP: "192.0.2.10", UserAgent: "original-browser"})
	for _, n := range []int{0, 2} {
		t.Run(fmt.Sprintf("tokens_%d", n), func(t *testing.T) {
			family := "diagnostic-family-" + uuid.NewString()
			pair, err := auth.GenerateTokenPair(bound, operator, family)
			require.NoError(t, err)
			if n == 0 {
				require.NoError(t, cache.DeleteTokenFamily(ctx, family))
			} else {
				_, err = auth.GenerateTokenPair(bound, operator, family)
				require.NoError(t, err)
			}
			members, e := cache.GetFamilyTokenHashes(ctx, family)
			require.NoError(t, e)
			require.Len(t, members, n)
			counts.queries.Store(0)
			counts.redisCommands.Store(0)
			counts.redisRoundTrips.Store(0)
			list.reads = 0
			req := httptest.NewRequest("GET", "/api/v1/admin/video-tasks?include_upstream_diagnostic=true&page=1&page_size=20&task_id="+task.TaskID, nil)
			req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
			req.Header.Set("User-Agent", "different-browser")
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			require.Equal(t, 401, res.Code)
			require.Contains(t, res.Body.String(), "SESSION_BINDING_MISMATCH")
			require.Zero(t, list.reads)
			require.EqualValues(t, 1, counts.queries.Load())
			commands, rounds := int32(1), int32(1)
			if n > 0 {
				commands += int32(n + 1)
				rounds++
			}
			require.Equal(t, commands, counts.redisCommands.Load())
			require.Equal(t, rounds, counts.redisRoundTrips.Load())
			hashes, err := cache.GetFamilyTokenHashes(ctx, family)
			require.NoError(t, err)
			require.Empty(t, hashes)
		})
	}
	// The same explicit detail request with an unbound legacy JWT needs only the
	// original identity read and one business SELECT; panel limiter stays exempt.
	legacy, err := auth.GenerateToken(ctx, operator)
	require.NoError(t, err)
	counts.queries.Store(0)
	counts.redisCommands.Store(0)
	counts.redisRoundTrips.Store(0)
	list.reads = 0
	req := httptest.NewRequest("GET", "/api/v1/admin/video-tasks?include_upstream_diagnostic=true&page=1&page_size=20&task_id="+task.TaskID, nil)
	req.Header.Set("Authorization", "Bearer "+legacy)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	require.Equal(t, 200, res.Code)
	require.Equal(t, 1, list.reads)
	require.EqualValues(t, 2, counts.queries.Load())
	require.Zero(t, counts.redisCommands.Load())
	require.Equal(t, "no-store", res.Header().Get("Cache-Control"))
}
