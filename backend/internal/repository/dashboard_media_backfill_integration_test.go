//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/stretchr/testify/require"
)

func TestDashboardMediaBackfillPreservesStoredTotals(t *testing.T) {
	ctx := context.Background()
	tx, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `
		CREATE TEMP TABLE usage_dashboard_hourly (LIKE usage_dashboard_hourly INCLUDING ALL) ON COMMIT DROP;
		CREATE TEMP TABLE usage_dashboard_daily (LIKE usage_dashboard_daily INCLUDING ALL) ON COMMIT DROP;
		CREATE TEMP TABLE usage_logs (
			created_at timestamptz, input_tokens integer, output_tokens integer DEFAULT 0,
			cache_creation_tokens integer DEFAULT 0, cache_read_tokens integer DEFAULT 0,
			image_count integer DEFAULT 0, video_count integer DEFAULT 0, billing_mode text
		) ON COMMIT DROP;
	`)
	require.NoError(t, err)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, timezone.Location())
	day := now.AddDate(0, 0, -1)
	hour := day.Add(time.Hour).Truncate(time.Hour)
	mismatch := hour.Add(time.Hour)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_logs (created_at, input_tokens, image_count, billing_mode) VALUES
			($1, 1, 0, 'token'),
			($2, 10, 1, 'image'), ($2, 25, 1, 'video'), ($2, 5, 0, 'token'),
			($3, 100, 1, 'image')
	`, day.AddDate(0, 0, -1), hour.Add(time.Minute), mismatch.Add(time.Minute))
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_dashboard_hourly (bucket_start, total_requests, input_tokens)
		VALUES ($1, 3, 40), ($2, 1, 99)
	`, hour, mismatch)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_dashboard_daily (bucket_date, total_requests, input_tokens)
		VALUES ($1, 4, 139)
	`, day.Format("2006-01-02"))
	require.NoError(t, err)

	repo := newDashboardAggregationRepositoryWithSQL(tx)
	require.NoError(t, repo.BackfillDashboardMedia(ctx, now, time.Minute, time.Second))
	var total, reqs, images, videos int64
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT total_requests, input_tokens, image_tokens, video_tokens
		FROM usage_dashboard_hourly WHERE bucket_start = $1
	`, hour).Scan(&reqs, &total, &images, &videos))
	require.Equal(t, int64(3), reqs)
	require.Equal(t, int64(40), total)
	require.Equal(t, int64(10), images)
	require.Equal(t, int64(25), videos)

	var missing *int64
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT image_tokens FROM usage_dashboard_hourly WHERE bucket_start = $1
	`, mismatch).Scan(&missing))
	require.Nil(t, missing)
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT image_tokens FROM usage_dashboard_daily WHERE bucket_date = $1
	`, day.Format("2006-01-02")).Scan(&missing))
	require.Nil(t, missing)

	// A subsequent run recovers the daily projection once the old hour is complete.
	_, err = tx.ExecContext(ctx, "UPDATE usage_dashboard_hourly SET input_tokens = 100 WHERE bucket_start = $1", mismatch)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "UPDATE usage_dashboard_daily SET input_tokens = 140 WHERE bucket_date = $1", day.Format("2006-01-02"))
	require.NoError(t, err)
	require.NoError(t, repo.BackfillDashboardMedia(ctx, now, time.Minute, time.Second))
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT input_tokens, image_tokens, video_tokens FROM usage_dashboard_daily WHERE bucket_date = $1
	`, day.Format("2006-01-02")).Scan(&total, &images, &videos))
	require.Equal(t, int64(140), total)
	require.Equal(t, int64(110), images)
	require.Equal(t, int64(25), videos)

	currentHour := now.Add(-3 * time.Hour)
	_, err = tx.ExecContext(ctx, "DELETE FROM usage_logs")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "UPDATE usage_dashboard_daily SET image_tokens = NULL WHERE bucket_date = $1", day.Format("2006-01-02"))
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_logs (created_at, input_tokens, output_tokens, image_count, billing_mode)
		VALUES ($1, 1500000000, 1500000000, 1, 'image')
	`, currentHour.Add(time.Minute))
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_dashboard_hourly (bucket_start, total_requests, input_tokens, output_tokens)
		VALUES ($1, 1, 1500000000, 1500000000)
	`, currentHour)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, `
		INSERT INTO usage_dashboard_daily (bucket_date, total_requests, input_tokens, output_tokens)
		VALUES ($1, 1, 1500000000, 1500000000)
	`, now.Format("2006-01-02"))
	require.NoError(t, err)
	require.NoError(t, repo.BackfillDashboardMedia(ctx, now, time.Minute, time.Second))
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT image_tokens, video_tokens FROM usage_dashboard_daily WHERE bucket_date = $1
	`, now.Format("2006-01-02")).Scan(&images, &videos))
	require.Equal(t, int64(3_000_000_000), images)
	require.Zero(t, videos)
	// All hours for yesterday are already populated and its raw rows have expired.
	// Only the daily aggregate is missing fields; it can be rebuilt from those hours.
	require.NoError(t, tx.QueryRowContext(ctx, `
		SELECT image_tokens, video_tokens FROM usage_dashboard_daily WHERE bucket_date = $1
	`, day.Format("2006-01-02")).Scan(&images, &videos))
	require.Equal(t, int64(110), images)
	require.Equal(t, int64(25), videos)
}
