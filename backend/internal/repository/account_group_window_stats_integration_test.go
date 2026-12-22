//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	adminhttp "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountGroupWindowStatsPostgres(t *testing.T) {
	ctx := context.Background()
	tx := testEntTx(t)
	client := tx.Client()
	user := mustCreateUser(t, client, &service.User{Email: "account-group-window@example.test"})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID})
	first := mustCreateAccount(t, client, &service.Account{Name: "account-group-first"})
	deleted := mustCreateAccount(t, client, &service.Account{Name: "account-group-deleted"})
	idle := mustCreateAccount(t, client, &service.Account{Name: "account-group-idle"})
	group := mustCreateGroup(t, client, &service.Group{Name: "account-group-active"})
	deletedGroup := mustCreateGroup(t, client, &service.Group{Name: "account-group-deleted"})
	loc, err := time.LoadLocation("Asia/Singapore")
	require.NoError(t, err)
	now := time.Now().In(loc).AddDate(0, 0, -1)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	// Isolate the full-site log population from other repository tests using
	// the real migrated columns and indexes in this transaction.
	_, err = tx.ExecContext(ctx, "CREATE TEMP TABLE usage_logs (LIKE public.usage_logs INCLUDING ALL) ON COMMIT DROP")
	require.NoError(t, err)
	logs := newUsageLogRepositoryWithSQL(client, tx)
	insert := func(accountID int64, groupID *int64, at time.Time, tokens int, standard, actual float64, rate, statsCost *float64) {
		t.Helper()
		created, err := logs.Create(ctx, &service.UsageLog{
			UserID: user.ID, APIKeyID: key.ID, AccountID: accountID, GroupID: groupID, Model: "fixture",
			InputTokens: tokens, OutputTokens: 2, CacheCreationTokens: 3, CacheReadTokens: 5,
			TotalCost: standard, ActualCost: actual, AccountRateMultiplier: rate, AccountStatsCost: statsCost, CreatedAt: at,
		})
		require.NoError(t, err)
		require.True(t, created)
	}
	double, half, override := 2.0, 0.5, 5.0
	missingGroupID := deletedGroup.ID + 1000000000
	insert(first.ID, &group.ID, start.Add(-time.Microsecond), 1000, 100, 100, nil, nil)
	insert(first.ID, &group.ID, start, 10, 2, 1.5, &double, nil)
	insert(first.ID, &group.ID, start.Add(time.Minute), 20, 3, 2, &half, &override)
	insert(first.ID, &deletedGroup.ID, start.Add(time.Hour), 30, 4, 6, nil, nil)
	insert(deleted.ID, &group.ID, start.Add(2*time.Hour), 40, 7, 8, nil, nil)
	insert(deleted.ID, &missingGroupID, start.Add(2*time.Hour), 60, 11, 12, nil, nil)
	insert(deleted.ID, nil, end.Add(-time.Microsecond), 50, 9, 10, nil, nil)
	insert(deleted.ID, nil, end, 1000, 100, 100, nil, nil)
	_, err = tx.ExecContext(ctx, "UPDATE groups SET deleted_at = NOW() WHERE id = $1", deletedGroup.ID)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "UPDATE accounts SET deleted_at = NOW() WHERE id = $1", deleted.ID)
	require.NoError(t, err)
	// Historical rows make the selected day a narrow range of the real index.
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_logs (user_id, api_key_id, account_id, model, created_at)
		SELECT $1, $2, $3, 'history-fixture', $4::timestamptz - n * INTERVAL '1 minute'
		FROM generate_series(1, 5000) n`, user.ID, key.ID, first.ID, start.AddDate(0, 0, -1))
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "ANALYZE pg_temp.usage_logs")
	require.NoError(t, err)

	capture := &accountPerformanceSQLCapture{sqlExecutor: tx}
	reader := newUsageLogRepositoryWithSQL(client, capture)
	accounts := newAccountRepositoryWithSQL(client, tx, nil)
	defer accounts.CloseMetricRateCache()
	adminService := service.NewAdminService(nil, nil, nil, accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	usage := adminhttp.NewUsageHandler(service.NewUsageService(reader, nil, nil, nil), nil, adminService, nil, nil)
	dashboard := adminhttp.NewDashboardHandler(service.NewDashboardService(reader, nil, nil, nil), nil)
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("auth_method", "jwt") })
	router.GET("/usage/cache-hit-rate", usage.CacheHitRate)
	router.GET("/dashboard/groups", dashboard.GetGroupStats)
	get := func(path string, dst any) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), dst))
	}
	day := start.Format(time.DateOnly)
	values := url.Values{"start_date": {day}, "end_date": {day}, "timezone": {"Asia/Singapore"}}
	var result struct {
		Data struct {
			Rows   []usagestats.AccountGroupStat `json:"rows"`
			Window struct {
				StartDate   string `json:"start_date"`
				EndDate     string `json:"end_date"`
				WindowStart string `json:"window_start"`
				WindowEnd   string `json:"window_end"`
				GroupID     int64  `json:"group_id"`
			} `json:"stats_window"`
		} `json:"data"`
	}
	path := "/usage/cache-hit-rate?dimension=account_group&include_window_stats=1&" + values.Encode()
	get(path, &result)
	require.Equal(t, 1, capture.queries, "cold date window issues exactly one SQL statement")
	require.Equal(t, day, result.Data.Window.StartDate)
	require.Equal(t, day, result.Data.Window.EndDate)
	require.Equal(t, start.Format(time.RFC3339Nano), result.Data.Window.WindowStart)
	require.Equal(t, end.Format(time.RFC3339Nano), result.Data.Window.WindowEnd)
	require.Zero(t, result.Data.Window.GroupID)
	want := []usagestats.AccountGroupStat{
		{AccountID: first.ID, GroupID: group.ID, GroupName: group.Name, AccountStats: usagestats.AccountStats{Requests: 2, Tokens: 50, Cost: 6.5, StandardCost: 5, UserCost: 3.5}},
		{AccountID: first.ID, GroupID: deletedGroup.ID, GroupName: deletedGroup.Name, AccountStats: usagestats.AccountStats{Requests: 1, Tokens: 40, Cost: 4, StandardCost: 4, UserCost: 6}},
		{AccountID: deleted.ID, GroupID: group.ID, GroupName: group.Name, AccountStats: usagestats.AccountStats{Requests: 1, Tokens: 50, Cost: 7, StandardCost: 7, UserCost: 8}},
		{AccountID: deleted.ID, GroupID: missingGroupID, GroupName: "", AccountStats: usagestats.AccountStats{Requests: 1, Tokens: 70, Cost: 11, StandardCost: 11, UserCost: 12}},
		{AccountID: deleted.ID, GroupID: 0, GroupName: "", AccountStats: usagestats.AccountStats{Requests: 1, Tokens: 60, Cost: 9, StandardCost: 9, UserCost: 10}},
	}
	require.ElementsMatch(t, want, result.Data.Rows)
	get(path, &result)
	require.Equal(t, 1, capture.queries, "warm date window issues no SQL")
	require.ElementsMatch(t, want, result.Data.Rows)

	// Explain the statement actually executed by the endpoint against PostgreSQL.
	planRows, err := tx.QueryContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+capture.query, capture.args...)
	require.NoError(t, err)
	defer func() { _ = planRows.Close() }()
	require.True(t, planRows.Next())
	var raw []byte
	require.NoError(t, planRows.Scan(&raw))
	require.NoError(t, planRows.Close())
	t.Logf("account_group day aggregate_reads=1 plan=%s", raw)
	var explain []struct {
		Plan map[string]any `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal(raw, &explain))
	require.Len(t, explain, 1)
	var scans []map[string]any
	var visit func(map[string]any)
	visit = func(node map[string]any) {
		if node["Relation Name"] == "usage_logs" {
			scans = append(scans, node)
		}
		if children, ok := node["Plans"].([]any); ok {
			for _, child := range children {
				visit(child.(map[string]any))
			}
		}
	}
	visit(explain[0].Plan)
	require.Len(t, scans, 1)
	require.EqualValues(t, 1, scans[0]["Actual Loops"])
	require.EqualValues(t, 6, scans[0]["Actual Rows"])

	// Compare the two actual consumer entry points with the new response.
	byGroup := map[int64]usagestats.AccountStats{}
	byAccount := map[int64]usagestats.AccountStats{}
	for _, row := range result.Data.Rows {
		for _, target := range []struct {
			id    int64
			stats map[int64]usagestats.AccountStats
		}{{row.GroupID, byGroup}, {row.AccountID, byAccount}} {
			s := target.stats[target.id]
			s.Requests += row.Requests
			s.Tokens += row.Tokens
			s.Cost += row.Cost
			s.StandardCost += row.StandardCost
			s.UserCost += row.UserCost
			target.stats[target.id] = s
		}
	}
	var groupResult struct {
		Data struct {
			Groups []usagestats.GroupStat `json:"groups"`
		} `json:"data"`
	}
	// All logs in the isolated table belong to this fixture user. Its unique
	// ID also separates the existing global dashboard cache from previous runs.
	get("/dashboard/groups?"+values.Encode()+fmt.Sprintf("&user_id=%d", user.ID), &groupResult)
	require.Len(t, groupResult.Data.Groups, len(byGroup))
	for _, row := range groupResult.Data.Groups {
		s, ok := byGroup[row.GroupID]
		require.True(t, ok)
		require.Equal(t, usagestats.AccountStats{Requests: row.Requests, Tokens: row.TotalTokens, Cost: row.AccountCost, StandardCost: row.Cost, UserCost: row.ActualCost}, s)
	}
	var accountResult struct {
		Data struct {
			Stats map[int64]usagestats.AccountStats `json:"stats"`
		} `json:"data"`
	}
	ids := fmt.Sprintf("%d,%d,%d", first.ID, deleted.ID, idle.ID)
	get("/usage/cache-hit-rate?dimension=account&include_window_stats=1&account_ids="+ids+"&"+values.Encode(), &accountResult)
	require.Len(t, accountResult.Data.Stats, 3)
	for id, stats := range accountResult.Data.Stats {
		require.Equal(t, byAccount[id], stats)
	}
	require.NotContains(t, byAccount, idle.ID, "no zero rows in account_group response")

	exact := url.Values{"start_time": {start.Add(3 * time.Hour).Format(time.RFC3339)}, "end_time": {start.Add(4 * time.Hour).Format(time.RFC3339)}, "timezone": {"Asia/Singapore"}}
	before := capture.queries
	get("/usage/cache-hit-rate?dimension=account_group&include_window_stats=1&"+exact.Encode(), &result)
	require.NotNil(t, result.Data.Rows)
	require.Empty(t, result.Data.Rows)
	require.Equal(t, before+1, capture.queries)

	// More than the account dimension's ID limit, with one log per account.
	// The same exact query must return every new combination with no truncation.
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_logs (user_id, api_key_id, account_id, group_id, model, created_at)
		SELECT $1, $2, $3::bigint + n, $4, 'bulk-fixture', $5
		FROM generate_series(1, 1001) n`, user.ID, key.ID, deleted.ID+1000000000, group.ID, start.Add(3*time.Hour))
	require.NoError(t, err)
	get("/usage/cache-hit-rate?dimension=account_group&include_window_stats=1&"+exact.Encode(), &result)
	require.Len(t, result.Data.Rows, 1001)
	require.Equal(t, before+2, capture.queries)
	seen := make(map[int64]bool, len(result.Data.Rows))
	for _, row := range result.Data.Rows {
		require.EqualValues(t, 1, row.Requests)
		require.Equal(t, group.ID, row.GroupID)
		require.False(t, seen[row.AccountID])
		seen[row.AccountID] = true
	}
}
