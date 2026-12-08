//go:build integration && !red_old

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
	"github.com/stretchr/testify/require"
)

func TestVideoRelayBillingManagementRealAdmissionSettlementAndReview(t *testing.T) {
	ctx := context.Background()
	fixture := newVideoRelayTask(t, 10, .5)
	var posts, logs, status, ratios atomic.Int32
	var quota atomic.Int64
	quota.Store(130000)
	var seconds atomic.Int64
	seconds.Store(2)
	var empty, failed atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-New-Api-Version", "fixture-paid-v1")
		switch {
		case r.Method == http.MethodPost:
			n := posts.Add(1)
			w.Header().Set("X-Oneapi-Request-Id", fmt.Sprintf("review-request-%d", n))
			_, _ = fmt.Fprintf(w, `{"id":"review-task-%d","status":"queued"}`, n)
		case r.URL.Path == "/api/status":
			ratios.Add(1)
			require.Empty(t, r.Header.Get("Authorization"))
			_, _ = io.WriteString(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
		case r.URL.Path == "/api/log/token":
			logs.Add(1)
			if empty.Load() {
				_, _ = io.WriteString(w, `{"success":true,"data":[]}`)
				return
			}
			rows := []map[string]any{}
			for n := int32(1); n <= posts.Load(); n++ {
				q := quota.Load()
				if n > 1 {
					q = 100000
				}
				content := fmt.Sprintf("操作 multiGenerate, 计算参数：seconds: 5.00, ref_video_seconds: %d.00, has_ref_video: 1.00, resolution_p: 480.00，多参计费（输出时长×分辨率单价 + 参考视频时长×单价 + 参考音频时长×单价 + 按条价）", seconds.Load())
				if n > 1 {
					content = "操作 multiGenerate, 计算参数：seconds: 5.00, has_ref_video: 0.00, resolution_p: 480.00，多参计费"
				}
				rows = append(rows, map[string]any{"type": 2, "quota": q, "created_at": 10, "model_name": fixture.UpstreamModel, "request_id": fmt.Sprintf("review-request-%d", n), "content": content, "other": map[string]any{"task_id": fmt.Sprintf("review-task-%d", n), "request_path": "/v1/videos"}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "data": rows})
		default:
			status.Add(1)
			id := strings.TrimPrefix(r.URL.Path, "/v1/videos/")
			state := "completed"
			if failed.Load() {
				state = "failed"
			}
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":%q}`, id, state)
		}
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, fixture, provider.URL, "synthetic-billing-management")
	client := testEntClient(t)
	accounts := NewAdminAccountRepository(client, integrationDB, nil)
	a, e := accounts.GetByID(ctx, fixture.AccountID)
	require.NoError(t, e)
	rule := func(base, ref float64, dynamic bool) service.VideoRelayPriceRule {
		r := service.VideoRelayPriceRule{Resolution: "480p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerSecond, Price: &base, HasReferenceVideo: dynamic}
		if dynamic {
			r.ReferenceBillingMode = service.VideoRelayReferenceSecondsMode
			r.ReferencePrice = &ref
		}
		return r
	}
	a.Credentials["openai_videos"] = map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "reference_limits": map[string]any{"max_videos": 2, "max_images": 1, "max_total": 2, "allow_image_base64": true, "image_base64_max_bytes": 100000, "base64_total_max_bytes": 100000, "reference_resolutions": []string{"480p"}}, "reference_upstream_limits": map[string]any{"video_total_le_output": true}, "cost_rules": []service.VideoRelayPriceRule{rule(.04, 0, false), rule(.04, .03, true)}}
	require.NoError(t, accounts.Update(ctx, a))
	groups := NewGroupRepository(client, integrationDB)
	group, e := groups.GetByID(ctx, fixture.GroupID)
	require.NoError(t, e)
	group.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{fixture.Model}, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{rule(.10, 0, false), rule(.10, .05, true)}}}
	require.NoError(t, groups.Update(ctx, group))
	cfg := &config.Config{RunMode: config.RunModeStandard}
	admin := service.NewAdminService(cfg, nil, NewAdminGroupRepository(client, integrationDB), accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	profile := map[string]any{"id": "newapi_token_log_v1", "expected_version": "fixture-paid-v1", "initial_reference_seconds_final": true, "finality": "completed_bill_final", "models": map[string][]string{fixture.UpstreamModel: {"480p"}}, "fixed_net_models": map[string][]string{fixture.UpstreamModel: {"480p"}}, "quota_source": "status", "expected_qpu": "500000", "unit_factor": "1", "proof_note": "synthetic verified fixture", "confirm_verified": true}
	confirmed, e := admin.UpdateAccount(ctx, fixture.AccountID, &service.UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{service.VideoRelayEvidenceProfileKey: profile}})
	require.NoError(t, e)
	require.Equal(t, true, service.VideoRelayEvidencePublic(confirmed)["verified"])
	quoteGroups, quoteAccounts, e := groups.(*groupRepository).LoadVideoRelayComparison(ctx, nil, []int64{fixture.AccountID})
	require.NoError(t, e)
	require.Len(t, quoteGroups, 1)
	require.Len(t, quoteAccounts, 1)
	for _, warning := range service.CompareVideoRelayPrices(quoteAccounts[0], quoteGroups[0]) {
		require.Zero(t, warning.MissingReasons["reference_evidence_unverified"])
	}
	quoteWire, e := json.Marshal(quoteAccounts[0])
	require.NoError(t, e)
	require.NotContains(t, string(quoteWire), "api_key")
	require.NotContains(t, string(quoteWire), "synthetic-billing-management")
	require.NotContains(t, string(quoteWire), "verified_config_hash")
	counts := &videoReconcileIO{}
	conn, e := pq.NewConnector(integrationDSN)
	require.NoError(t, e)
	countedDB := sql.OpenDB(videoReconcileSQLConnector{Connector: conn, counts: counts})
	defer countedDB.Close()
	countedClient := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, countedDB)))
	rdb := testRedis(t)
	rdb.AddHook(counts)
	repo := NewVideoRelayRepository(countedDB)
	queue := repo.(service.VideoRelayQueueRepository)
	netRepo := repo.(service.VideoRelayNetCheckRepository)
	h := newVideoRelayAuditRouterConfiguredClient(t, countedDB, countedClient, repo, rdb, func(cfg *config.Config) {
		cfg.Gateway.MaxBodySize = 512 * 1024
		cfg.Gateway.TextMaxBodySize = 512 * 1024
		cfg.Gateway.RequestBodyMemoryBudgetBytes = 1024 * 1024
	})
	relay := service.NewVideoRelayService(repo, h.gateway, nil)
	key, e := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, fixture.APIKeyID)
	require.NoError(t, e)
	submit := func(ref bool, inline bool) *service.VideoRelayTask {
		body := `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p"}`
		if ref {
			body = `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p","videos":["https://fixture.invalid/video.mp4"]}`
		}
		if inline {
			body = `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p","images":["` + strings.Repeat("A", 64*1024) + `"]}`
		}
		accepted := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", body)
		id := inlineAcceptedID(t, accepted)
		current, e := repo.Get(ctx, id, fixture.UserID, fixture.APIKeyID)
		require.NoError(t, e)
		require.Equal(t, ref, current.HasDynamicBilling())
		var raw []byte
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review FROM video_relay_tasks WHERE task_id=$1", id).Scan(&raw))
		require.Empty(t, raw)
		claim, e := queue.ClaimQueue(ctx)
		require.NoError(t, e)
		require.NotNil(t, claim)
		require.Equal(t, id, claim.TaskID)
		beforeSQL, beforeRedis, beforeRounds := counts.queries.Load(), counts.redisCommands.Load(), counts.redisRoundTrips.Load()
		h.tracker.ProcessQueueClaim(ctx, claim)
		t.Logf("fixed=%v inline=%v send SQL=%d Redis=%d client round trips=%d", !ref, inline, counts.queries.Load()-beforeSQL, counts.redisCommands.Load()-beforeRedis, counts.redisRoundTrips.Load()-beforeRounds)
		current, e = repo.Get(ctx, id, fixture.UserID, fixture.APIKeyID)
		require.NoError(t, e)
		require.NotNil(t, current.SentAt)
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review FROM video_relay_tasks WHERE task_id=$1", id).Scan(&raw))
		if ref {
			require.Empty(t, raw)
		} else {
			prior, e := service.DecodeVideoRelayBillingReview(raw)
			require.NoError(t, e)
			require.NotNil(t, prior.AdmissionProfile)
			require.True(t, prior.AdmissionProfile.FixedNetOnly)
			t.Logf("fixed admission bytes=%d", len(raw))
		}
		return current
	}
	finish := func(task *service.VideoRelayTask) *service.VideoRelayTask {
		makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
		claim, e := repo.ClaimDue(ctx)
		require.NoError(t, e)
		require.NotNil(t, claim)
		require.Equal(t, task.TaskID, claim.TaskID)
		h.tracker.ProcessClaim(ctx, claim)
		current, e := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		require.NoError(t, e)
		require.Equal(t, service.VideoRelayCharged, current.BillingState)
		return current
	}
	dynamic := submit(true, false)
	require.Equal(t, "0.75000000", dynamic.HoldAmountText)
	dynamic = finish(dynamic)
	require.Equal(t, "0.60000000", *dynamic.ChargedAmountText)
	require.EqualValues(t, 1, logs.Load())
	require.EqualValues(t, 1, ratios.Load())
	automatic := append([]byte(nil), dynamic.BillingReconciliationRaw...)
	var stats string
	var rate *float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT account_stats_cost::text,account_rate_multiplier FROM usage_logs WHERE request_id=$1", dynamic.UsageRequestID()).Scan(&stats, &rate))
	require.Equal(t, "0.2600000000", stats)
	require.Nil(t, rate)
	listStarted := time.Now()
	page, _, e := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: "verified"}, 0, 10)
	t.Logf("verified filter one-row fixture elapsed=%s settlement JSON bytes=%d", time.Since(listStarted), len(automatic))
	require.NoError(t, e)
	require.Len(t, page, 1)
	require.Equal(t, "0.26000000", *page[0].BillingCheck.Settlement.NetCost)
	require.True(t, page[0].BillingCheck.CanReview)
	manualStatusBefore := status.Load()
	manual := func(id string) (service.VideoRelayChargeCheckResult, error) {
		beforeSQL, beforeRedis, beforeRounds, beforeLog, beforeRatio := counts.queries.Load(), counts.redisCommands.Load(), counts.redisRoundTrips.Load(), logs.Load(), ratios.Load()
		res, e := relay.CheckUpstreamNetCharge(ctx, id)
		if e == nil {
			require.EqualValues(t, 3, counts.queries.Load()-beforeSQL)
			require.EqualValues(t, 1, logs.Load()-beforeLog)
			require.LessOrEqual(t, ratios.Load()-beforeRatio, int32(1))
			t.Logf("manual core SQL=%d Redis=%d client round trips=%d log=%d ratio=%d", counts.queries.Load()-beforeSQL, counts.redisCommands.Load()-beforeRedis, counts.redisRoundTrips.Load()-beforeRounds, logs.Load()-beforeLog, ratios.Load()-beforeRatio)
		}
		return res, e
	}
	first, e := manual(dynamic.TaskID)
	require.NoError(t, e)
	require.Equal(t, "confirmed", first.Outcome)
	require.EqualValues(t, 2, logs.Load())
	require.EqualValues(t, 2, ratios.Load())
	// Corrupt display fields must affect rows and count before paging.
	var validReview []byte
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review FROM video_relay_tasks WHERE task_id=$1", dynamic.TaskID).Scan(&validReview))
	for _, corrupt := range []struct{ path, value string }{
		{"{last_attempt,checked_at}", "\"invalid\""},
		{"{last_attempt,outcome}", "\"unverified\""},
		{"{last_attempt,costs,micro}", "{\"stats_cost\":\"+\"}"},
		{"{last_attempt,costs,micro}", "{\"net_cost\":\"+\"}"},
		{"{last_attempt,costs,micro}", "{\"net_cost\":\"-\"}"},
	} {
		_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_review=jsonb_set($2::jsonb,$3::text[],$4::jsonb) WHERE task_id=$1", dynamic.TaskID, string(validReview), corrupt.path, corrupt.value)
		require.NoError(t, e)
		for _, filter := range []string{"verified", "alert", "evidence_unreadable"} {
			items, total, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: filter}, 0, 10)
			require.NoError(t, err)
			if filter == "verified" {
				require.Empty(t, items)
				require.Zero(t, total)
			} else {
				require.Len(t, items, 1)
				require.EqualValues(t, 1, total)
				require.Equal(t, "alert", items[0].BillingCheck.State)
				require.Contains(t, items[0].BillingCheck.Flags, "evidence_unreadable")
				require.Nil(t, items[0].BillingCheck.Review)
			}
		}
	}
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_review=$2::jsonb WHERE task_id=$1", dynamic.TaskID, string(validReview))
	require.NoError(t, e)
	quota.Store(145000)
	seconds.Store(3)
	changed, e := manual(dynamic.TaskID)
	require.NoError(t, e)
	require.Contains(t, changed.BillingCheck.Flags, "changed_after_settlement")
	empty.Store(true)
	unknown, e := manual(dynamic.TaskID)
	require.NoError(t, e)
	require.Equal(t, "unverified", unknown.Outcome)
	require.Equal(t, "0.29000000", *unknown.BillingCheck.Review.LastSuccess.NetCost)
	require.Equal(t, "3", unknown.BillingCheck.Review.LastVerifiedReference.ReferenceSeconds)
	require.EqualValues(t, 3, ratios.Load())
	require.Equal(t, manualStatusBefore, status.Load())
	current, e := repo.Get(ctx, dynamic.TaskID, dynamic.UserID, dynamic.APIKeyID)
	require.NoError(t, e)
	require.Equal(t, automatic, current.BillingReconciliationRaw)
	require.Equal(t, *dynamic.ChargedAmountText, *current.ChargedAmountText)
	page, total, e := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: "alert"}, 0, 1)
	require.NoError(t, e)
	require.Len(t, page, 1)
	require.EqualValues(t, 1, total)
	outside, total, e := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: "alert"}, 2, 1)
	require.NoError(t, e)
	require.Empty(t, outside)
	require.EqualValues(t, 1, total)
	var oldReview []byte
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review FROM video_relay_tasks WHERE task_id=$1", dynamic.TaskID).Scan(&oldReview))
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_review=$2::jsonb WHERE task_id=$1", dynamic.TaskID, `{"version":99,"review_state":"verified"}`)
	require.NoError(t, e)
	bad, _, e := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: "alert"}, 0, 10)
	require.NoError(t, e)
	require.Len(t, bad, 1)
	require.Contains(t, bad[0].BillingCheck.Flags, "evidence_unreadable")
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_review=$2::jsonb WHERE task_id=$1", dynamic.TaskID, string(oldReview))
	require.NoError(t, e)
	scoped := func(perms ...string) context.Context {
		return adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: perms}}}})
	}
	scopedTask, e := repo.(*videoRelayRepository).GetScopedVideoTask(scoped("video_tasks.read"), dynamic.TaskID, false)
	require.NoError(t, e)
	require.False(t, scopedTask.BillingCheck.CanReview)
	_, e = relay.CheckUpstreamNetCharge(scoped("video_tasks.read"), dynamic.TaskID)
	require.ErrorIs(t, e, service.ErrVideoRelayNotFound)
	scopedTask, e = repo.(*videoRelayRepository).GetScopedVideoTask(scoped("video_tasks.read", "video_tasks.charge_check"), dynamic.TaskID, false)
	require.NoError(t, e)
	require.True(t, scopedTask.BillingCheck.CanReview)
	wire, _ := json.Marshal(scopedTask.BillingCheck)
	for _, private := range []string{"unit_factor", "contract_hash", "expected_qpu", "upstream_version", "admission_profile"} {
		require.NotContains(t, string(wire), private)
	}
	simple, e := repo.(*videoRelayRepository).GetScopedVideoTask(scoped("video_tasks.read"), dynamic.TaskID, true)
	require.NoError(t, e)
	require.Nil(t, simple.BillingCheck)
	empty.Store(false)
	// Complete-account grants and old charge grants use the same qualification,
	// credential-read and CAS scope, even when grants live in separate rules.
	full := accountOpsRepositoryContext(fixture.GroupID, service.PlatformOpenAI)
	mixed := accountOpsRepositoryContext(fixture.GroupID+999999, service.PlatformOpenAI)
	adminaccess.FromContext(mixed).Policy.Rules = append(adminaccess.FromContext(mixed).Policy.Rules,
		adminaccess.Rule{Permissions: []string{"video_tasks.read", "video_tasks.charge_check"}, GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{service.PlatformOpenAI}})
	moneyAndState := func() string {
		var value string
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT (to_jsonb(t)-'billing_review'-'upstream_charge_check')::text FROM video_relay_tasks t WHERE task_id=$1", dynamic.TaskID).Scan(&value))
		return value
	}
	businessBefore := moneyAndState()
	for _, actor := range []context.Context{full, mixed} {
		visible, err := repo.(*videoRelayRepository).GetScopedVideoTask(actor, dynamic.TaskID, false)
		require.NoError(t, err)
		require.True(t, visible.BillingCheck.CanReview)
		checked, err := relay.CheckUpstreamNetCharge(actor, dynamic.TaskID)
		require.NoError(t, err)
		require.Equal(t, "confirmed", checked.Outcome)
		require.Equal(t, businessBefore, moneyAndState(), "net review never changes customer funds or generation/settlement state")
	}
	lost, err := netRepo.GetAdminNetCheck(full, dynamic.TaskID)
	require.NoError(t, err)
	lostContract, err := lost.Contract()
	require.NoError(t, err)
	deniedReview := service.NextVideoRelayBillingReview(lost, lostContract, nil, "no_record", time.Now())
	var reviewBefore, reviewAfter string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review::text FROM video_relay_tasks WHERE task_id=$1", dynamic.TaskID).Scan(&reviewBefore))
	require.NoError(t, accounts.BindGroups(ctx, fixture.AccountID, nil))
	_, err = netRepo.SaveAdminNetCheck(full, lost, deniedReview, deniedReview)
	require.ErrorIs(t, err, service.ErrVideoRelayChargeChanged)
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review::text FROM video_relay_tasks WHERE task_id=$1", dynamic.TaskID).Scan(&reviewAfter))
	require.JSONEq(t, reviewBefore, reviewAfter, "losing scope denies the evidence CAS too")
	require.Equal(t, businessBefore, moneyAndState())
	beforeDeniedLogs := logs.Load()
	_, err = relay.CheckUpstreamNetCharge(full, dynamic.TaskID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	require.Equal(t, beforeDeniedLogs, logs.Load(), "out-of-scope review must not call upstream")
	require.NoError(t, accounts.BindGroups(ctx, fixture.AccountID, []int64{fixture.GroupID}))
	// The immediate POST response must share the very same display-state
	// classification and invalid-summary handling as the subsequent list.
	quota.Store(130000)
	seconds.Store(2)
	_, e = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET billing_reconciliation=jsonb_set(billing_reconciliation,'{summary,costs,net_quality}','"observed"'::jsonb) WHERE task_id=$1`, dynamic.TaskID)
	require.NoError(t, e)
	post, e := manual(dynamic.TaskID)
	require.NoError(t, e)
	require.Equal(t, "confirmed", post.Outcome)
	require.Equal(t, "alert", post.BillingCheck.State)
	require.Contains(t, post.BillingCheck.Flags, "evidence_unreadable")
	require.Nil(t, post.BillingCheck.Settlement.NetCost)
	afterPost, _, e := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: dynamic.TaskID, BillingCheck: "alert"}, 0, 10)
	require.NoError(t, e)
	require.Len(t, afterPost, 1)
	require.Equal(t, afterPost[0].BillingCheck.State, post.BillingCheck.State)
	require.ElementsMatch(t, afterPost[0].BillingCheck.Flags, post.BillingCheck.Flags)
	require.Equal(t, afterPost[0].BillingCheck.Settlement.NetCost, post.BillingCheck.Settlement.NetCost)
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_reconciliation=$2::jsonb,billing_review=$3::jsonb WHERE task_id=$1", dynamic.TaskID, string(automatic), string(oldReview))
	require.NoError(t, e)
	// The original dynamic order keeps its frozen status ratio contract.
	// A newly confirmed fixed contract uses its verified fixed ratio.
	profile["quota_source"] = "fixed"
	confirmed, e = admin.UpdateAccount(ctx, fixture.AccountID, &service.UpdateAccountInput{OrdinaryVideoForm: true, Credentials: map[string]any{service.VideoRelayEvidenceProfileKey: profile}})
	require.NoError(t, e)
	require.Equal(t, true, service.VideoRelayEvidencePublic(confirmed)["verified"])
	beforeLogs := logs.Load()
	beforeRatios := ratios.Load()
	fixed := finish(submit(false, false))
	require.Equal(t, "0.50000000", *fixed.ChargedAmountText)
	require.Equal(t, beforeLogs, logs.Load())
	check, e := manual(fixed.TaskID)
	require.NoError(t, e)
	require.Equal(t, "confirmed", check.Outcome)
	require.Equal(t, "0.20000000", *check.BillingCheck.Review.LastSuccess.NetCost)
	require.Nil(t, check.BillingCheck.Review.LastVerifiedReference)
	require.Equal(t, "verified", check.BillingCheck.State)
	require.NotContains(t, check.BillingCheck.Flags, "baseline_incompatible")
	require.Equal(t, beforeRatios, ratios.Load())
	// Two administrators' snapshots cannot both win a write; admission is immutable.
	one, e := netRepo.GetAdminNetCheck(ctx, fixed.TaskID)
	require.NoError(t, e)
	two, e := netRepo.GetAdminNetCheck(ctx, fixed.TaskID)
	require.NoError(t, e)
	contract, e := one.Contract()
	require.NoError(t, e)
	later := service.NextVideoRelayBillingReview(one, contract, nil, "no_record", time.Now())
	_, e = netRepo.SaveAdminNetCheck(ctx, one, later, later)
	require.NoError(t, e)
	_, e = netRepo.SaveAdminNetCheck(ctx, two, later, later)
	require.ErrorIs(t, e, service.ErrVideoRelayChargeChanged)
	// Inline final grant uses the same verified fixed admission.
	inline := finish(submit(false, true))
	require.Equal(t, "0.50000000", *inline.ChargedAmountText)
	// Failed tasks refund customers; a later verified provider net charge
	// is an independent alert, never an entry into the old risk filter.
	failed.Store(true)
	failedTask := submit(false, false)
	makeVideoRelayTaskDue(t, integrationDB, failedTask.TaskID)
	failedClaim, e := repo.ClaimDue(ctx)
	require.NoError(t, e)
	require.Equal(t, failedTask.TaskID, failedClaim.TaskID)
	beforeFailureLogs := logs.Load()
	h.tracker.ProcessClaim(ctx, failedClaim)
	require.Equal(t, beforeFailureLogs, logs.Load())
	failedTask, e = repo.Get(ctx, failedTask.TaskID, failedTask.UserID, failedTask.APIKeyID)
	require.NoError(t, e)
	require.Equal(t, service.VideoRelayRefunded, failedTask.BillingState)
	checkedFailure, e := manual(failedTask.TaskID)
	require.NoError(t, e)
	require.Equal(t, "confirmed", checkedFailure.Outcome)
	require.False(t, checkedFailure.Risk)
	require.Contains(t, checkedFailure.BillingCheck.Flags, "failed_provider_charge")
	var usage int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM usage_logs WHERE request_id=$1", failedTask.UsageRequestID()).Scan(&usage))
	require.Zero(t, usage)
	failed.Store(false)
	// Ordinary historical fixed tasks never gain an admission proof.
	old := newVideoRelayTask(t, 10, .5)
	require.NoError(t, repo.Reserve(ctx, &old))
	sent, e := repo.AcquireSend(ctx, &old)
	require.NoError(t, e)
	accepted, e := repo.RecordSubmission(ctx, sent, "historic-request", "historic-task")
	require.NoError(t, e)
	_, _, e = repo.Settle(ctx, accepted, service.VideoRelaySettlement{Completed: true})
	require.NoError(t, e)
	_, e = netRepo.GetAdminNetCheck(ctx, old.TaskID)
	require.ErrorIs(t, e, service.ErrVideoRelayNotFound)
	// Existing canonical ownership conflict invalidates only this attempt,
	// not the previous verified result, the old risk check or the money.
	_, e = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_site_fingerprint=$2,upstream_credential_fingerprint=$3,upstream_request_id=$4 WHERE task_id=$1", old.TaskID, fixed.SiteFingerprint, fixed.CredentialFingerprint, fixed.UpstreamRequestID)
	require.NoError(t, e)
	conflictResult, e := manual(fixed.TaskID)
	require.NoError(t, e)
	require.Equal(t, "unverified", conflictResult.Outcome)
	require.Equal(t, "conflict", conflictResult.Reason)
	require.Equal(t, "0.20000000", *conflictResult.BillingCheck.Review.LastSuccess.NetCost)
	// Freeze two orders under the verified current profile; revoke while
	// queued. Dynamic must refund unsent; fixed still sends without proof.
	dynamicPending := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p","videos":["https://fixture.invalid/video.mp4"]}`)
	dynamicPendingID := inlineAcceptedID(t, dynamicPending)
	fixedPending := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", videoRelayQueueFixtureBody)
	fixedPendingID := inlineAcceptedID(t, fixedPending)
	// Relevant bulk rotation and restoration must not revive the proof.
	_, e = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{fixture.AccountID}, Credentials: map[string]any{"api_key": "synthetic-rotated"}})
	require.NoError(t, e)
	_, e = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{fixture.AccountID}, Credentials: map[string]any{"api_key": "synthetic-billing-management"}})
	require.NoError(t, e)
	restored, e := accounts.GetByID(ctx, fixture.AccountID)
	require.NoError(t, e)
	require.Equal(t, false, service.VideoRelayEvidencePublic(restored)["verified"])
	beforeRevokedPosts := posts.Load()
	dc, e := queue.ClaimQueue(ctx)
	require.NoError(t, e)
	require.NotNil(t, dc)
	require.Equal(t, dynamicPendingID, dc.TaskID)
	h.tracker.ProcessQueueClaim(ctx, dc)
	dropped, e := repo.Get(ctx, dynamicPendingID, fixture.UserID, fixture.APIKeyID)
	require.NoError(t, e)
	require.Equal(t, service.VideoRelayRefunded, dropped.BillingState)
	require.Equal(t, service.VideoRelayNotSent, dropped.FailureReason)
	require.Nil(t, dropped.SentAt)
	require.Equal(t, beforeRevokedPosts, posts.Load())
	fc, e := queue.ClaimQueue(ctx)
	require.NoError(t, e)
	require.NotNil(t, fc)
	require.Equal(t, fixedPendingID, fc.TaskID)
	h.tracker.ProcessQueueClaim(ctx, fc)
	fixedSent, e := repo.Get(ctx, fixedPendingID, fixture.UserID, fixture.APIKeyID)
	require.NoError(t, e)
	require.NotNil(t, fixedSent.SentAt)
	var noProof []byte
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT billing_review FROM video_relay_tasks WHERE task_id=$1", fixedPendingID).Scan(&noProof))
	require.Empty(t, noProof)
	finish(fixedSent)
	_, e = netRepo.GetAdminNetCheck(ctx, fixedPendingID)
	require.ErrorIs(t, e, service.ErrVideoRelayNotFound)
}

// Historical P2 model matrix: public names are synthetic, model families,
// supported resolutions, reference-video cardinality and charging units
// follow the documented historical shapes. Rates are synthetic, not quotes.
func TestVideoRelayP4HistoricalModelsRealGateway(t *testing.T) {
	ctx := context.Background()
	fixture := newVideoRelayTask(t, 1000, 0)
	type row struct {
		name, unit string
		res        []string
		maxVideos  int
		single     bool
	}
	rows := []row{
		{"01-fast-item", service.VideoRelayPricePerItem, []string{"720p"}, 0, false},
		{"02-fast-006", service.VideoRelayPricePerSecond, []string{"720p"}, 0, false},
		{"03-mini-full", service.VideoRelayPricePerSecond, []string{"480p"}, 3, false},
		{"04-seedance25", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 10, false},
		{"05-wan30", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 5, false},
		{"06-seedance20", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 3, false},
		{"07-mini720", service.VideoRelayPricePerSecond, []string{"720p"}, 3, false},
		{"08-seedance25-native", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 10, false},
		{"09-seedance005", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 0, false},
		{"10-flash", service.VideoRelayPricePerSecond, []string{"480p", "720p"}, 5, false},
		{"11-pro-face", service.VideoRelayPricePerSecond, []string{"720p"}, 10, false},
		{"12-fast480", service.VideoRelayPricePerSecond, []string{"480p"}, 3, false},
		{"13-seedance1080", service.VideoRelayPricePerSecond, []string{"1080p"}, 10, false},
		{"14-grok-relay", service.VideoRelayPricePerSecond, []string{"720p"}, 0, false},
		{"15-muse", service.VideoRelayPricePerItem, []string{"720p"}, 0, false},
		{"16-omni-flash", service.VideoRelayPricePerSecond, []string{"720p"}, 0, false},
		{"17-omni-v2v", service.VideoRelayPricePerSecond, []string{"720p"}, 1, true},
		{"18-omni-fast-v2v", service.VideoRelayPricePerItem, []string{"720p"}, 1, true},
	}
	var posts, logs, downloads atomic.Int32
	media := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 1, 'i', 's', 'o', 'm', 'm', 'p', '4', '2', 0, 0, 0, 12, 'm', 'd', 'a', 't', 1, 2, 3, 4}
	wire := make(chan map[string]any, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			var b map[string]any
			if json.NewDecoder(r.Body).Decode(&b) != nil {
				w.WriteHeader(400)
				return
			}
			wire <- b
			_, _ = fmt.Fprintf(w, `{"id":"matrix-%d","status":"queued"}`, posts.Add(1))
		case strings.HasPrefix(r.URL.Path, "/api/"):
			logs.Add(1)
			w.WriteHeader(500)
		case strings.HasSuffix(r.URL.Path, "/content"):
			downloads.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(media)
		default:
			_, _ = fmt.Fprintf(w, `{"id":%q,"status":"completed"}`, strings.TrimPrefix(r.URL.Path, "/v1/videos/"))
		}
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, fixture, provider.URL, "synthetic-model-matrix")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, fixture.AccountID)
	require.NoError(t, err)
	mapping := map[string]any{}
	overrides := map[string]any{}
	cards := []service.ChannelModelPricing{}
	for _, m := range rows {
		final := "provider-" + m.name
		mapping[m.name] = final
		limits := map[string]any{"max_videos": m.maxVideos, "max_total": m.maxVideos, "reference_resolutions": m.res}
		rules, costs := []service.VideoRelayPriceRule{}, []service.VideoRelayPriceRule{}
		settings := map[string]any{"resolutions": m.res, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "reference_limits": limits}
		if m.single {
			settings["reference_format"] = "single_video_url"
			limits["require_image_or_video"] = true
		}
		if m.name == "18-omni-fast-v2v" {
			settings["allowed_seconds"] = []int{5, 10}
		}
		for _, res := range m.res {
			for _, hasRef := range []bool{false, true} {
				if m.single && !hasRef || m.maxVideos == 0 && hasRef {
					continue
				}
				for _, band := range [][2]int{{5, 5}, {6, 10}} {
					sale, cost := .10, .04
					if hasRef {
						sale, cost = .15, .06
					}
					if m.unit == service.VideoRelayPricePerItem {
						sale, cost = .75, .30
					}
					if band[0] == 6 && m.unit == service.VideoRelayPricePerItem {
						sale, cost = 1.25, .50
					}
					rules = append(rules, service.VideoRelayPriceRule{Resolution: res, MinSeconds: band[0], MaxSeconds: band[1], Unit: m.unit, Price: &sale, HasReferenceVideo: hasRef})
					costs = append(costs, service.VideoRelayPriceRule{Resolution: res, MinSeconds: band[0], MaxSeconds: band[1], Unit: m.unit, Price: &cost, HasReferenceVideo: hasRef})
				}
			}
		}
		settings["cost_rules"] = costs
		overrides[final] = settings
		cards = append(cards, service.ChannelModelPricing{Platform: service.PlatformOpenAI, Models: []string{m.name}, BillingMode: service.BillingModeVideo, VideoRules: rules})
	}
	account.Extra["quota_limit"] = 1000.0
	account.Credentials["model_mapping"] = mapping
	account.Credentials["openai_videos"] = map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "model_overrides": overrides}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	groups := NewGroupRepository(client, integrationDB)
	group, err := groups.GetByID(ctx, fixture.GroupID)
	require.NoError(t, err)
	group.ModelPricing = cards
	require.NoError(t, groups.Update(ctx, group))
	_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET quota=1000 WHERE id=$1", fixture.APIKeyID)
	require.NoError(t, err)
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, fixture.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	catalogRes := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/models", "")
	require.Equal(t, 200, catalogRes.Code, catalogRes.Body.String())
	var catalog struct {
		Data []struct {
			ID    string
			Video *service.VideoModelSpec
		}
	}
	require.NoError(t, json.Unmarshal(catalogRes.Body.Bytes(), &catalog))
	specs := map[string]*service.VideoModelSpec{}
	for _, m := range catalog.Data {
		specs[m.ID] = m.Video
	}
	var balance = 1000.0
	for _, m := range rows {
		t.Run(m.name, func(t *testing.T) {
			require.NotNil(t, specs[m.name])
			require.NotEmpty(t, specs[m.name].Combinations)
			for _, combination := range specs[m.name].Combinations {
				require.Empty(t, combination.Price.ReferenceBillingMode)
			}
			if m.single || m.maxVideos == 0 {
				invalid := map[string]any{"model": m.name, "seconds": 5, "resolution": m.res[0], "prompt": "synthetic rejected"}
				if !m.single {
					invalid["videos"] = []string{"https://fixture.invalid/video.mp4"}
				}
				before := posts.Load()
				b, _ := json.Marshal(invalid)
				rejected := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", string(b))
				require.Equal(t, 400, rejected.Code, rejected.Body.String())
				require.Equal(t, before, posts.Load())
				if m.name == "18-omni-fast-v2v" {
					invalid["videos"] = []string{"https://fixture.invalid/video.mp4"}
					invalid["seconds"] = 6
					b, _ = json.Marshal(invalid)
					rejected = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", string(b))
					require.Equal(t, 400, rejected.Code, rejected.Body.String())
					require.Equal(t, before, posts.Load())
				}
			}
			for _, res := range m.res {
				for _, sec := range []int{5, 10} {
					for _, n := range []int{0, m.maxVideos} {
						if (n == 0 && m.single) || (n > 0 && m.maxVideos == 0) {
							continue
						}
						body := map[string]any{"model": m.name, "resolution": res, "seconds": sec, "prompt": "synthetic matrix"}
						urls := []string{}
						for i := 0; i < n; i++ {
							urls = append(urls, fmt.Sprintf("https://fixture.invalid/video%d.mp4", i))
						}
						if n > 0 {
							body["videos"] = urls
						}
						raw, _ := json.Marshal(body)
						before := posts.Load()
						resp := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", string(raw))
						id := inlineAcceptedID(t, resp)
						task, err := repo.Get(ctx, id, fixture.UserID, fixture.APIKeyID)
						require.NoError(t, err)
						require.False(t, task.HasDynamicBilling())
						sale, cost := .10, .04
						if n > 0 {
							sale, cost = .15, .06
						}
						sale *= float64(sec)
						cost *= float64(sec)
						if m.unit == service.VideoRelayPricePerItem {
							sale, cost = .75, .30
							if sec == 10 {
								sale, cost = 1.25, .50
							}
						}
						want := service.VideoRelayMoneyText(sale)
						require.Equal(t, want, task.HoldAmountText)
						require.Equal(t, service.VideoRelayHeld, task.BillingState)
						require.NotNil(t, task.UpstreamCost)
						require.InDelta(t, cost, *task.UpstreamCost, 1e-8)
						assertVideoRelayFunds(t, integrationDB, *task, balance-sale, sale, 0)
						h.sendAccepted(t, resp)
						require.Equal(t, before+1, posts.Load())
						sent := <-wire
						require.Equal(t, "provider-"+m.name, sent["model"])
						if m.single {
							require.Equal(t, urls[0], sent["video_url"])
							require.NotContains(t, sent, "videos")
						} else if n > 0 {
							require.Len(t, sent["videos"], n)
						}
						final := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id, "")
						require.Equal(t, 200, final.Code, final.Body.String())
						var out struct{ Billing service.VideoRelayBilling }
						require.NoError(t, json.Unmarshal(final.Body.Bytes(), &out))
						require.NotNil(t, out.Billing.ChargedAmount)
						require.Equal(t, want, *out.Billing.ChargedAmount)
						require.Equal(t, "0.00000000", *out.Billing.RefundedAmount)
						require.Equal(t, "fixed", *out.Billing.Basis)
						task, err = repo.Get(ctx, id, fixture.UserID, fixture.APIKeyID)
						require.NoError(t, err)
						require.True(t, task.CanDownload())
						balance -= sale
						assertVideoRelayFunds(t, integrationDB, *task, balance, 0, 1)
						if sec == 5 && res == m.res[0] {
							content := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id+"/content", "")
							require.Equal(t, 200, content.Code, content.Body.String())
							require.Equal(t, media, content.Body.Bytes())
						}
						if m.maxVideos == 0 {
							break
						}
					}
				}
			}
		})
	}
	require.Zero(t, logs.Load(), "fixed model matrix never checks billing automatically")
	require.GreaterOrEqual(t, downloads.Load(), int32(18))
}
