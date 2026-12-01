package repository

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestUsageLogRepositoryGetMinuteUsageTrendWithUsageFilters(t *testing.T) {
	start := time.Date(2026, 11, 27, 10, 5, 0, 0, time.FixedZone("UTC+9", 9*3600))
	end := start.Add(time.Hour)
	for _, tc := range []struct {
		name    string
		filters UsageLogFilters
	}{
		{name: "unfiltered"},
		{name: "filtered", filters: UsageLogFilters{GroupID: 7}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, queries := newDashboardSQLRecorder(t)
			expectation := mock.ExpectQuery("minute trend")
			if tc.filters.GroupID > 0 {
				expectation.WithArgs(start, end, tc.filters.GroupID)
			} else {
				expectation.WithArgs(start, end)
			}
			expectation.WillReturnRows(sqlmock.NewRows([]string{
				"date", "requests", "input_tokens", "output_tokens", "cache_creation_tokens", "cache_read_tokens", "total_tokens", "cost", "actual_cost",
			}).
				AddRow("2026-11-27T01:05:00Z", 2, 100, 20, 15, 25, 160, 0.5, 0.4).
				AddRow("2026-11-27T01:07:00Z", 1, 5, 10, 0, 0, 15, 0.1, 0.08))

			got, err := repo.GetMinuteUsageTrendWithUsageFilters(context.Background(), start, end, tc.filters)
			require.NoError(t, err)
			require.Equal(t, []TrendDataPoint{
				{Date: "2026-11-27T01:05:00Z", Requests: 2, InputTokens: 100, OutputTokens: 20, CacheCreationTokens: 15, CacheReadTokens: 25, TotalTokens: 160, Cost: 0.5, ActualCost: 0.4},
				{Date: "2026-11-27T01:07:00Z", Requests: 1, InputTokens: 5, OutputTokens: 10, TotalTokens: 15, Cost: 0.1, ActualCost: 0.08},
			}, got)
			require.Len(t, *queries, 1)
			query := (*queries)[0]
			require.Contains(t, query, `TO_CHAR(date_trunc('minute', created_at AT TIME ZONE 'UTC'), 'YYYY-MM-DD"T"HH24:MI:SS"Z"') as date`)
			require.Contains(t, query, "FROM usage_logs WHERE created_at >= $1 AND created_at < $2")
			require.Contains(t, query, "GROUP BY date_trunc('minute', created_at AT TIME ZONE 'UTC') ORDER BY date_trunc('minute', created_at AT TIME ZONE 'UTC') ASC")
			require.NotContains(t, query, "usage_dashboard_hourly")
			require.NotContains(t, query, "usage_dashboard_daily")
			if tc.filters.GroupID > 0 {
				require.Contains(t, query, "AND group_id = $3")
			} else {
				require.NotContains(t, query, "AND group_id")
			}
		})
	}
}

func TestUsageLogRepositoryAdminTrendPreservesRollupNullAndReusesFallback(t *testing.T) {
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	columns := []string{
		"date", "requests", "input_tokens", "output_tokens", "cache_creation_tokens", "cache_read_tokens", "total_tokens", "cost", "actual_cost",
		"account_cost", "image_requests", "image_tokens", "video_requests", "video_tokens",
	}
	t.Run("pre-aggregated point", func(t *testing.T) {
		repo, mock, queries := newDashboardSQLRecorder(t)
		mock.ExpectQuery("daily").WithArgs(start, end).WillReturnRows(sqlmock.NewRows(columns).
			AddRow("2026-11-27", 2, 100, 20, 15, 25, 160, 0.5, 0.4, 0.3, 0, 0, nil, nil))
		got, err := repo.GetAdminUsageTrend(context.Background(), start, end, "day", UsageLogFilters{})
		require.NoError(t, err)
		require.Len(t, *queries, 1)
		require.Contains(t, (*queries)[0], "FROM usage_dashboard_daily")
		require.Equal(t, int64(160), got[0].TotalTokens)
		require.Equal(t, float64(0.3), got[0].AccountCost)
		require.NotNil(t, got[0].ImageTokens)
		require.Zero(t, *got[0].ImageTokens)
		require.Nil(t, got[0].VideoTokens)
	})
	t.Run("empty pre-aggregation", func(t *testing.T) {
		repo, mock, queries := newDashboardSQLRecorder(t)
		mock.ExpectQuery("daily").WithArgs(start, end).WillReturnRows(sqlmock.NewRows(columns))
		mock.ExpectQuery("raw").WithArgs(start, end).WillReturnRows(sqlmock.NewRows(columns).
			AddRow("2026-11-27", 2, 100, 20, 15, 25, 160, 0.5, 0.4, 0.3, 1, 90, 0, 0))
		got, err := repo.GetAdminUsageTrend(context.Background(), start, end, "day", UsageLogFilters{})
		require.NoError(t, err)
		require.Len(t, *queries, 2)
		require.Contains(t, (*queries)[1], "FROM usage_logs")
		require.Contains(t, (*queries)[1], "COUNT(*) FILTER")
		require.Equal(t, int64(90), *got[0].ImageTokens)
		require.Zero(t, *got[0].VideoTokens)
	})
}

func TestUsageLogRepositoryGetUserSpendingRankingTotalUsers(t *testing.T) {
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	for _, tc := range []struct {
		name       string
		totalUsers int64
	}{
		{name: "more users than limit", totalUsers: 25},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, queries := newDashboardSQLRecorder(t)
			rows := sqlmock.NewRows([]string{
				"user_id", "email", "username", "actual_cost", "requests", "tokens", "total_actual_cost", "total_requests", "total_tokens", "total_users",
			})
			if tc.totalUsers > 0 {
				rows.AddRow(1, "user@example.com", "user", 10.5, 20, 100, 50.0, 100, 500, tc.totalUsers)
			}
			mock.ExpectQuery("ranking").WithArgs(start, end, 1).WillReturnRows(rows)
			got, err := repo.GetUserSpendingRanking(context.Background(), start, end, 1)
			require.NoError(t, err)
			require.Equal(t, tc.totalUsers, got.TotalUsers)
			require.Len(t, *queries, 1)
			require.Contains(t, (*queries)[0], "COUNT(*) OVER () as total_users FROM user_spend ORDER BY actual_cost DESC, tokens DESC, user_id ASC LIMIT $3")
			if tc.totalUsers > 0 {
				require.Len(t, got.Ranking, 1)
				require.Equal(t, 50.0, got.TotalActualCost)
				require.Equal(t, int64(100), got.TotalRequests)
				require.Equal(t, int64(500), got.TotalTokens)
			} else {
				require.NotNil(t, got.Ranking)
				require.Empty(t, got.Ranking)
				require.Zero(t, got.TotalActualCost)
				require.Zero(t, got.TotalRequests)
				require.Zero(t, got.TotalTokens)
			}
		})
	}
}

func TestUsageLogRepositoryDashboardTodayAverageDurationAggregated(t *testing.T) {
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	now := start.Add(time.Hour)
	for _, tc := range []struct {
		name          string
		todayRequests int64
		todayDuration int64
		hasDailyRow   bool
	}{
		{name: "today has requests", todayRequests: 2, todayDuration: 251, hasDailyRow: true},
		{name: "today has no requests", hasDailyRow: true},
		{name: "today has no daily rollup"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := &usageLogRepository{sql: db}
			mock.ExpectQuery("FROM usage_dashboard_daily").
				WithArgs().
				WillReturnRows(sqlmock.NewRows([]string{
					"total_requests", "total_input_tokens", "total_output_tokens", "total_cache_creation_tokens", "total_cache_read_tokens", "total_cost", "total_actual_cost", "total_account_cost", "total_duration_ms",
				}).AddRow(5, 10, 15, 20, 25, 1.0, 0.9, 0.8, 500))
			todayRows := sqlmock.NewRows([]string{
				"today_requests", "today_input_tokens", "today_output_tokens", "today_cache_creation_tokens", "today_cache_read_tokens", "today_cost", "today_actual_cost", "today_account_cost", "active_users", "total_duration_ms",
			})
			if tc.hasDailyRow {
				todayRows.AddRow(tc.todayRequests, 0, 0, 0, 0, 0.0, 0.0, 0.0, 0, tc.todayDuration)
			}
			mock.ExpectQuery("FROM usage_dashboard_daily WHERE bucket_date =").
				WithArgs(start).
				WillReturnRows(todayRows)
			mock.ExpectQuery("FROM usage_dashboard_hourly").
				WithArgs(now.In(timezone.Location()).Truncate(time.Hour)).
				WillReturnRows(sqlmock.NewRows([]string{"active_users"}).AddRow(0))

			stats := &DashboardStats{}
			require.NoError(t, repo.fillDashboardUsageStatsAggregated(context.Background(), stats, start, now))
			require.Equal(t, int64(5), stats.TotalRequests)
			require.Equal(t, 100.0, stats.AverageDurationMs)
			require.Equal(t, tc.todayRequests, stats.TodayRequests)
			if tc.todayRequests > 0 {
				require.NotNil(t, stats.TodayAverageDurationMs)
				require.Equal(t, 125.5, *stats.TodayAverageDurationMs)
			} else {
				require.Nil(t, stats.TodayAverageDurationMs)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestUsageLogRepositoryDashboardTodayAverageDurationFromUsageLogs(t *testing.T) {
	start := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)
	now := start.Add(time.Hour)
	for _, tc := range []struct {
		name          string
		todayRequests int64
		todayDuration int64
	}{
		{name: "today has requests", todayRequests: 2, todayDuration: 251},
		{name: "today has no requests"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := newSQLMock(t)
			repo := &usageLogRepository{sql: db}
			mock.ExpectQuery("WITH scoped AS").
				WithArgs(start.Add(-24*time.Hour), now, start, start.Add(24*time.Hour)).
				WillReturnRows(sqlmock.NewRows([]string{
					"total_requests", "total_input_tokens", "total_output_tokens", "total_cache_creation_tokens", "total_cache_read_tokens", "total_cost", "total_actual_cost", "total_account_cost", "total_duration_ms",
					"today_requests", "today_input_tokens", "today_output_tokens", "today_cache_creation_tokens", "today_cache_read_tokens", "today_cost", "today_actual_cost", "today_account_cost", "today_duration_ms",
				}).AddRow(5, 10, 15, 20, 25, 1.0, 0.9, 0.8, 500, tc.todayRequests, 0, 0, 0, 0, 0.0, 0.0, 0.0, tc.todayDuration))
			mock.ExpectQuery("WITH scoped AS").
				WithArgs(start, start.Add(24*time.Hour), now, now.Add(time.Hour)).
				WillReturnRows(sqlmock.NewRows([]string{"active_users", "hourly_active_users"}).AddRow(0, 0))

			stats := &DashboardStats{}
			require.NoError(t, repo.fillDashboardUsageStatsFromUsageLogs(context.Background(), stats, start.Add(-24*time.Hour), now, start, now))
			require.Equal(t, int64(5), stats.TotalRequests)
			require.Equal(t, 100.0, stats.AverageDurationMs)
			require.Equal(t, tc.todayRequests, stats.TodayRequests)
			if tc.todayRequests > 0 {
				require.NotNil(t, stats.TodayAverageDurationMs)
				require.Equal(t, 125.5, *stats.TodayAverageDurationMs)
			} else {
				require.Nil(t, stats.TodayAverageDurationMs)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestFillDashboardPerformanceStatsConnectionUsage(t *testing.T) {
	now := time.Date(2026, 11, 28, 1, 5, 30, 123456000, time.UTC)
	cols := []string{"request_count", "token_count", "ws_users", "http_users"}
	for _, tc := range []struct {
		name   string
		values []int64
		err    error
	}{
		{name: "counts", values: []int64{17, 43, 5, 6}},
		{name: "zero", values: []int64{0, 0, 0, 0}},
		{name: "empty result", err: sql.ErrNoRows},
		{name: "query error", err: errors.New("query failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, mock, queries := newDashboardSQLRecorder(t)
			expect := mock.ExpectQuery("global performance").WithArgs(now.Add(-5*time.Minute), now, int16(service.RequestTypeWSV2), int16(service.RequestTypeSync), int16(service.RequestTypeStream))
			if tc.values != nil {
				expect.WillReturnRows(sqlmock.NewRows(cols).AddRow(tc.values[0], tc.values[1], tc.values[2], tc.values[3]))
			} else if errors.Is(tc.err, sql.ErrNoRows) {
				expect.WillReturnRows(sqlmock.NewRows(cols))
			} else {
				expect.WillReturnError(tc.err)
			}
			stats := &DashboardStats{}
			err := repo.fillDashboardPerformanceStats(context.Background(), stats, now)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
				require.Nil(t, stats.ConnectionUsage)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.values[0]/5, stats.Rpm)
				require.Equal(t, tc.values[1]/5, stats.Tpm)
				require.Equal(t, &usagestats.DashboardConnectionUsage{WSUsers: tc.values[2], HTTPUsers: tc.values[3], WindowEnd: now.Format(time.RFC3339Nano)}, stats.ConnectionUsage)
			}
			require.Len(t, *queries, 1)
			query := (*queries)[0]
			require.Contains(t, query, "COUNT(*) as request_count, COALESCE(SUM(input_tokens + output_tokens), 0) as token_count")
			require.Contains(t, query, "COUNT(DISTINCT user_id) FILTER (WHERE created_at < $2 AND (request_type = $3 OR (request_type = 0 AND openai_ws_mode = TRUE))) as ws_users")
			require.Contains(t, query, "COUNT(DISTINCT user_id) FILTER (WHERE created_at < $2 AND ((request_type = $4 OR (request_type = 0 AND stream = FALSE AND openai_ws_mode = FALSE)) OR (request_type = $5 OR (request_type = 0 AND stream = TRUE AND openai_ws_mode = FALSE)))) as http_users")
			require.Contains(t, query, "FROM usage_logs WHERE created_at >= $1")
		})
	}
	t.Run("personal performance unchanged", func(t *testing.T) {
		repo, mock, queries := newDashboardSQLRecorder(t)
		mock.ExpectQuery("personal").WithArgs(sqlmock.AnyArg(), int64(77)).WillReturnRows(sqlmock.NewRows(cols[:2]).AddRow(17, 43))
		rpm, tpm, err := repo.getPerformanceStats(context.Background(), 77)
		require.NoError(t, err)
		require.Equal(t, int64(3), rpm)
		require.Equal(t, int64(8), tpm)
		require.Len(t, *queries, 1)
		require.Equal(t, "SELECT COUNT(*) as request_count, COALESCE(SUM(input_tokens + output_tokens), 0) as token_count FROM usage_logs WHERE created_at >= $1 AND user_id = $2", (*queries)[0])
	})
}

func TestUsageLogRepositoryPricingAnomalyDaysOneQuery(t *testing.T) {
	repo, mock, queries := newDashboardSQLRecorder(t)
	loc := time.FixedZone("UTC+9", 9*3600)
	today := time.Date(2026, 11, 30, 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	asOf := today.Add(5 * time.Hour)
	mock.ExpectQuery("pricing anomalies").WithArgs(yesterday, today, asOf).WillReturnRows(sqlmock.NewRows([]string{"day", "pricing_missing_model", "group_id", "name", "call_count", "last_seen"}).
		AddRow("today", "model", int64(7), "", int64(3), today.UTC()).
		AddRow("yesterday", "", nil, "", int64(9), today.Add(-time.Second).UTC()))
	got, err := repo.GetPricingAnomalyDays(context.Background(), yesterday, today, asOf)
	require.NoError(t, err)
	require.Len(t, *queries, 1)
	require.Contains(t, (*queries)[0], "WHERE pricing_missing_model IS NOT NULL AND created_at >= $1 AND created_at < $3")
	require.Contains(t, (*queries)[0], "CASE WHEN created_at >= $2 THEN 'today' ELSE 'yesterday' END")
	require.Contains(t, (*queries)[0], "LEFT JOIN groups g ON g.id = a.group_id")
	require.Equal(t, "2026-11-30", got.Today.Date)
	require.Equal(t, "2026-11-29", got.Yesterday.Date)
	require.Len(t, got.Today.Items, 1)
	require.Equal(t, int64(7), *got.Today.Items[0].GroupID)
	require.Equal(t, "", got.Today.Items[0].GroupName)
	require.Equal(t, int64(3), got.Today.Items[0].Count)
	require.Equal(t, "2026-11-30T00:00:00+09:00", got.Today.Items[0].LastSeen)
	require.Len(t, got.Yesterday.Items, 1)
	require.Nil(t, got.Yesterday.Items[0].GroupID)
	require.Equal(t, "", got.Yesterday.Items[0].PricingModel)
	require.Equal(t, int64(9), got.Yesterday.Items[0].Count)
}
