//go:build integration && !red_old

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func accountOpsRepositoryContext(group int64, platform string) context.Context {
	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, GroupIDs: []int64{group}, AccountTypes: []string{"apikey"}, Platforms: []string{platform},
	}}}})
	return adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
}

func TestAccountOpsTaskListAndExactContracts(t *testing.T) {
	ctx := context.Background()
	task := newChargeCheckRefund(t, "https://fixture.test/"+uuid.NewString(), "private-task-reference")
	t.Cleanup(func() { cleanupScopedVideoFixture(t, *task) })
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	require.NoError(t, accounts.BindGroups(ctx, task.AccountID, []int64{task.GroupID}))
	repo := NewVideoRelayRepository(integrationDB).(*videoRelayRepository)
	full := accountOpsRepositoryContext(task.GroupID, "openai")
	rows, total, err := repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{GroupID: task.GroupID}, 0, 1)
	require.NoError(t, err)
	require.EqualValues(t, 1, total, "full page exercises the same-scope COUNT")
	require.Len(t, rows, 1)
	_, err = repo.GetScopedVideoTask(full, task.TaskID, false)
	require.NoError(t, err, "accounts.full alone must read exact tasks")
	rows, total, err = repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{}, 200, 1)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.EqualValues(t, 1, total, "out-of-range page does not mean idle")
	evidence, err := json.Marshal(chargeCheckEvidence(task.UpstreamRequestID, task.UpstreamTaskID, "0"))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET upstream_charge_check=$2::jsonb WHERE task_id=$1", task.TaskID, string(evidence))
	require.NoError(t, err)
	rows, _, err = repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{RiskOnly: true}, 0, 20)
	require.NoError(t, err)
	require.Empty(t, rows, "confirmed zero quota clears visible risk")
	rows, _, err = repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{RiskOnly: true, HideChargeCheck: true}, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1, "hidden charge evidence must not affect simple-mode filtering")
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET status='submitting',billing_state='held',sent_at=NULL,upstream_task_id='',upstream_request_id='',failure_reason='',charged_amount=NULL,settled_at=NULL WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	rows, total, err = repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{SendState: "pending"}, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1, "frozen before queue insertion still counts as pending")
	global := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{GlobalPermissions: []string{"video.full"}, Rules: adminaccess.FromContext(full).Policy.Rules}})
	pending := service.VideoRelayAdminFilter{TaskID: task.TaskID, SendState: "pending"}
	listed, n, e := repo.ListAdmin(global, pending, 0, 1)
	require.NoError(t, e)
	require.Len(t, listed, 1)
	require.EqualValues(t, 1, n)
	require.EqualValues(t, 1, total)
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET sent_at=NOW() WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	rows, total, err = repo.ListScopedVideoTasks(full, service.VideoRelayAdminFilter{SendState: "pending"}, 0, 20)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Zero(t, total)
	listed, n, e = repo.ListAdmin(global, pending, 0, 1)
	require.NoError(t, e)
	require.Empty(t, listed)
	require.Zero(t, n)
	// Preserve a granular grant in a different rule while using standard calls.
	mixed := accountOpsRepositoryContext(task.GroupID+1000000, "openai")
	p := adminaccess.FromContext(mixed)
	p.Policy.Rules = append(p.Policy.Rules, adminaccess.Rule{Permissions: []string{"video_tasks.read"}, GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}})
	_, err = repo.GetScopedVideoTask(mixed, task.TaskID, false)
	require.NoError(t, err)
	rows, total, err = repo.ListScopedVideoTasks(mixed, service.VideoRelayAdminFilter{}, 0, 20)
	require.NoError(t, err)
	require.Empty(t, rows, "granular grant does not become a list grant")
	require.Zero(t, total)
	groups := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{
		{GroupIDs: []int64{task.GroupID + 1}, Permissions: []string{"groups.full"}}, p.Policy.Rules[1],
	}}})
	_, err = repo.GetScopedVideoTask(groups, task.TaskID, false)
	require.NoError(t, err)
	rows, total, err = repo.ListScopedVideoTasks(groups, service.VideoRelayAdminFilter{}, 0, 20)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Zero(t, total)
	require.NoError(t, accounts.BindGroups(ctx, task.AccountID, nil))
	adminaccess.FromContext(groups).Policy.Rules[0].GroupIDs = []int64{task.GroupID}
	rows, total, err = repo.ListScopedVideoTasks(groups, service.VideoRelayAdminFilter{TaskID: task.TaskID}, 0, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, total)
	_, err = repo.GetScopedVideoTask(full, task.TaskID, false)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
}

func TestAccountOpsWhitelistActiveReadAndWorkerScope(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	g := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "account-ops-" + uuid.NewString(), Platform: a.Platform})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", g.ID)
		require.NoError(t, err)
	})
	require.NoError(t, accounts.BindGroups(ctx, a.ID, []int64{g.ID}))
	r := &scheduledTestPlanRepository{db: integrationDB}
	full := accountOpsRepositoryContext(g.ID, a.Platform)
	_, err := r.GetManualWhitelistPlan(full, a.ID)
	require.ErrorIs(t, err, sql.ErrNoRows, "authorized account without a plan remains distinct from denied account")
	p, owned, err := r.CreateAndClaimManualWhitelistRun(full, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, owned)
	read, err := r.GetManualWhitelistPlan(full, a.ID)
	require.NoError(t, err)
	require.Equal(t, p.BatchState.RunID, read.BatchState.RunID)
	outside := accountOpsRepositoryContext(g.ID+1000000, a.Platform)
	_, err = r.GetManualWhitelistPlan(outside, a.ID)
	require.ErrorIs(t, err, service.ErrAccountNotFound, "active view and full-slot start must not reveal another scope")
	_, _, err = r.ControlWhitelistPlan(outside, p, false)
	require.ErrorIs(t, err, service.ErrAccountNotFound)
	require.NoError(t, accounts.BindGroups(ctx, a.ID, nil))
	_, err = r.GetManualWhitelistPlan(full, a.ID)
	require.ErrorIs(t, err, service.ErrAccountNotFound)
	// Internal worker has no request principal and completes an admitted round.
	var indexes []int
	for index, row := range p.BatchState.Models {
		if row.Status != "skipped" {
			indexes = append(indexes, index)
		}
	}
	for _, index := range indexes {
		p, _, err = r.FinishManualWhitelistProbe(ctx, p, index, manualFixtureSuccess(p, index), true)
		require.NoError(t, err)
	}
	updater := accounts.(service.AccountBillingSettingsRepository)
	var before string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT to_jsonb(a)::text FROM accounts a WHERE id=$1", a.ID).Scan(&before))
	err = updater.UpdateWithAccountBillingSettings(full, a, service.AccountBillingSettingsUpdate{WhitelistRunID: "stale-run", WhitelistScopeRevision: "stale-scope"})
	require.ErrorIs(t, err, service.ErrAccountNotFound, "application must recheck current groups in the existing locked read")
	var after string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT to_jsonb(a)::text FROM accounts a WHERE id=$1", a.ID).Scan(&after))
	require.Equal(t, before, after, "denied apply rolls the complete transaction back")
	latest, err := r.GetManualWhitelistPlan(ctx, a.ID)
	require.NoError(t, err)
	require.Nil(t, latest.BatchState)
	periodic, err := r.CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, time.Now()))
	require.NoError(t, err)
	require.NoError(t, accounts.BindGroups(ctx, a.ID, []int64{g.ID}))
	loaded, err := r.GetByID(full, periodic.ID)
	require.NoError(t, err)
	require.Equal(t, service.ScheduledTestWhitelistPeriodic, loaded.Kind)
	_, err = r.GetByID(outside, periodic.ID)
	require.ErrorIs(t, err, service.ErrAccountNotFound)
}

func TestAccountOpsPerformanceFiltersEachHistoricalGroup(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	user := mustCreateUser(t, client, &service.User{Email: "scoped-perf@test.com"})
	g := mustCreateGroup(t, client, &service.Group{Name: "allowed-perf", Platform: "openai"})
	other := mustCreateGroup(t, client, &service.Group{Name: "outside-perf", Platform: "openai"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, GroupID: &g.ID})
	a := mustCreateAccount(t, client, &service.Account{Name: "shared-perf", Type: "apikey", Platform: "openai"})
	for _, group := range []int64{g.ID, other.ID} {
		_, err := tx.ExecContext(ctx, `INSERT INTO account_groups(account_id,group_id,priority) VALUES($1,$2,0)`, a.ID, group)
		require.NoError(t, err)
	}
	start, end := time.Now().UTC().Add(-time.Hour), time.Now().UTC().Add(time.Hour)
	writer := newUsageLogRepositoryWithSQL(client, tx)
	for _, group := range []int64{g.ID, other.ID} {
		group := group
		_, err := writer.Create(ctx, &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: a.ID, GroupID: &group, Model: "scope-model", InputTokens: 10, CreatedAt: time.Now()})
		require.NoError(t, err)
		_, err = tx.ExecContext(ctx, `INSERT INTO ops_error_logs(created_at,user_id,api_key_id,account_id,group_id,platform,model,requested_model,error_phase,error_type,error_owner,error_source,severity,status_code,upstream_status_code,error_message) VALUES(NOW(),$1,$2,$3,$4,'openai','scope-model','scope-model','upstream','upstream_error','provider','gateway','P1',502,503,'synthetic')`, user.ID, key.ID, a.ID, group)
		require.NoError(t, err)
	}
	capture := &accountPerformanceSQLCapture{sqlExecutor: tx}
	reader := newUsageLogRepositoryWithSQL(client, capture)
	full := accountOpsRepositoryContext(g.ID, "openai")
	filters := usagestats.UsageLogFilters{StartTime: &start, EndTime: &end}
	got, err := reader.GetAccountPerformanceStats(full, filters, nil, "", true)
	require.NoError(t, err)
	require.Equal(t, 1, capture.queries)
	require.Len(t, got, 1)
	require.EqualValues(t, 1, got[0].Requests)
	require.EqualValues(t, 1, *got[0].UpstreamErrorCount)
	_, err = tx.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", a.ID, g.ID)
	require.NoError(t, err)
	got, err = reader.GetAccountPerformanceStats(full, filters, nil, "", true)
	require.NoError(t, err)
	require.Empty(t, got, "current membership removal hides historical usage immediately")
}

func TestAccountOpsWhitelistUsesExistingQueries(t *testing.T) {
	r, counts, id := countedManualRepository(t)
	group := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "scope-count-" + uuid.NewString(), Platform: service.PlatformGemini})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM groups WHERE id=$1", group.ID)
		require.NoError(t, err)
	})
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	require.NoError(t, accounts.BindGroups(context.Background(), id, []int64{group.ID}))
	ctx := accountOpsRepositoryContext(group.ID, service.PlatformGemini)
	_, owned, err := r.CreateAndClaimManualWhitelistRun(ctx, scheduledWhitelistDue(id, service.ScheduledTestWhitelistManual, time.Now()), service.ManualWhitelistStartOptions{Concurrency: 10}, time.Now().Add(5*time.Minute))
	require.NoError(t, err)
	require.True(t, owned)
	require.Equal(t, map[string]int{"SELECT": 2, "INSERT": 1, "BEGIN": 1, "COMMIT": 1}, counts.snapshot(), "scope is projected in the original lock read")
	counts.reset()
	_, err = service.NewScheduledTestService(r, nil, nil).GetManualWhitelistRun(ctx, id)
	require.NoError(t, err)
	require.Equal(t, map[string]int{"SELECT": 1}, counts.snapshot(), "active authorized GET needs only the original plan query")
}
