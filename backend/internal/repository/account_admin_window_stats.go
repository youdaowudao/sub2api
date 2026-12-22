package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *accountRepository) GetAccountAdminWindowStats(ctx context.Context, ids []int64, start, end time.Time, groupID int64, cached, force bool) (map[int64]service.AccountAdminWindowStats, error) {
	read := func() (map[int64]service.AccountAdminWindowStats, error) {
		return readAccountAdminWindowStats(ctx, r.sql, ids, start, end, groupID)
	}
	if !cached || len(ids) == 0 {
		return read()
	}
	return readAccountMetricSnapshot(ctx, r.metricRate, "window"+metricRateKey(start, end, groupID, ids), force, read)
}

func (r *accountRepository) GetAccountAdminWindowErrors(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return readAccountMetricSnapshot(ctx, r.metricRate, "errors"+metricRateKey(start, end, groupID, ids), false, func() (map[int64]int64, error) {
		return readAccountUpstreamErrorCounts(ctx, r.sql, ids, start, end, groupID)
	})
}

func readAccountAdminWindowStats(ctx context.Context, sqlq sqlExecutor, ids []int64, start, end time.Time, groupID int64) (map[int64]service.AccountAdminWindowStats, error) {
	stats := make(map[int64]service.AccountAdminWindowStats)
	if len(ids) == 0 {
		return stats, nil
	}
	query := `
		SELECT account_id,` + accountWindowAggregateColumns + `,
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(cache_creation_tokens), 0),
			COALESCE(SUM(cache_read_tokens), 0)
		FROM usage_logs
		WHERE account_id = ANY($1) AND created_at >= $2`
	query, args := appendAccountStatsWindowBounds(query, []any{pq.Array(ids), start}, end, groupID)
	rows, err := sqlq.QueryContext(ctx, query+" GROUP BY account_id", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var id, input, creation, read int64
		var row service.AccountAdminWindowStats
		if err := rows.Scan(&id, &row.Requests, &row.Tokens, &row.Cost, &row.StandardCost, &row.UserCost, &input, &creation, &read); err != nil {
			return nil, err
		}
		row.CacheHitRate = usagestats.CalculateCacheHitRate(input, creation, read)
		stats[id] = row
	}
	return stats, rows.Err()
}

func (r *usageLogRepository) GetAccountGroupWindowStats(ctx context.Context, start, end time.Time) (results []usagestats.AccountGroupStat, err error) {
	query := `
		SELECT s.account_id, COALESCE(s.group_id, 0), COALESCE(g.name, ''),
			s.requests, s.tokens, s.cost, s.standard_cost, s.user_cost
		FROM (
			SELECT account_id, group_id,` + accountWindowAggregateColumns + `
			FROM usage_logs
			WHERE created_at >= $1 AND created_at < $2
			GROUP BY account_id, group_id
		) s
		LEFT JOIN groups g ON g.id = s.group_id`
	rows, err := r.sql.QueryContext(ctx, query, start, end)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil && err == nil {
			results, err = nil, closeErr
		}
	}()

	results = make([]usagestats.AccountGroupStat, 0)
	for rows.Next() {
		var row usagestats.AccountGroupStat
		if err := rows.Scan(&row.AccountID, &row.GroupID, &row.GroupName, &row.Requests, &row.Tokens, &row.Cost, &row.StandardCost, &row.UserCost); err != nil {
			return nil, err
		}
		results = append(results, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return results, nil
}

func appendAccountStatsWindowBounds(query string, args []any, end time.Time, groupID int64) (string, []any) {
	if !end.IsZero() {
		args = append(args, end)
		query += fmt.Sprintf(" AND created_at < $%d", len(args))
	}
	if groupID > 0 {
		args = append(args, groupID)
		query += fmt.Sprintf(" AND group_id = $%d", len(args))
	}
	return query, args
}
