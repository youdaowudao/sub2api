//go:build integration && !red_old

package repository

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

type recoveryFixture struct {
	user, key, group, account, other int64
	start, asOf                      time.Time
}

func newRecoveryFixture(t *testing.T) recoveryFixture {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	u := mustCreateUser(t, client, &service.User{})
	g := mustCreateGroup(t, client, &service.Group{Name: fmt.Sprintf("ops-recovery-%d", u.ID)})
	a := mustCreateAccount(t, client, &service.Account{Name: fmt.Sprintf("ops-recovery-a-%d", u.ID)})
	b := mustCreateAccount(t, client, &service.Account{Name: fmt.Sprintf("ops-recovery-b-%d", u.ID)})
	k := mustCreateApiKey(t, client, &service.APIKey{UserID: u.ID})
	f := recoveryFixture{user: u.ID, key: k.ID, group: g.ID, account: a.ID, other: b.ID,
		start: time.Date(2022, 8, 18, 0, 0, 0, 0, time.UTC), asOf: time.Date(2022, 8, 19, 12, 0, 0, 0, time.UTC)}
	t.Cleanup(func() {
		for _, cleanup := range []struct {
			q    string
			args []any
		}{
			{"DELETE FROM ops_error_logs WHERE group_id=$1 OR user_id=$2", []any{g.ID, u.ID}},
			{"DELETE FROM usage_logs WHERE api_key_id=$1", []any{k.ID}},
			{"DELETE FROM api_keys WHERE id=$1", []any{k.ID}},
			{"DELETE FROM accounts WHERE id IN ($1,$2)", []any{a.ID, b.ID}},
			{"DELETE FROM groups WHERE id=$1", []any{g.ID}},
			{"DELETE FROM users WHERE id=$1", []any{u.ID}},
		} {
			_, err := integrationDB.ExecContext(ctx, cleanup.q, cleanup.args...)
			require.NoError(t, err)
		}
	})
	return f
}
func (f recoveryFixture) error(t *testing.T, at time.Time, model, owner, phase, request, message string, account any, code, upstream int, kind string) int64 {
	t.Helper()
	var id int64
	err := integrationDB.QueryRowContext(context.Background(), `INSERT INTO ops_error_logs
		(created_at,user_id,api_key_id,group_id,account_id,model,requested_model,upstream_model,inbound_endpoint,upstream_endpoint,request_type,error_owner,error_phase,error_type,error_source,status_code,upstream_status_code,request_id,error_message)
		VALUES($1,$2,$3,$4,$5,$6,$6,$6,'/chat','/chat',1,$7,$8,$9,'upstream_http',$10,$11,$12,$13) RETURNING id`,
		at, f.user, f.key, f.group, account, model, owner, phase, kind, code, upstream, request, message).Scan(&id)
	require.NoError(t, err)
	return id
}
func (f recoveryFixture) usage(t *testing.T, at time.Time, model, request, endpoint string, account int64, tokens, requestType int) {
	t.Helper()
	_, err := integrationDB.ExecContext(context.Background(), `INSERT INTO usage_logs
		(user_id,api_key_id,group_id,account_id,model,requested_model,upstream_model,inbound_endpoint,upstream_endpoint,created_at,request_id,input_tokens,request_type)
		VALUES($1,$2,$3,$4,$5,$5,$5,$6,$6,$7,$8,$9,$10)`, f.user, f.key, f.group, account, model, endpoint, at, request, tokens, requestType)
	require.NoError(t, err)
}
func (f recoveryFixture) filter(display string) *service.OpsErrorRecordsFilter {
	return &service.OpsErrorRecordsFilter{OpsErrorLogFilter: service.OpsErrorLogFilter{StartTime: &f.start, EndTime: &f.asOf, GroupID: &f.group, Page: 1, PageSize: 100, View: "all"},
		Scope: "all", Finance: "include", Display: display, RecoveryWindowStart: &f.start, RecoveryAsOf: &f.asOf}
}

func TestOpsErrorRecordsRecoveryObservations(t *testing.T) {
	ctx := context.Background()
	f := newRecoveryFixture(t)
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	old := f.asOf.Add(-30 * time.Minute)
	recent := f.asOf.Add(-3 * time.Minute)
	want := map[int64]string{}
	insert := func(model string, at time.Time, state string) int64 {
		id := f.error(t, at, model, "provider", "upstream", "err-"+model, "unavailable", f.account, 503, 503, "upstream_error")
		want[id] = state
		return id
	}
	// Repeat errors do not renew the ten-minute deadline.
	oldRepeat := insert("repeat", old, "high_risk")
	newRepeat := insert("repeat", recent, "high_risk")
	exact := insert("boundary", f.asOf.Add(-10*time.Minute), "high_risk")
	insert("fresh", recent, "observing")
	insert("cross-midnight", f.start.Add(23*time.Hour+55*time.Minute), "high_risk")
	// Old faults recover, but a new failure after evidence is observing.
	revived := insert("revived", old, "observing")
	insert("revived", recent, "observing")
	f.usage(t, old.Add(5*time.Minute), "revived", "local:revived-good", "/chat", f.account, 1, 1)
	// Cross-account/endpoint, zero, WS, and a linked in-band failure
	// must not close the recorded account fault.
	insert("isolated", old, "high_risk")
	f.usage(t, recent, "isolated", "local:other-account", "/chat", f.other, 1, 1)
	f.usage(t, recent, "isolated", "local:other-endpoint", "/other", f.account, 1, 1)
	f.usage(t, recent, "isolated", "local:zero", "/chat", f.account, 0, 1)
	f.usage(t, recent, "isolated", "local:ws", "/chat", f.account, 1, 3)
	f.usage(t, recent, "isolated", "local:in-band", "/chat", f.account, 1, 1)
	f.error(t, recent, "different-model", "provider", "upstream", "in-band", "stream failed", f.account, 200, 400, "upstream_error")
	f.usage(t, old, "isolated", "local:same-time", "/chat", f.account, 1, 1)
	f.usage(t, recent, "isolated", "bare-unlinked", "/chat", f.account, 1, 1)
	f.usage(t, recent, "isolated", "local:legacy-ws", "/chat", f.account, 1, 0)
	_, err := integrationDB.ExecContext(ctx, "UPDATE usage_logs SET openai_ws_mode=true WHERE api_key_id=$1 AND request_id='local:legacy-ws'", f.key)
	require.NoError(t, err)
	f.usage(t, recent, "isolated", "client:reused", "/chat", f.account, 1, 1)
	reused := f.error(t, f.start.Add(time.Minute), "another-model", "client", "request", "another-id", "failed", nil, 400, 0, "api_error")
	_, err = integrationDB.ExecContext(ctx, "UPDATE ops_error_logs SET client_request_id='reused' WHERE id=$1", reused)
	require.NoError(t, err)
	f.usage(t, recent, "other-model", "local:other-model", "/chat", f.account, 1, 1)
	// Different group evidence must not close this account's recorded scope.
	f.usage(t, recent, "isolated", "local:other-group", "/chat", f.account, 1, 1)
	_, err = integrationDB.ExecContext(ctx, "UPDATE usage_logs SET group_id=NULL WHERE api_key_id=$1 AND request_id='local:other-group'", f.key)
	require.NoError(t, err)
	f.usage(t, f.asOf.Add(time.Second), "isolated", "local:future", "/chat", f.account, 1, 1)
	// Positive telemetry with zero price is enough, and an explicit P row
	// does not disqualify the linked usage. First evidence closes after 10m.
	recovered := insert("recovered", old, "recovered")
	f.usage(t, old.Add(15*time.Minute), "recovered", "local:good", "/chat", f.account, 1, 1)
	p := f.error(t, old.Add(1*time.Minute), "recovered", "provider", "upstream", "good", "Recovered upstream error 429: retry", f.account, 200, 429, "upstream_error")
	want[p] = "recovered"
	late := insert("late", old, "recovered")
	later := insert("late", old.Add(14*time.Minute), "recovered")
	f.usage(t, old.Add(15*time.Minute), "late", "local:late-good", "/chat", f.account, 1, 1)
	f.error(t, f.start.Add(-time.Second), "different-model", "client", "request", "late-good", "old unrelated failure", nil, 400, 0, "api_error")
	outside := f.error(t, f.start.Add(-time.Second), "repeat", "provider", "upstream", "err-repeat", "unavailable", f.account, 503, 503, "upstream_error")
	// A platform route error is recovered by any account in the same group,
	// even when its raw 503 has retained an upstream 429.
	platform := f.error(t, old, "route", "platform", "routing", "route-bad", "route failed", f.account, 503, 429, "api_error")
	want[platform] = "recovered"
	f.usage(t, recent, "route", "local:route-good", "/chat", f.other, 1, 1)
	unknown := f.error(t, old, "unknown", "provider", "upstream", "unknown", "unavailable", nil, 503, 503, "upstream_error")
	want[unknown] = "high_risk"
	// A pure 499 or policy error must never be a candidate.
	cancel := f.error(t, old, "cancel", "client", "request", "cancel", "cancelled", nil, 499, 0, "api_error")
	policy := f.error(t, old, "policy", "platform", "internal", "policy", "blocked", f.account, 503, 0, "cyber_policy")
	zero := f.error(t, old, "transport", "provider", "network", "transport", "network failure", f.account, 502, 0, "upstream_error")
	_, err = integrationDB.ExecContext(ctx, `UPDATE ops_error_logs SET upstream_errors='[{"kind":"request_error"}]'::jsonb WHERE id=$1`, zero)
	require.NoError(t, err)
	want[zero] = "high_risk"
	raw := f.filter("raw")
	result, err := repo.ListErrorRecords(ctx, raw)
	require.NoError(t, err)
	ids := []int64{}
	for _, row := range result.Items {
		id := row.RepresentativeID
		if _, ok := want[id]; ok {
			require.Equal(t, id, row.RecoveryCandidateID)
			ids = append(ids, id)
		} else {
			require.Zero(t, row.RecoveryCandidateID)
		}
		if id == cancel {
			require.Equal(t, "client_cancelled", row.RecordCategory)
		}
		if id == p {
			require.Equal(t, "upstream_recovery_record", row.RecordCategory)
		}
		if id == policy {
			require.Equal(t, "request_failed", row.RecordCategory)
		}
	}
	require.Len(t, ids, len(want))
	states, err := repo.LoadErrorRecordRecovery(ctx, ids, f.start, f.asOf)
	require.NoError(t, err)
	for id, state := range want {
		require.Equal(t, state, states[id].State, "id %d", id)
	}
	require.True(t, states[recovered].EverHighRisk)
	require.True(t, states[late].EverHighRisk)
	require.True(t, old.Equal(*states[later].ThresholdErrorAt))
	require.True(t, old.Add(14*time.Minute).Equal(*states[later].LatestErrorAt))
	invalid, err := repo.LoadErrorRecordRecovery(ctx, []int64{outside, cancel, policy, -1}, f.start, f.asOf)
	require.NoError(t, err)
	for _, st := range invalid {
		require.Equal(t, "unverified", st.State)
	}
	require.Len(t, invalid, 4)
	crossHistory := f.filter("grouped")
	historicalStart := f.start.Add(-time.Hour)
	crossHistory.StartTime = &historicalStart
	historyRows, err := repo.ListErrorRecords(ctx, crossHistory)
	require.NoError(t, err)
	found := false
	for _, row := range historyRows.Items {
		if row.RepresentativeID == newRepeat {
			require.EqualValues(t, 3, row.Count)
			require.Equal(t, newRepeat, row.RecoveryCandidateID)
			found = true
		}
	}
	require.True(t, found)
	crossHistory.EndTime = &f.start
	historyRows, err = repo.ListErrorRecords(ctx, crossHistory)
	require.NoError(t, err)
	require.NotEmpty(t, historyRows.Items)
	for _, row := range historyRows.Items {
		require.Zero(t, row.RecoveryCandidateID)
	}
	require.Equal(t, "unattributed", states[unknown].Reason)
	require.True(t, old.Equal(*states[newRepeat].ThresholdErrorAt))
	require.True(t, f.asOf.Add(-10*time.Minute).Equal(*states[exact].ThresholdErrorAt))
	require.False(t, states[revived].EverHighRisk)
	// Every active raw filter uses the same state semantics before pagination.
	for _, state := range []string{"high_risk", "observing", "recovered"} {
		raw.RecoveryState = state
		raw.PageSize = 2
		count := 0
		for _, v := range want {
			if v == state {
				count++
			}
		}
		got, err := repo.ListErrorRecords(ctx, raw)
		require.NoError(t, err)
		require.EqualValues(t, count, got.Total)
		require.Len(t, got.Items, min(2, count))
		for _, row := range got.Items {
			require.Equal(t, state, got.Recovery[row.RecoveryCandidateID].State)
		}
	}
	grouped := f.filter("grouped")
	grouped.RecoveryState = "high_risk"
	result, err = repo.ListErrorRecords(ctx, grouped)
	require.NoError(t, err)
	for _, row := range result.Items {
		if row.RepresentativeID == newRepeat {
			require.EqualValues(t, 2, row.Count)
			require.Equal(t, newRepeat, row.RecoveryCandidateID)
			grouped.RecoveryState = ""
			members, err := repo.ListErrorRecordMembers(ctx, grouped, row.RepresentativeID)
			require.NoError(t, err)
			require.Len(t, members.Items, 2)
			require.Equal(t, oldRepeat, members.Items[1].RecoveryCandidateID)
			require.Empty(t, members.Recovery)
			return
		}
	}
	t.Fatal("group with repeated errors was not included")
}

func TestOpsErrorRecordsRecoveryPerformance(t *testing.T) {
	ctx := context.Background()
	f := newRecoveryFixture(t)
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	// 1,560 recent errors across 115 distinct recorded model scopes; a busy
	// account also has unrelated model/endpoint usage which cannot recover them.
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO ops_error_logs
		(created_at,user_id,api_key_id,group_id,account_id,model,requested_model,upstream_model,inbound_endpoint,upstream_endpoint,request_type,error_owner,error_phase,error_type,error_source,status_code,upstream_status_code,error_message)
		SELECT $1::timestamptz-n*interval '20 seconds',$2,$3,$4,$5,'m-'||(n%115),'m-'||(n%115),'m-'||(n%115),'/chat','/chat',1,'provider','upstream','upstream_error','upstream_http',503,503,'unavailable'
		FROM generate_series(1,1560)n`, f.asOf, f.user, f.key, f.group, f.account)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO usage_logs
		(user_id,api_key_id,group_id,account_id,model,requested_model,upstream_model,inbound_endpoint,upstream_endpoint,created_at,request_id,input_tokens,request_type)
		SELECT $1,$2,$3,$4,CASE WHEN n%100=0 THEN 'm-'||(n%115) ELSE 'busy-model' END,
		CASE WHEN n%100=0 THEN 'm-'||(n%115) ELSE 'busy-model' END,
		CASE WHEN n%100=0 THEN 'm-'||(n%115) ELSE 'busy-model' END,
		'/other','/other',$5::timestamptz-n*interval '1 second','local:perf-'||n,1,1
		FROM generate_series(1,40000)n`, f.user, f.key, f.group, f.account, f.asOf)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "ANALYZE ops_error_logs; ANALYZE usage_logs")
	require.NoError(t, err)
	for _, size := range []int{10, 20, 50, 100} {
		t.Run(fmt.Sprintf("page_%d", size), func(t *testing.T) {
			filter := f.filter("grouped")
			filter.PageSize = size
			legacy := *filter
			legacy.RecoveryWindowStart = nil
			// No-window SQL uses the original list CTEs; strip only the
			// projected category and both statuses to reconstruct the old
			// grouped SELECT without a duplicate production implementation.
			oldSQL, oldArgs, _, _ := buildOpsErrorRecordsQuery(&legacy, 0)
			fragment := " || jsonb_build_object('record_category'," + opsErrorRecordCategory("e") + ",'client_status_code',e.status_code,'upstream_status_code',e.upstream_status_code)"
			require.Contains(t, oldSQL, fragment)
			oldSQL = strings.Replace(oldSQL, fragment, "", 1)
			newSQL, newArgs, _, _ := buildOpsErrorRecordsQuery(filter, 0)
			measure := func(label, query string, args []any) {
				t.Helper()
				var plan []byte
				require.NoError(t, integrationDB.QueryRowContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+query, args...).Scan(&plan))
				require.Contains(t, string(plan), "Execution Time")
				require.Contains(t, string(plan), "Shared Hit Blocks")
				t.Logf("%s query plan: %s", label, plan)
				for i := 0; i < 3; i++ {
					start := time.Now()
					limited, cancel := context.WithTimeout(ctx, 5*time.Second)
					var total, totalRecords int64
					var payload []byte
					var exists bool
					err := integrationDB.QueryRowContext(limited, query, args...).Scan(&total, &totalRecords, &payload, &exists)
					cancel()
					require.NoError(t, err)
					require.EqualValues(t, 115, total)
					require.EqualValues(t, 1560, totalRecords)
					require.True(t, exists)
					t.Logf("%s sample %d elapsed=%v", label, i, time.Since(start))
				}
			}
			measure("baseline", oldSQL, oldArgs)
			measure("with page projection", newSQL, newArgs)
			original, err := repo.ListErrorRecords(ctx, &legacy)
			require.NoError(t, err)
			rows, err := repo.ListErrorRecords(ctx, filter)
			require.NoError(t, err)
			require.Equal(t, original.Total, rows.Total)
			require.Equal(t, original.TotalRecords, rows.TotalRecords)
			require.Len(t, rows.Items, size)
			ids := make([]int64, 0, size)
			for i, row := range rows.Items {
				require.Equal(t, original.Items[i].RepresentativeID, row.RepresentativeID)
				require.Positive(t, row.RecoveryCandidateID)
				ids = append(ids, row.RecoveryCandidateID)
			}
			for i := 0; i < 3; i++ {
				beg := time.Now()
				limited, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
				got, err := repo.LoadErrorRecordRecovery(limited, ids, f.start, f.asOf)
				cancel()
				elapsed := time.Since(beg)
				require.NoError(t, err, "page %d, sample %d, elapsed %v", size, i, elapsed)
				require.Len(t, got, size)
				for _, state := range got {
					require.Equal(t, "high_risk", state.State)
				}
				t.Logf("recovery sample %d elapsed=%v", i, elapsed)
			}
			var plan []byte
			err = integrationDB.QueryRowContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+buildErrorRecordRecoveryQuery(), pq.Array(ids), f.start, f.asOf).Scan(&plan)
			require.NoError(t, err)
			require.Contains(t, string(plan), "Execution Time")
			require.Contains(t, string(plan), "Shared Hit Blocks")
			t.Logf("recovery query plan: %s", plan)
			filter.RecoveryState = "high_risk"
			activeSQL, activeArgs, _, _ := buildOpsErrorRecordsQuery(filter, 0)
			measure("active high-risk filter", activeSQL, activeArgs)
			limited, cancel := context.WithTimeout(ctx, 5*time.Second)
			got, err := repo.ListErrorRecords(limited, filter)
			cancel()
			require.NoError(t, err)
			require.EqualValues(t, 115, got.Total)
			require.Len(t, got.Items, size)
		})
	}
}

func TestOpsErrorRecordsRecoveryMidnightThreshold(t *testing.T) {
	f := newRecoveryFixture(t)
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	old := f.start.Add(23*time.Hour + 55*time.Minute)
	newest := f.start.Add(24*time.Hour + time.Minute)
	a := f.error(t, old, "midnight", "provider", "upstream", "a", "unavailable", f.account, 503, 503, "upstream_error")
	b := f.error(t, newest, "midnight", "provider", "upstream", "b", "unavailable", f.account, 503, 503, "upstream_error")
	exact := old.Add(10 * time.Minute)
	for _, test := range []struct {
		asOf  time.Time
		state string
	}{
		{exact.Add(-time.Second), "observing"},
		{exact, "high_risk"},
	} {
		states, err := repo.LoadErrorRecordRecovery(context.Background(), []int64{a, b}, f.start, test.asOf)
		require.NoError(t, err)
		require.Equal(t, test.state, states[a].State)
		require.Equal(t, test.state, states[b].State)
		require.True(t, newest.Equal(*states[b].LatestErrorAt))
	}
}

func TestAccountAvoidanceHistoryDrillDown(t *testing.T) {
	ctx := context.Background()
	f := newRecoveryFixture(t)
	repo := NewOpsRepository(integrationDB).(*opsRepository)
	at := f.start.Add(time.Minute)
	add := func(at time.Time, account int64, owner, phase string, status int, request string) int64 {
		return f.error(t, at, "upstream", owner, phase, request, request, account, status, 503, "upstream_error")
	}
	network := add(at, f.account, "provider", "network", 502, "network")
	recovered := add(at, f.account, "provider", "upstream", 200, "recovered")
	limited := add(at, f.account, "provider", "upstream", 429, "limited")
	otherGroup := add(at, f.account, "provider", "upstream", 502, "other-group")
	_, err := integrationDB.ExecContext(ctx, "UPDATE ops_error_logs SET is_business_limited=true WHERE id=$1", limited)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, "UPDATE ops_error_logs SET group_id=NULL WHERE id=$1", otherGroup)
	require.NoError(t, err)
	add(f.asOf, f.account, "provider", "upstream", 502, "outside")
	add(at, f.other, "provider", "upstream", 502, "other-account")
	add(at, f.account, "client", "request", 400, "client")
	check := func(count int64) {
		t.Helper()
		counts, err := readAccountUpstreamErrorCounts(ctx, integrationDB, []int64{f.account}, f.start, f.asOf, f.group)
		require.NoError(t, err)
		require.Equal(t, count, counts[f.account])
		filter := f.filter("raw")
		filter.AccountID, filter.Owner, filter.View = &f.account, "provider", "errors"
		filter.RecoveryWindowStart, filter.RecoveryAsOf = nil, nil
		result, err := repo.ListErrorRecords(ctx, filter)
		require.NoError(t, err)
		var ids []int64
		for _, row := range result.Items {
			ids = append(ids, row.RepresentativeID)
		}
		require.ElementsMatch(t, []int64{network, recovered}, ids)
	}
	check(2)
	// Counters also include non-error network responses outside Ops' upstream phases.
	add(at, f.account, "provider", "network", 200, "network-success")
	check(3)
}
