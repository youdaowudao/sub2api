//go:build integration

package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"entgo.io/ent"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (s *AccountRepoSuite) TestMetricSortBeforePagination() {
	user := mustCreateUser(s.T(), s.client, &service.User{Email: "metric-sort@example.test"})
	key := mustCreateApiKey(s.T(), s.client, &service.APIKey{UserID: user.ID})
	group := mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-group"})
	a := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-a"})
	b := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-b"})
	c := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-c"})
	d := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-d"})
	e := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-no-log"})
	f := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-negative"})
	g := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-null"})
	outside := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-outside"})
	ids := []int64{a.ID, b.ID, c.ID, d.ID, e.ID, f.ID, g.ID}
	for _, id := range ids {
		s.Require().NoError(s.repo.AddToGroup(s.ctx, id, group.ID, 1))
	}
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	logs := newUsageLogRepositoryWithSQL(s.client, s.repo.sql)
	insert := func(id int64, input, cache int, cost, userCost float64, at time.Time) {
		_, err := logs.Create(s.ctx, &service.UsageLog{UserID: user.ID, APIKeyID: key.ID, AccountID: id, GroupID: &group.ID, Model: "metric", InputTokens: input, CacheReadTokens: cache, TotalCost: cost, ActualCost: userCost, CreatedAt: at})
		s.Require().NoError(err)
	}
	// Four different accounts lead the four today metrics. The cache window is
	// [start,end), while the existing today aggregation has no upper bound.
	for i := 0; i < 3; i++ {
		insert(a.ID, 2, 8, 1, 1, start.Add(time.Duration(i)*time.Minute))
	}
	insert(b.ID, 800, 200, 2, 2, start)
	insert(c.ID, 80, 20, 20, 1, start)
	insert(d.ID, 100, 0, 1, 30, start)
	insert(f.ID, 110, -10, 0, 0, start)
	insert(g.ID, 0, 0, 0, 0, start)
	insert(a.ID, 10000, 0, 500, 500, start.Add(-time.Second))
	insert(d.ID, 1, 0, 0, 0, end)
	insert(outside.ID, 0, 10000, 500, 500, start)
	oldCache, err := logs.GetCacheHitRateStats(s.ctx, UsageLogFilters{StartTime: &start, EndTime: &end, GroupID: group.ID}, "account", ids)
	s.Require().NoError(err)
	oldCacheByID := map[int64]usagestats.CacheHitRateItem{}
	for _, row := range oldCache {
		oldCacheByID[row.ID] = row
	}
	oldToday, err := logs.GetAccountWindowStatsBatch(s.ctx, ids, start)
	s.Require().NoError(err)

	// RED for older timer tests copies repository tests onto the old package.
	// Resolve this new feature's method dynamically to keep those tests compilable.
	capture := &accountPerformanceSQLCapture{sqlExecutor: s.repo.sql}
	reader := newAccountRepositoryWithSQL(s.client, capture, nil)
	defer func() {
		if closeCache := reflect.ValueOf(reader).MethodByName("CloseMetricRateCache"); closeCache.IsValid() {
			closeCache.Call(nil)
		}
	}()
	method := reflect.ValueOf(reader).MethodByName("ListWithMetricSort")
	s.Require().True(method.IsValid())
	cacheRead := false
	load := func(key, order string, page int) reflect.Value {
		before := capture.queries
		started := time.Now()
		values := method.Call([]reflect.Value{
			reflect.ValueOf(s.ctx), reflect.ValueOf(pagination.PaginationParams{Page: page, PageSize: 2, SortBy: key, SortOrder: order}),
			reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf("metric-"),
			reflect.ValueOf(group.ID), reflect.ValueOf(""), reflect.ValueOf(int64(0)), reflect.ValueOf(start), reflect.ValueOf(end),
		})
		s.Require().True(values[1].IsNil(), "%v", values[1].Interface())
		s.Require().EqualValues(len(ids), values[0].FieldByName("Total").Int())
		elapsed := time.Since(started)
		expected := 1
		if (page-1)*2 >= len(ids) {
			expected = 0
		}
		if key == "cache_hit_rate" && expected > 0 {
			if cacheRead {
				expected = 0
			}
			cacheRead = true
		}
		s.Require().Equal(before+expected, capture.queries, "only cold cache-rate pages aggregate; today remains uncached")
		s.T().Logf("metric-sort %s %s page %d: aggregate reads=%d, elapsed/list=%s", key, order, page, capture.queries-before, elapsed)
		if page == 1 && order == "desc" && expected > 0 {
			planRows, err := s.repo.sql.QueryContext(s.ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+capture.query, capture.args...)
			s.Require().NoError(err)
			defer func() { _ = planRows.Close() }()
			s.Require().True(planRows.Next())
			var plan []byte
			s.Require().NoError(planRows.Scan(&plan))
			s.Require().NoError(planRows.Close())
			s.T().Logf("metric-sort isolated fixture %s: aggregate reads=%d, elapsed/list=%s; plan=%s", key, expected, elapsed, plan)
		}
		return values[0]
	}
	cacheOrder := func(order string) []int64 {
		var sorted []int64
		for page := 1; page <= 4; page++ {
			result := load("cache_hit_rate", order, page)
			rows := result.FieldByName("Accounts").Interface().([]service.Account)
			cacheItems := result.FieldByName("CacheStats").Interface().(map[int64]usagestats.CacheHitRateItem)
			for _, row := range rows {
				if old, ok := oldCacheByID[row.ID]; ok {
					s.Require().Equal(old, cacheItems[row.ID])
				} else {
					s.Require().NotContains(cacheItems, row.ID)
				}
			}
			sorted = append(sorted, accountMetricTestIDs(rows)...)
		}
		return sorted
	}
	s.Require().Equal([]int64{a.ID, b.ID, c.ID, d.ID, f.ID, e.ID, g.ID}, cacheOrder("desc"))
	s.Require().Equal([]int64{f.ID, d.ID, b.ID, c.ID, a.ID, e.ID, g.ID}, cacheOrder("asc"))
	s.Require().Equal(float64(-10), *oldCacheByID[f.ID].CacheHitRate)
	s.Require().Nil(oldCacheByID[g.ID].CacheHitRate)
	s.Require().NotContains(oldCacheByID, e.ID)
	s.Require().EqualValues(3, oldToday[a.ID].Requests)
	s.Require().EqualValues(2, oldToday[d.ID].Requests)
	s.Require().EqualValues(1000, oldToday[b.ID].Tokens)
	for key, firstID := range map[string]int64{
		"today_requests": a.ID, "today_tokens": b.ID, "today_account_cost": c.ID, "today_user_cost": d.ID,
	} {
		for page := 1; page <= 4; page++ {
			result := load(key, "desc", page)
			rows := result.FieldByName("Accounts").Interface().([]service.Account)
			stats := result.FieldByName("TodayStats").Interface().(map[int64]*usagestats.AccountStats)
			if page == 1 {
				s.Require().Equal(firstID, rows[0].ID, key)
			}
			for _, row := range rows {
				s.Require().Equal(oldToday[row.ID], stats[row.ID])
			}
		}
	}
	s.Require().Empty(load("cache_hit_rate", "desc", 5).FieldByName("Accounts").Interface())

}

// The two largest accounts reverse order when restricted to the selected group's actual logs.
func (s *AccountRepoSuite) TestMetricSortCacheScope() {
	u := mustCreateUser(s.T(), s.client, &service.User{Email: "metric-scope@example.test"})
	key := mustCreateApiKey(s.T(), s.client, &service.APIKey{UserID: u.ID})
	vip := mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-scope-vip"})
	other := mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-scope-other"})
	a := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-scope-a"})
	b := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-scope-b"})
	c := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-scope-c"})
	for _, id := range []int64{a.ID, b.ID, c.ID} {
		s.Require().NoError(s.repo.AddToGroup(s.ctx, id, vip.ID, 1))
	}
	s.Require().NoError(s.repo.AddToGroup(s.ctx, a.ID, other.ID, 1))
	start := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	logs := newUsageLogRepositoryWithSQL(s.client, s.repo.sql)
	for _, row := range []struct {
		account, group int64
		input, read    int
	}{{a.ID, vip.ID, 80, 20}, {a.ID, other.ID, 10, 990}, {b.ID, vip.ID, 20, 80}} {
		_, err := logs.Create(s.ctx, &service.UsageLog{UserID: u.ID, APIKeyID: key.ID, AccountID: row.account, GroupID: &row.group, Model: "scope", InputTokens: row.input, CacheReadTokens: row.read, CreatedAt: start})
		s.Require().NoError(err)
	}
	params := pagination.PaginationParams{Page: 1, PageSize: 3, SortBy: "cache_hit_rate", SortOrder: "desc"}
	capture := &accountPerformanceSQLCapture{sqlExecutor: s.repo.sql}
	reader := newAccountRepositoryWithSQL(s.client, capture, nil)
	defer func() {
		if closeCache := reflect.ValueOf(reader).MethodByName("CloseMetricRateCache"); closeCache.IsValid() {
			closeCache.Call(nil)
		}
	}()
	got, err := reader.ListWithMetricSort(s.ctx, params, "", "", "", "metric-scope-", vip.ID, "", 0, start, end)
	s.Require().NoError(err)
	s.Require().Equal([]int64{b.ID, a.ID, c.ID}, accountMetricTestIDs(got.Accounts))
	s.Require().Equal(20.0, *got.CacheStats[a.ID].CacheHitRate)
	s.Require().Equal(80.0, *got.CacheStats[b.ID].CacheHitRate)
	s.Require().NotContains(got.CacheStats, c.ID)
	s.Require().Equal(1, capture.queries)
	got, err = reader.ListWithMetricSort(s.ctx, params, "", "", "", "metric-scope-", 0, "", 0, start, end)
	s.Require().NoError(err)
	s.Require().Equal([]int64{a.ID, b.ID, c.ID}, accountMetricTestIDs(got.Accounts))
	s.Require().InDelta(91.81818, *got.CacheStats[a.ID].CacheHitRate, 0.0001)
}

func accountMetricTestIDs(rows []service.Account) []int64 {
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

// Use actual PostgreSQL log rows and count only the repository's original
// aggregate SQL (not a conditional HTTP response). All data is isolated by
// the suite transaction.
type metricRateFailOnce struct {
	sqlExecutor
	calls int
}

func (r *metricRateFailOnce) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.calls++
	if r.calls == 1 {
		return nil, errors.New("fixture aggregate unavailable")
	}
	return r.sqlExecutor.QueryContext(ctx, query, args...)
}

type metricRateWaiterKey struct{}
type metricRateQueryLockKey struct{}
type metricRateFixtureKey struct{}
type metricRateWaiter struct {
	ready chan struct{}
	once  sync.Once
}

type metricRateBlockingSQL struct {
	sqlExecutor
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (r *metricRateBlockingSQL) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if r.calls.Add(1) == 1 {
		close(r.started)
		select {
		case <-r.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return r.sqlExecutor.QueryContext(ctx, query, args...)
}

type metricRateOversizedSQL struct {
	sqlExecutor
	calls     int
	oversized bool
	id        int64
}

func (r *metricRateOversizedSQL) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.calls++
	if r.oversized {
		// Simulate a result too large to admit without creating 50k persistent
		// fixture rows. The real aggregate plan is tested separately.
		return r.sqlExecutor.QueryContext(ctx, `SELECT CASE WHEN n=1 THEN $1::bigint ELSE -n::bigint END, ''::text, ''::text, 1::bigint, 1::bigint, 0::bigint, 9::bigint FROM generate_series(1,50000) AS n`, r.id)
	}
	return r.sqlExecutor.QueryContext(ctx, query, args...)
}

func (s *AccountRepoSuite) TestMetricSortCacheReuse() {
	u := mustCreateUser(s.T(), s.client, &service.User{Email: "metric-reuse@example.test"})
	key := mustCreateApiKey(s.T(), s.client, &service.APIKey{UserID: u.ID})
	groups := []int64{
		mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-reuse-first"}).ID,
		mustCreateGroup(s.T(), s.client, &service.Group{Name: "metric-reuse-second"}).ID,
	}
	start := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	logs := newUsageLogRepositoryWithSQL(s.client, s.repo.sql)
	const accounts = 48
	const logsPerAccount = 24
	for i := 0; i < accounts; i++ {
		a := mustCreateAccount(s.T(), s.client, &service.Account{Name: fmt.Sprintf("metric-reuse-%02d", i)})
		for _, group := range groups {
			s.Require().NoError(s.repo.AddToGroup(s.ctx, a.ID, group, 1))
		}
		for j := 0; j < logsPerAccount; j++ {
			group := groups[j%len(groups)]
			_, err := logs.Create(s.ctx, &service.UsageLog{UserID: u.ID, APIKeyID: key.ID, AccountID: a.ID, GroupID: &group, Model: "metric-reuse", InputTokens: 100 - i, CacheReadTokens: i, CreatedAt: start.Add(time.Duration(j) * time.Minute)})
			s.Require().NoError(err)
		}
	}
	capture := &accountPerformanceSQLCapture{sqlExecutor: s.repo.sql}
	reader := newAccountRepositoryWithSQL(s.client.Debug(), capture, nil)
	defer func() {
		if f := reflect.ValueOf(reader).MethodByName("CloseMetricRateCache"); f.IsValid() {
			f.Call(nil)
		}
	}()
	params := pagination.PaginationParams{Page: 1, PageSize: 10, SortBy: "cache_hit_rate", SortOrder: "desc"}
	load := func(p pagination.PaginationParams, group int64, begin, finish time.Time, want int) service.AccountMetricSortResult {
		before := capture.queries
		tick := time.Now()
		result, err := reader.ListWithMetricSort(s.ctx, p, "", "", "", "metric-reuse-", group, "", 0, begin, finish)
		s.Require().NoError(err)
		s.T().Logf("metric-reuse accounts=%d logs=%d group=%d page=%d order=%s elapsed=%s aggregate_sql=%d", accounts, accounts*logsPerAccount, group, p.Page, p.SortOrder, time.Since(tick), capture.queries-before)
		s.Require().Equal(want, capture.queries-before)
		return result
	}
	cold := load(params, groups[0], start, end, 1)
	s.Require().EqualValues(accounts, cold.Total)
	s.Require().Len(cold.Accounts, 10)
	plan, err := s.repo.sql.QueryContext(s.ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+capture.query, capture.args...)
	s.Require().NoError(err)
	s.Require().True(plan.Next())
	var raw []byte
	s.Require().NoError(plan.Scan(&raw))
	s.Require().NoError(plan.Close())
	s.T().Logf("metric-reuse cold aggregate plan: %s", raw)
	params.Page = 2
	warm := load(params, groups[0], start, end, 0)
	s.Require().Len(warm.Accounts, 10)
	s.Require().NotEqual(cold.Accounts[0].ID, warm.Accounts[0].ID)
	params.Page = 1
	params.SortOrder = "asc"
	ascending := load(params, groups[0], start, end, 0)
	s.Require().Less(*ascending.CacheStats[ascending.Accounts[0].ID].CacheHitRate, *cold.CacheStats[cold.Accounts[0].ID].CacheHitRate)
	load(params, groups[1], start, end, 1)
	load(params, groups[0], start.Add(time.Minute), end, 1)
	load(params, groups[0], start, end, 0)
	// Current account fields must not come from the cached aggregation.
	renamed := cold.Accounts[0].ID
	s.Require().NoError(s.client.Account.UpdateOneID(renamed).SetName("metric-reuse-renamed").Exec(s.ctx))
	params.SortOrder = "desc"
	metadata := load(params, groups[0], start, end, 0)
	s.Require().Equal("metric-reuse-renamed", metadata.CacheStats[renamed].Name)

	// Explicit refresh uses the same candidate key, but replaces its stats.
	_, err = logs.Create(s.ctx, &service.UsageLog{UserID: u.ID, APIKeyID: key.ID, AccountID: renamed, GroupID: &groups[0], Model: "metric-reuse", CacheReadTokens: 10000, CreatedAt: start})
	s.Require().NoError(err)
	stale := load(params, groups[0], start, end, 0)
	fresh := reflect.ValueOf(reader).MethodByName("ListWithMetricSortFresh")
	s.Require().True(fresh.IsValid())
	oldQueries := capture.queries
	values := fresh.Call([]reflect.Value{
		reflect.ValueOf(s.ctx), reflect.ValueOf(params), reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf("metric-reuse-"), reflect.ValueOf(groups[0]), reflect.ValueOf(""), reflect.ValueOf(int64(0)), reflect.ValueOf(start), reflect.ValueOf(end),
	})
	s.Require().True(values[1].IsNil(), "%v", values[1].Interface())
	s.Require().Equal(oldQueries+1, capture.queries)
	refreshed, valid := values[0].Interface().(service.AccountMetricSortResult)
	s.Require().True(valid)
	s.Require().Greater(*refreshed.CacheStats[renamed].CacheHitRate, *stale.CacheStats[renamed].CacheHitRate)
	s.Require().Equal(refreshed.CacheStats, load(params, groups[0], start, end, 0).CacheStats)
	// Use real elapsed time in CI; the middle hit must not renew the TTL.
	time.Sleep(16 * time.Second)
	load(params, groups[0], start, end, 0)
	time.Sleep(15 * time.Second)
	load(params, groups[0], start, end, 1)
	failed := &metricRateFailOnce{sqlExecutor: s.repo.sql}
	recovery := newAccountRepositoryWithSQL(s.client, failed, nil)
	defer func() {
		if f := reflect.ValueOf(recovery).MethodByName("CloseMetricRateCache"); f.IsValid() {
			f.Call(nil)
		}
	}()
	_, err = recovery.ListWithMetricSort(s.ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
	s.Require().Error(err)
	_, err = recovery.ListWithMetricSort(s.ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
	s.Require().NoError(err)
	_, err = recovery.ListWithMetricSort(s.ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
	s.Require().NoError(err)
	s.Require().Equal(2, failed.calls, "a failed aggregate must never become a cached snapshot")
	// Force returning an oversized replacement must discard the previously
	// admitted snapshot. Simulated large result is only an admission test.
	sizedSQL := &metricRateOversizedSQL{sqlExecutor: s.repo.sql, id: renamed}
	sized := newAccountRepositoryWithSQL(s.client, sizedSQL, nil)
	defer func() {
		if f := reflect.ValueOf(sized).MethodByName("CloseMetricRateCache"); f.IsValid() {
			f.Call(nil)
		}
	}()
	_, err = sized.ListWithMetricSort(s.ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
	s.Require().NoError(err)
	sizedSQL.oversized = true
	freshSized := reflect.ValueOf(sized).MethodByName("ListWithMetricSortFresh")
	s.Require().True(freshSized.IsValid())
	replacement := freshSized.Call([]reflect.Value{reflect.ValueOf(s.ctx), reflect.ValueOf(params), reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf(""), reflect.ValueOf("metric-reuse-"), reflect.ValueOf(groups[0]), reflect.ValueOf(""), reflect.ValueOf(int64(0)), reflect.ValueOf(start), reflect.ValueOf(end)})
	s.Require().True(replacement[1].IsNil())
	replacementStats := replacement[0].FieldByName("CacheStats")
	item := replacementStats.MapIndex(reflect.ValueOf(renamed))
	s.Require().True(item.IsValid())
	s.Require().Equal(90.0, item.FieldByName("CacheHitRate").Elem().Float())
	sizedSQL.oversized = false
	afterSized, err := sized.ListWithMetricSort(s.ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
	s.Require().NoError(err)
	s.Require().Equal(3, sizedSQL.calls, "oversized replacement must not leave the old admitted snapshot")
	s.Require().Equal(refreshed.CacheStats[renamed], afterSized.CacheStats[renamed])

	// Hold the first raw aggregation so a second list request genuinely
	// overlaps it. Cancel a waiter without cancelling the shared read.
	blocked := &metricRateBlockingSQL{sqlExecutor: s.repo.sql, started: make(chan struct{}), release: make(chan struct{})}
	concurrent := newAccountRepositoryWithSQL(s.client, blocked, nil)
	type queryResult struct {
		result service.AccountMetricSortResult
		err    error
	}
	var queryMu sync.Mutex
	concurrentCtx, cancelConcurrent := context.WithTimeout(context.WithValue(s.ctx, metricRateFixtureKey{}, &queryMu), 10*time.Second)
	var releaseOnce sync.Once
	releaseBlocked := func() { releaseOnce.Do(func() { close(blocked.release) }) }
	var work sync.WaitGroup
	// testEntTx has one lib/pq connection. Serialize the entire Ent query
	// (including eager-loaded relationships), not just its initial Query call.
	// The fixture token prevents the shared Ent interceptor registration from
	// affecting other tests; the lock marker allows nested eager loads.
	s.client.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, query ent.Query) (ent.Value, error) {
			if ctx.Value(metricRateFixtureKey{}) != &queryMu {
				return next.Query(ctx, query)
			}
			if ctx.Value(metricRateQueryLockKey{}) == nil {
				queryMu.Lock()
				defer queryMu.Unlock()
				ctx = context.WithValue(ctx, metricRateQueryLockKey{}, true)
			}
			value, err := next.Query(ctx, query)
			if waiter, ok := ctx.Value(metricRateWaiterKey{}).(*metricRateWaiter); ok && waiter != nil {
				waiter.once.Do(func() { close(waiter.ready) })
			}
			return value, err
		})
	}))
	defer func() {
		// Release the fixture first and let successful callers finish the
		// singleflight writer. On a deadline failure a cancelled caller may
		// leave before its read unwinds; don't race that writer with Close.
		releaseBlocked()
		work.Wait()
		if concurrentCtx.Err() == nil || !s.T().Failed() {
			if f := reflect.ValueOf(concurrent).MethodByName("CloseMetricRateCache"); f.IsValid() {
				f.Call(nil)
			}
		}
		cancelConcurrent()
	}()
	launch := func(ctx context.Context, out chan<- queryResult) {
		work.Add(1)
		go func() {
			defer work.Done()
			result, err := concurrent.ListWithMetricSort(ctx, params, "", "", "", "metric-reuse-", groups[0], "", 0, start, end)
			out <- queryResult{result, err}
		}()
	}
	firstCh, secondCh, cancelCh := make(chan queryResult, 1), make(chan queryResult, 1), make(chan queryResult, 1)
	launch(concurrentCtx, firstCh)
	select {
	case <-blocked.started:
	case <-concurrentCtx.Done():
		s.T().Fatal("aggregate never started")
	}
	second := &metricRateWaiter{ready: make(chan struct{})}
	cancelledWaiter := &metricRateWaiter{ready: make(chan struct{})}
	launch(context.WithValue(concurrentCtx, metricRateWaiterKey{}, second), secondCh)
	waitCtx, cancel := context.WithCancel(context.WithValue(concurrentCtx, metricRateWaiterKey{}, cancelledWaiter))
	launch(waitCtx, cancelCh)
	// Both candidate ID reads must fully finish before the raw SQL is
	// released. Cancel only after the candidate query has consumed its rows.
	for _, ready := range []chan struct{}{second.ready, cancelledWaiter.ready} {
		select {
		case <-ready:
		case <-concurrentCtx.Done():
			cancel()
			s.T().Fatal("concurrent candidate IDs did not complete")
		}
	}
	cancel()
	select {
	case cancelled := <-cancelCh:
		s.Require().Error(cancelled.err)
	case <-concurrentCtx.Done():
		s.T().Fatal("cancelled waiter did not leave the shared read")
	}
	select {
	case early := <-secondCh:
		s.T().Fatalf("concurrent list did not wait for the in-flight aggregate: %v", early.err)
	case <-time.After(100 * time.Millisecond):
	}
	releaseBlocked()
	firstResult, secondResult := <-firstCh, <-secondCh
	s.Require().NoError(firstResult.err)
	s.Require().NoError(secondResult.err)
	s.Require().Equal(firstResult.result.CacheStats, secondResult.result.CacheStats)
	s.Require().EqualValues(1, blocked.calls.Load())
	extra := mustCreateAccount(s.T(), s.client, &service.Account{Name: "metric-reuse-added"})
	s.Require().NoError(s.repo.AddToGroup(s.ctx, extra.ID, groups[0], 1))
	changed := load(params, groups[0], start, end, 1)
	s.Require().EqualValues(accounts+1, changed.Total)

}
