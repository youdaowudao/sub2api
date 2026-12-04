//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Test-only counters on the real PG driver and Redis client. No SQL text or
// arguments are logged (only totals and the two new statements).
type videoReconcileIO struct {
	queries, mark, grant, redisCommands, redisRoundTrips atomic.Int32
}
type videoReconcileSQLConnector struct {
	driver.Connector
	counts *videoReconcileIO
}

func (c videoReconcileSQLConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, e := c.Connector.Connect(ctx)
	if e != nil {
		return nil, e
	}
	return videoReconcileSQLConn{conn.(videoRelayCommitConnection), c.counts}, nil
}

type videoReconcileSQLConn struct {
	videoRelayCommitConnection
	counts *videoReconcileIO
}

func (c videoReconcileSQLConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	c.counts.queries.Add(1)
	if strings.Contains(q, "SET billing_completion_observed_at=stamp.at") {
		c.counts.mark.Add(1)
	}
	if strings.Contains(q, "SET billing_reconciliation=$5::jsonb") {
		c.counts.grant.Add(1)
	}
	return c.videoRelayCommitConnection.QueryContext(ctx, q, args)
}
func (c videoReconcileSQLConn) ExecContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	c.counts.queries.Add(1)
	return c.videoRelayCommitConnection.ExecContext(ctx, q, args)
}
func (c *videoReconcileIO) DialHook(next redis.DialHook) redis.DialHook { return next }
func (c *videoReconcileIO) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		c.redisCommands.Add(1)
		c.redisRoundTrips.Add(1)
		return next(ctx, cmd)
	}
}
func (c *videoReconcileIO) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		c.redisCommands.Add(int32(len(cmds)))
		c.redisRoundTrips.Add(1)
		return next(ctx, cmds)
	}
}

type videoReconciliationFixtureRepo struct {
	service.VideoRelayRepository
	service.VideoRelayQueueRepository
	service.VideoRelayInlineQueueRepository
	service.VideoRelayListRepository
	service.VideoRelayReconciliationRepository
	snapshot                string
	marks, grants, finishes atomic.Int32
}

func (r *videoReconciliationFixtureRepo) RecordSubmission(ctx context.Context, sent *service.VideoRelayTask, requestID, upstreamID string) (*service.VideoRelayTask, error) {
	task, err := r.VideoRelayRepository.RecordSubmission(ctx, sent, requestID, upstreamID)
	if err != nil || task == nil || r.snapshot == "" || !service.ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		return task, err
	}
	// P3's gate is closed. A synthetic fixture after the original send grant
	// exercises every completion entry without enabling a production price.
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_snapshot=$2::jsonb,upstream_cost=.2 WHERE task_id=$1", task.TaskID, r.snapshot)
	if err != nil {
		return nil, err
	}
	return NewVideoRelayRepository(integrationDB).Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
}
func (r *videoReconciliationFixtureRepo) MarkVideoBillingCompletion(ctx context.Context, task *service.VideoRelayTask, obs *service.VideoRelayStatusIDObservation, grant, ratio bool) (*service.VideoRelayTask, error) {
	r.marks.Add(1)
	return r.VideoRelayReconciliationRepository.MarkVideoBillingCompletion(ctx, task, obs, grant, ratio)
}
func (r *videoReconciliationFixtureRepo) ReserveVideoReconcileAttempt(ctx context.Context, task *service.VideoRelayTask, ratio bool) (*service.VideoRelayTask, error) {
	r.grants.Add(1)
	return r.VideoRelayReconciliationRepository.ReserveVideoReconcileAttempt(ctx, task, ratio)
}
func (r *videoReconciliationFixtureRepo) FinishClaim(ctx context.Context, task *service.VideoRelayTask, finish service.VideoRelayTrackingFinish) (*service.VideoRelayTask, error) {
	r.finishes.Add(1)
	return r.VideoRelayRepository.FinishClaim(ctx, task, finish)
}

func fixtureVideoEvidenceSnapshot(t *testing.T, model string, quotaSource string) string {
	p := service.VideoRelayEvidenceProfile{ID: "newapi_token_log_v1", ExpectedVersion: "fixture-paid-v1", InitialReferenceSecondsFinal: true, Finality: "completed_bill_final", Models: map[string][]string{model: {"480p"}}, QuotaSource: quotaSource, ExpectedQPU: "500000", UnitFactor: "1"}
	c := p.Contract(model, "480p")
	require.True(t, c.Valid(model, "480p"))
	raw, _ := json.Marshal(service.VideoRelayBillingSnapshot{Version: 1, Mode: service.VideoRelayReferenceSecondsMode, BaseSale: "0.3", BaseCost: "0.1", ReferenceSale: "0.04", ReferenceCost: "0.02", RateMultiplier: "1", ReferenceCap: "5", ReferenceCount: 1, LimitLEOutput: true, EvidenceProfile: &c})
	return string(raw)
}
func TestVideoRelayReconciliationRealCompletionAndMoney(t *testing.T) {
	ctx := context.Background()
	var fixedTrack [3]int32
	for _, mode := range []string{"fixed", "foreground", "background", "immediate", "retry", "rollback", "deadline", "delete", "corrupt_hold", "corrupt_delete", "corrupt_key_delete", "slot_busy", "ratio_mismatch"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newVideoRelayTask(t, 10, .5)
			var post, status, logs, ratio atomic.Int32
			const upstreamID = "provider-reconcile-fixture"
			const upstreamReq = "fixture-reconcile-request"
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-New-Api-Version", "fixture-paid-v1")
				switch {
				case r.Method == http.MethodPost:
					post.Add(1)
					w.Header().Set("X-Oneapi-Request-Id", upstreamReq)
					status := "queued"
					if mode == "immediate" {
						status = "completed"
					}
					_, _ = fmt.Fprintf(w, `{"id":%q,"status":%q}`, upstreamID, status)
				case r.URL.Path == "/api/log/token":
					n := logs.Add(1)
					if (mode == "retry" || mode == "rollback") && n < 3 {
						_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
						return
					}
					require.NotEmpty(t, r.Header.Get("Authorization"))
					content := "操作 multiGenerate, 计算参数：seconds: 5.00, ref_video_seconds: 2.00, has_ref_video: 1.00, resolution_p: 480.00，多参计费（输出时长×分辨率单价 + 参考视频时长×单价 + 参考音频时长×单价 + 按条价）"
					if mode == "ratio_mismatch" {
						content = strings.Replace(content, "ref_video_seconds: 2.00, ", "", 1)
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": []map[string]any{{"type": 2, "quota": 70000, "created_at": 10, "model_name": fixture.UpstreamModel, "request_id": upstreamReq, "content": content, "other": map[string]any{"task_id": upstreamID, "request_path": "/v1/videos"}}}})
				case r.URL.Path == "/api/status":
					ratio.Add(1)
					require.Empty(t, r.Header.Get("Authorization"))
					if mode == "ratio_mismatch" {
						_, _ = io.WriteString(w, `{"success":true,"data":{"quota_per_unit":500001}}`)
					} else {
						_, _ = io.WriteString(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
					}
				default:
					status.Add(1)
					_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed"}`, upstreamID)
				}
			}))
			defer provider.Close()
			setupVideoRelayAuditRoute(t, fixture, provider.URL, "synthetic-reconcile-provider")
			counts := &videoReconcileIO{}
			conn, e := pq.NewConnector(integrationDSN)
			require.NoError(t, e)
			countedDB := sql.OpenDB(videoReconcileSQLConnector{Connector: conn, counts: counts})
			defer countedDB.Close()
			actual := NewVideoRelayRepository(countedDB)
			rdb := testRedis(t)
			rdb.AddHook(counts)
			quotaSource := "fixed"
			if mode == "retry" || mode == "rollback" || mode == "ratio_mismatch" {
				quotaSource = "status"
			}
			repo := &videoReconciliationFixtureRepo{VideoRelayRepository: actual, VideoRelayQueueRepository: actual.(service.VideoRelayQueueRepository),
				VideoRelayInlineQueueRepository: actual.(service.VideoRelayInlineQueueRepository), VideoRelayListRepository: actual.(service.VideoRelayListRepository),
				VideoRelayReconciliationRepository: actual.(service.VideoRelayReconciliationRepository), snapshot: fixtureVideoEvidenceSnapshot(t, fixture.UpstreamModel, quotaSource)}
			if mode == "fixed" {
				repo.snapshot = ""
			}
			if mode == "corrupt_hold" || mode == "corrupt_delete" || mode == "corrupt_key_delete" {
				repo.snapshot = `{"version":1,"mode":"reference_seconds","base_sale":"bad"}`
			}
			countedClient := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, countedDB)))
			h := newVideoRelayAuditRouterConfiguredClient(t, countedDB, countedClient, repo, rdb, func(cfg *config.Config) { cfg.Gateway.MaxBodySize = 512 * 1024 })
			sample := func() [3]int32 {
				return [3]int32{counts.queries.Load(), counts.redisCommands.Load(), counts.redisRoundTrips.Load()}
			}
			measure := func(name string, fn func()) [3]int32 {
				before := sample()
				fn()
				after := sample()
				for i := range after {
					after[i] -= before[i]
				}
				t.Logf("mode=%s action=%s SQL=%d Redis commands=%d client round trips=%d", mode, name, after[0], after[1], after[2])
				return after
			}
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, fixture.APIKeyID)
			require.NoError(t, err)
			var accepted *httptest.ResponseRecorder
			measure("submit", func() {
				accepted = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
			})
			fixture.TaskID = inlineAcceptedID(t, accepted)
			var claim *service.VideoRelayTask
			measure("claim_queue", func() { claim, e = repo.ClaimQueue(ctx) })
			require.NoError(t, e)
			require.NotNil(t, claim)
			require.Equal(t, fixture.TaskID, claim.TaskID)
			measure("send_queue", func() { h.tracker.ProcessQueueClaim(ctx, claim) })
			require.EqualValues(t, 1, post.Load())
			get := func() *service.VideoRelayTask {
				v, e := actual.Get(ctx, fixture.TaskID, fixture.UserID, fixture.APIKeyID)
				require.NoError(t, e)
				return v
			}
			checkPending := func() {
				p := get()
				require.True(t, p.BillingPending())
				require.Equal(t, service.VideoRelayStatusInProgress, p.Status)
				require.Equal(t, 100, p.Progress)
				require.Equal(t, "reconciling", service.VideoRelayCustomerBilling(p).State)
				require.False(t, p.CanDownload())
				assertVideoRelayFunds(t, integrationDB, fixture, 9.5, .5, 0)
				for _, web := range []bool{true, false} {
					page, e := repo.ListVideoRelay(ctx, service.VideoRelayListFilter{UserID: fixture.UserID, APIKeyID: fixture.APIKeyID, Web: web, Limit: 10})
					require.NoError(t, e)
					require.Len(t, page.Rows, 1)
					require.Equal(t, "reconciling", service.VideoRelayCustomerBilling(&page.Rows[0].Task).State)
				}
				admin, _, e := actual.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: fixture.TaskID}, 0, 10)
				require.NoError(t, e)
				require.Len(t, admin, 1)
				require.Equal(t, "reconciling", admin[0].Billing.State)
				scoped := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read"}}}}})
				item, e := actual.(*videoRelayRepository).GetScopedVideoTask(scoped, fixture.TaskID, false)
				require.NoError(t, e)
				require.Equal(t, "reconciling", item.Billing.State)

			}
			due := func() *service.VideoRelayTask {
				makeVideoRelayTaskDue(t, integrationDB, fixture.TaskID)
				var c *service.VideoRelayTask
				var e error
				measure("claim_due", func() { c, e = repo.ClaimDue(ctx) })
				require.NoError(t, e)
				require.NotNil(t, c)
				require.Equal(t, fixture.TaskID, c.TaskID)
				return c
			}
			track := func() [3]int32 {
				c := due()
				return measure("process_claim", func() { h.tracker.ProcessClaim(ctx, c) })
			}
			if mode == "fixed" {
				fixedTrack = track()
				require.Equal(t, service.VideoRelayCharged, get().BillingState)
				require.Zero(t, repo.marks.Load())
				require.Zero(t, repo.grants.Load())
				require.Zero(t, counts.mark.Load())
				require.Zero(t, counts.grant.Load())

				require.Zero(t, logs.Load())
				require.Zero(t, ratio.Load())
				assertVideoRelayFunds(t, integrationDB, fixture, 9.5, 0, 1)
				return
			}
			if mode != "background" && mode != "immediate" {
				stale := due()
				// The legacy completion path must not charge a dynamic budget.
				_, _, e := actual.Settle(ctx, stale, service.VideoRelaySettlement{Completed: true})
				require.Error(t, e)
				var res *httptest.ResponseRecorder
				measure("foreground_completion", func() { res = videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+fixture.TaskID, "") })
				require.Equal(t, http.StatusOK, res.Code, res.Body.String())
				require.Contains(t, res.Body.String(), "reconciling")
				checkPending()
				// The already persisted pending read cannot issue status or log GET.
				before := status.Load()
				measure("pending_refresh", func() { res = videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+fixture.TaskID, "") })
				require.Equal(t, http.StatusOK, res.Code)
				require.Equal(t, before, status.Load())
				require.Zero(t, logs.Load())
				_, e = repo.VideoRelayReconciliationRepository.MarkVideoBillingCompletion(ctx, stale, nil, true, true)
				require.ErrorIs(t, e, service.ErrVideoRelayLeaseLost)
				old := *get()
				old.TrackingLease = nil
				old.Status = service.VideoRelayStatusQueued
				current, e := actual.UpdateProgress(ctx, &old, service.VideoRelayStatusQueued, 0)
				require.NoError(t, e)
				require.True(t, current.BillingPending())
				_, _, e = actual.Settle(ctx, &old, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed})
				require.NoError(t, e)
				checkPending()
			}
			if mode == "immediate" {
				checkPending()
				require.Zero(t, status.Load())
				require.Zero(t, logs.Load())
			}
			if mode == "slot_busy" {
				account, e := NewAccountRepository(testEntClient(t), integrationDB, nil).GetByID(ctx, fixture.AccountID)
				require.NoError(t, e)
				cache := NewConcurrencyCache(rdb, 1, 10)
				for i := 0; i < account.Concurrency; i++ {
					id := fmt.Sprintf("fixture-busy-%d", i)
					ok, e := cache.AcquireAccountSlot(ctx, fixture.AccountID, account.Concurrency, id)
					require.NoError(t, e)
					require.True(t, ok)
				}
				track()
				require.Zero(t, repo.grants.Load())
				require.Zero(t, counts.grant.Load())
				require.Zero(t, logs.Load())
				checkPending()
				for i := 0; i < account.Concurrency; i++ {
					require.NoError(t, cache.ReleaseAccountSlot(ctx, fixture.AccountID, fmt.Sprintf("fixture-busy-%d", i)))
				}
			}
			if mode == "deadline" {
				_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_completion_observed_at=clock_timestamp()-interval '121 seconds' WHERE task_id=$1", fixture.TaskID)
				require.NoError(t, e)
			}
			if mode == "delete" {
				_, e = integrationDB.ExecContext(ctx, "UPDATE api_keys SET deleted_at=clock_timestamp() WHERE id=$1", fixture.APIKeyID)
				require.NoError(t, e)
			}
			if mode == "retry" || mode == "rollback" {
				for i := 1; i <= 2; i++ {
					track()
					checkPending()
					r, e := get().ReadReconciliation()
					require.NoError(t, e)
					require.Equal(t, i, r.LogAttempts)
					require.Nil(t, r.RatioOwnerAttempt)
					require.EqualValues(t, i, logs.Load())
					require.Zero(t, ratio.Load())
				}
			}
			if mode == "rollback" {
				id := get().UsageRequestID()
				_, e = integrationDB.ExecContext(ctx, "ALTER TABLE usage_logs ADD CONSTRAINT reconcile_fixture_rollback CHECK (request_id <> "+pq.QuoteLiteral(id)+")")
				require.NoError(t, e)
				track()
				_, e = integrationDB.ExecContext(ctx, "ALTER TABLE usage_logs DROP CONSTRAINT reconcile_fixture_rollback")
				require.NoError(t, e)
				checkPending()
				state, e := get().ReadReconciliation()
				require.NoError(t, e)
				require.NotNil(t, state.Facts)
				require.Equal(t, "2", *state.Facts.ReferenceSeconds)
				require.EqualValues(t, 3, logs.Load())
				require.Equal(t, 3, state.LogAttempts)
			}
			if mode == "corrupt_hold" || mode == "corrupt_delete" || mode == "corrupt_key_delete" {
				_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET hold_amount=123456789.12345677,total_cost=123456789.12345677 WHERE task_id=$1", fixture.TaskID)
				require.NoError(t, e)
				_, e = integrationDB.ExecContext(ctx, "UPDATE users SET balance=0,frozen_balance=123456789.12345677 WHERE id=$1", fixture.UserID)
				require.NoError(t, e)
				if mode == "corrupt_delete" {
					_, e = integrationDB.ExecContext(ctx, "UPDATE users SET deleted_at=clock_timestamp() WHERE id=$1", fixture.UserID)
					require.NoError(t, e)
				}
				if mode == "corrupt_key_delete" {
					_, e = integrationDB.ExecContext(ctx, "UPDATE api_keys SET deleted_at=clock_timestamp() WHERE id=$1", fixture.APIKeyID)
					require.NoError(t, e)
				}
			}
			finalTrack := track()
			if mode == "background" {
				// Only the additional durable observation/authorization
				// statement separates the two otherwise identical tracker rounds.
				require.Equal(t, fixedTrack[0]+1, finalTrack[0])
				require.Equal(t, fixedTrack[1], finalTrack[1])
				require.Equal(t, fixedTrack[2], finalTrack[2])
			}
			result := get()
			if mode == "delete" {
				require.Equal(t, service.VideoRelayRefunded, result.BillingState)
				require.Zero(t, logs.Load())
				assertVideoRelayFunds(t, integrationDB, fixture, 10, 0, 0)
				return
			}
			if mode == "corrupt_delete" || mode == "corrupt_key_delete" {
				require.Equal(t, service.VideoRelayRefunded, result.BillingState)
				require.False(t, result.CanDownload())
			} else {
				require.Equal(t, service.VideoRelayCharged, result.BillingState)
				require.True(t, result.CanDownload())
			}
			billing := service.VideoRelayCustomerBilling(result)
			if mode == "corrupt_hold" || mode == "corrupt_delete" || mode == "corrupt_key_delete" {
				require.Equal(t, "0.00000000", *billing.ChargedAmount)
				require.Equal(t, "123456789.12345677", *billing.RefundedAmount)
				var balance, frozen string
				require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance::text,frozen_balance::text FROM users WHERE id=$1", fixture.UserID).Scan(&balance, &frozen))
				require.Equal(t, "123456789.12345677", balance)
				require.Equal(t, "0.00000000", frozen)
				require.Zero(t, logs.Load())
				return
			}
			if mode == "ratio_mismatch" {
				require.Equal(t, "0.30000000", *billing.ChargedAmount)
				require.Equal(t, "base_fallback", *billing.Basis)
				require.EqualValues(t, 1, logs.Load())
				require.EqualValues(t, 1, ratio.Load())
				require.Contains(t, string(result.BillingReconciliationRaw), "quota_ratio_changed")
				assertVideoRelayFunds(t, integrationDB, fixture, 9.7, 0, 1)
			} else if mode == "deadline" {
				require.Equal(t, "0.30000000", *billing.ChargedAmount)
				require.Equal(t, "base_fallback", *billing.Basis)
				require.Zero(t, logs.Load())
				assertVideoRelayFunds(t, integrationDB, fixture, 9.7, 0, 1)
			} else {
				require.Equal(t, "0.38000000", *billing.ChargedAmount)
				require.Equal(t, "0.12000000", *billing.RefundedAmount)
				require.Equal(t, "2", *billing.ReferenceSeconds)
				require.Equal(t, "reference_seconds", *billing.Basis)
				assertVideoRelayFunds(t, integrationDB, fixture, 9.62, 0, 1)
				if mode == "retry" || mode == "rollback" {
					require.EqualValues(t, 3, logs.Load())
					require.EqualValues(t, 1, ratio.Load())
				} else {
					require.EqualValues(t, 1, logs.Load())
					require.Zero(t, ratio.Load())
				}
			}
			require.EqualValues(t, 1, repo.marks.Load())
			expectedGrants, expectedFinishes := int32(1), int32(0)
			switch mode {
			case "background", "deadline":
				expectedGrants = 0
			case "retry":
				expectedGrants, expectedFinishes = 3, 2
			case "rollback":
				expectedGrants, expectedFinishes = 3, 3
			case "slot_busy":
				expectedFinishes = 1
			}
			require.Equal(t, expectedGrants, repo.grants.Load())
			require.Equal(t, expectedFinishes, repo.finishes.Load())
			expectedMarkSQL := repo.marks.Load()
			if mode != "background" && mode != "immediate" {
				expectedMarkSQL++
			} // explicit stale-lease CAS test
			require.Equal(t, expectedMarkSQL, counts.mark.Load())
			require.Equal(t, repo.grants.Load(), counts.grant.Load())

			t.Logf("mode=%s mark SQL=%d grant SQL=%d finish operations=%d log GET=%d ratio GET=%d snapshot bytes=%d evidence bytes=%d", mode, repo.marks.Load(), repo.grants.Load(), repo.finishes.Load(), logs.Load(), ratio.Load(), len(result.BillingSnapshotRaw), len(result.BillingReconciliationRaw))
			require.NotContains(t, string(result.BillingReconciliationRaw), "video_pricing")
			require.NotContains(t, string(result.BillingReconciliationRaw), "计算参数")
			for _, web := range []bool{true, false} {
				page, e := repo.ListVideoRelay(ctx, service.VideoRelayListFilter{UserID: fixture.UserID, APIKeyID: fixture.APIKeyID, Web: web, Limit: 10})
				require.NoError(t, e)
				require.Len(t, page.Rows, 1)
				require.Equal(t, billing, service.VideoRelayCustomerBilling(&page.Rows[0].Task))
			}
			if mode != "deadline" {
				require.Contains(t, string(result.BillingReconciliationRaw), "final")
			}
			require.False(t, strings.Contains(string(result.BillingReconciliationRaw), "synthetic-reconcile-provider"))
			if mode == "foreground" {
				for _, raw := range []string{
					`{"version":2,"log_attempts":1,"summary":{"basis":"reference_seconds","reference_seconds":"2","facts":{"reference_quality":"verified","reference_seconds":"2"}}}`,
					`{"version":1,"log_attempts":1,"summary":{"basis":"reference_seconds","reference_seconds":"2","facts":{"reference_quality":"verified","reference_seconds":2}}}`,
				} {
					_, e := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_reconciliation=$2::jsonb WHERE task_id=$1", fixture.TaskID, raw)
					require.NoError(t, e)
					want := service.VideoRelayCustomerBilling(get())
					require.Nil(t, want.ReferenceSeconds)
					for _, web := range []bool{false, true} {
						page, e := repo.ListVideoRelay(ctx, service.VideoRelayListFilter{UserID: fixture.UserID, APIKeyID: fixture.APIKeyID, Web: web, Limit: 10})
						require.NoError(t, e)
						require.Equal(t, want, service.VideoRelayCustomerBilling(&page.Rows[0].Task))
					}
					rows, _, e := actual.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: fixture.TaskID}, 0, 10)
					require.NoError(t, e)
					require.Equal(t, want, rows[0].Billing)
					scoped := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read"}}}}})
					row, e := actual.(*videoRelayRepository).GetScopedVideoTask(scoped, fixture.TaskID, false)
					require.NoError(t, e)
					require.Equal(t, want, row.Billing)
				}
			}
		})
	}
}

func TestVideoRelayReconciliationDurableGrantLeaseCAS(t *testing.T) {
	ctx := context.Background()
	actual := NewVideoRelayRepository(integrationDB)
	task := newVideoRelayTask(t, 10, .5)
	task.Seconds = 5
	task.TotalCost = .5
	task.RateMultiplier = 1
	// Obtain original fixed send and then write the isolated test snapshot.
	require.NoError(t, actual.Reserve(ctx, &task))
	sent, e := actual.AcquireSend(ctx, &task)
	require.NoError(t, e)
	accepted, e := actual.RecordSubmission(ctx, sent, "fixture-request", "fixture-task-id")
	require.NoError(t, e)
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_snapshot=$2::jsonb,upstream_cost=.2 WHERE task_id=$1", task.TaskID, fixtureVideoEvidenceSnapshot(t, task.UpstreamModel, "status"))
	require.NoError(t, e)
	accepted, e = actual.Get(ctx, accepted.TaskID, accepted.UserID, accepted.APIKeyID)
	require.NoError(t, e)
	rec := actual.(service.VideoRelayReconciliationRepository)
	marked, e := rec.MarkVideoBillingCompletion(ctx, accepted, nil, false, false)
	require.NoError(t, e)
	require.True(t, marked.BillingPending())
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	claim, e := actual.ClaimDue(ctx)
	require.NoError(t, e)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	first, e := rec.ReserveVideoReconcileAttempt(ctx, claim, true)
	require.NoError(t, e)
	require.False(t, first.BillingGrantedAt.IsZero())
	_, e = rec.ReserveVideoReconcileAttempt(ctx, claim, true)
	require.ErrorIs(t, e, service.ErrVideoRelayLeaseLost)
	state, e := first.ReadReconciliation()
	require.NoError(t, e)
	require.Equal(t, 1, state.LogAttempts)
	require.Equal(t, 1, *state.RatioOwnerAttempt)
	// Simulated worker death: do not release the ratio authorization.
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	secondClaim, e := actual.ClaimDue(ctx)
	require.NoError(t, e)
	require.NotNil(t, secondClaim)
	second, e := rec.ReserveVideoReconcileAttempt(ctx, secondClaim, true)
	require.NoError(t, e)
	state, e = second.ReadReconciliation()
	require.NoError(t, e)
	require.Equal(t, 2, state.LogAttempts)
	require.Equal(t, 1, *state.RatioOwnerAttempt)
	_, e = actual.FinishClaim(ctx, first, service.VideoRelayTrackingFinish{Reconciliation: &service.VideoRelayReconcileFinish{Attempt: 1, ReleaseRatio: true}})
	require.ErrorIs(t, e, service.ErrVideoRelayLeaseLost)
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_completion_observed_at=clock_timestamp()-interval '121 seconds' WHERE task_id=$1", task.TaskID)
	require.NoError(t, e)
	_, e = rec.ReserveVideoReconcileAttempt(ctx, second, true)
	require.ErrorIs(t, e, service.ErrVideoRelayLeaseLost)
	// Clean up via the existing proven-completion fallback rather than
	// leaving a held fixture eligible for other integration workers.
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	final, e := actual.ClaimDue(ctx)
	require.NoError(t, e)
	require.NotNil(t, final)
	d := &service.VideoRelayReconcileDecision{Reason: "billing_budget_exhausted"}
	amounts, _ := service.CalculateVideoRelayReconcileDecision(final, d)
	updated, _, e := actual.Settle(ctx, final, service.VideoRelaySettlement{Completed: true, Amounts: &amounts, Reconciliation: d, BuildBilling: func(*service.VideoRelayTask, *service.VideoRelayBillingSources, service.VideoRelaySettlementAmounts) service.UsageBillingCommand {
		return service.UsageBillingCommand{}
	}})
	require.NoError(t, e)
	require.Equal(t, service.VideoRelayCharged, updated.BillingState)
	assertVideoRelayFunds(t, integrationDB, task, 9.7, 0, 1)
}

func TestVideoRelayReconciliationLeaseExpiresWhileWaitingForRow(t *testing.T) {
	ctx := context.Background()
	actual := NewVideoRelayRepository(integrationDB)
	task := newVideoRelayTask(t, 10, .5)
	task.Seconds, task.TotalCost, task.RateMultiplier = 5, .5, 1
	require.NoError(t, actual.Reserve(ctx, &task))
	sent, e := actual.AcquireSend(ctx, &task)
	require.NoError(t, e)
	accepted, e := actual.RecordSubmission(ctx, sent, "fixture-request-lock", "fixture-task-lock")
	require.NoError(t, e)
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_snapshot=$2::jsonb,upstream_cost=.2 WHERE task_id=$1", task.TaskID, fixtureVideoEvidenceSnapshot(t, task.UpstreamModel, "status"))
	require.NoError(t, e)
	accepted, e = actual.Get(ctx, accepted.TaskID, accepted.UserID, accepted.APIKeyID)
	require.NoError(t, e)
	rec := actual.(service.VideoRelayReconciliationRepository)
	waitExpired := func(row *service.VideoRelayTask, call func() error) {
		t.Helper()
		var lease time.Time
		e := integrationDB.QueryRowContext(ctx, "UPDATE video_relay_tasks SET next_check_at=clock_timestamp()+interval '300 milliseconds' WHERE task_id=$1 RETURNING next_check_at", task.TaskID).Scan(&lease)
		require.NoError(t, e)
		row.TrackingLease = &lease
		tx, e := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, e)
		defer tx.Rollback()
		var id string
		e = tx.QueryRowContext(ctx, "SELECT task_id FROM video_relay_tasks WHERE task_id=$1 FOR UPDATE", task.TaskID).Scan(&id)
		require.NoError(t, e)
		ch := make(chan error, 1)
		go func() { ch <- call() }()
		time.Sleep(450 * time.Millisecond)
		require.NoError(t, tx.Commit())
		require.ErrorIs(t, <-ch, service.ErrVideoRelayLeaseLost)
	}
	waitExpired(accepted, func() error { _, e := rec.MarkVideoBillingCompletion(ctx, accepted, nil, true, true); return e })
	accepted.TrackingLease = nil
	marked, e := rec.MarkVideoBillingCompletion(ctx, accepted, nil, false, false)
	require.NoError(t, e)
	require.True(t, marked.BillingPending())
	waitExpired(marked, func() error { _, e := rec.ReserveVideoReconcileAttempt(ctx, marked, true); return e })
	current, e := actual.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, e)
	state, e := current.ReadReconciliation()
	require.NoError(t, e)
	require.Zero(t, state.LogAttempts)
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_completion_observed_at=clock_timestamp()-interval '121 seconds' WHERE task_id=$1", task.TaskID)
	require.NoError(t, e)
	makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
	claim, e := actual.ClaimDue(ctx)
	require.NoError(t, e)
	require.Equal(t, task.TaskID, claim.TaskID)
	d := &service.VideoRelayReconcileDecision{Reason: "billing_budget_exhausted"}
	a, _ := service.CalculateVideoRelayReconcileDecision(claim, d)
	_, _, e = actual.Settle(ctx, claim, service.VideoRelaySettlement{Completed: true, Amounts: &a, Reconciliation: d, BuildBilling: func(*service.VideoRelayTask, *service.VideoRelayBillingSources, service.VideoRelaySettlementAmounts) service.UsageBillingCommand {
		return service.UsageBillingCommand{}
	}})
	require.NoError(t, e)
}
