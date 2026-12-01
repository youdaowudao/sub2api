package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const (
	dashboardUsageTokens = "input_tokens::bigint + output_tokens + cache_creation_tokens + cache_read_tokens"
	dashboardVideoUsage  = "(video_count > 0 OR COALESCE(billing_mode, '') = 'video')"
	dashboardImageUsage  = "(NOT " + dashboardVideoUsage + " AND COALESCE(image_count, 0) > 0)"

	dashboardMediaAggregates = `,
		COUNT(*) FILTER (WHERE ` + dashboardImageUsage + `) AS image_requests,
		COALESCE(SUM(` + dashboardUsageTokens + `) FILTER (WHERE ` + dashboardImageUsage + `), 0) AS image_tokens,
		COUNT(*) FILTER (WHERE ` + dashboardVideoUsage + `) AS video_requests,
		COALESCE(SUM(` + dashboardUsageTokens + `) FILTER (WHERE ` + dashboardVideoUsage + `), 0) AS video_tokens`

	dashboardDailyMediaAggregates = `,
		CASE WHEN COUNT(*) = COUNT(image_requests) THEN SUM(image_requests) END AS image_requests,
		CASE WHEN COUNT(*) = COUNT(image_tokens) THEN SUM(image_tokens) END AS image_tokens,
		CASE WHEN COUNT(*) = COUNT(video_requests) THEN SUM(video_requests) END AS video_requests,
		CASE WHEN COUNT(*) = COUNT(video_tokens) THEN SUM(video_tokens) END AS video_tokens`

	missingDashboardMedia = "(image_requests IS NULL OR image_tokens IS NULL OR video_requests IS NULL OR video_tokens IS NULL)"
)

type dashboardMediaBackfillDay struct {
	date      string
	firstHour time.Time
}

// BackfillDashboardMedia fills missing media projections during the existing startup job.
func (r *dashboardAggregationRepository) BackfillDashboardMedia(ctx context.Context, now time.Time, lookback, batchTimeout time.Duration) error {
	today := service.GroupUsageTodayStart(now)
	cutoff := now.Add(-lookback).Truncate(time.Hour)
	days, err := r.dashboardMediaBackfillDays(ctx, today, cutoff)
	if err != nil {
		return err
	}
	var failures []error
	for _, day := range days {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		start, err := service.ParseGroupUsageDate(day.date)
		if err != nil {
			return err
		}
		end := start.AddDate(0, 0, 1)
		batchCtx, cancel := context.WithTimeout(ctx, batchTimeout)
		err = r.backfillDashboardMediaDay(batchCtx, day.date, start, end, day.firstHour, cutoff)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", day.date, err))
		}
	}
	return errors.Join(failures...)
}

func (r *dashboardAggregationRepository) dashboardMediaBackfillDays(ctx context.Context, today, cutoff time.Time) ([]dashboardMediaBackfillDay, error) {
	query := `
		WITH bounds AS (
			SELECT LEAST(
				COALESCE((date_trunc('hour', MIN(created_at) AT TIME ZONE $3::text) AT TIME ZONE $3::text) + INTERVAL '1 hour', $1::timestamptz),
				$1::timestamptz
			) AS first_hour
			FROM usage_logs
		), hour_status AS (
			SELECT (bucket_start AT TIME ZONE $3::text)::date AS day,
				BOOL_OR(` + missingDashboardMedia + ` AND bucket_start >= bounds.first_hour AND bucket_start < $2) AS needs_fill,
				BOOL_AND(NOT ` + missingDashboardMedia + `) AS has_media
			FROM usage_dashboard_hourly CROSS JOIN bounds
			GROUP BY 1
		)
		SELECT hour_status.day::text, bounds.first_hour
		FROM hour_status
		CROSS JOIN bounds
		WHERE hour_status.needs_fill
			OR (hour_status.has_media AND EXISTS (
				SELECT 1 FROM usage_dashboard_daily WHERE bucket_date = hour_status.day AND ` + missingDashboardMedia + `
			))
		ORDER BY hour_status.day DESC
	`
	rows, err := r.sql.QueryContext(ctx, query, today, cutoff, timezone.Name())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var days []dashboardMediaBackfillDay
	for rows.Next() {
		var day dashboardMediaBackfillDay
		if err := rows.Scan(&day.date, &day.firstHour); err != nil {
			return nil, err
		}
		days = append(days, day)
	}
	return days, rows.Err()
}

func (r *dashboardAggregationRepository) backfillDashboardMediaDay(ctx context.Context, date string, start, end, firstHour, cutoff time.Time) error {
	query := `
		WITH raw AS (
			SELECT date_trunc('hour', created_at AT TIME ZONE $6::text) AT TIME ZONE $6::text AS bucket_start,
				COUNT(*) AS total_requests,
				COALESCE(SUM(` + dashboardUsageTokens + `), 0) AS total_tokens` + dashboardMediaAggregates + `
			FROM usage_logs
			WHERE created_at >= GREATEST($2::timestamptz, $4::timestamptz)
				AND created_at < LEAST($3::timestamptz, $5::timestamptz)
			GROUP BY 1
		), updated AS (
			UPDATE usage_dashboard_hourly AS h
			SET image_requests = raw.image_requests, image_tokens = raw.image_tokens,
				video_requests = raw.video_requests, video_tokens = raw.video_tokens
			FROM raw
			WHERE h.bucket_start = raw.bucket_start
				AND (h.image_requests IS NULL OR h.image_tokens IS NULL OR h.video_requests IS NULL OR h.video_tokens IS NULL)
				AND h.total_requests = raw.total_requests
				AND h.input_tokens + h.output_tokens + h.cache_creation_tokens + h.cache_read_tokens = raw.total_tokens
			RETURNING h.bucket_start, h.image_requests, h.image_tokens, h.video_requests, h.video_tokens
		), hours AS (
			SELECT h.total_requests, h.input_tokens + h.output_tokens + h.cache_creation_tokens + h.cache_read_tokens AS total_tokens,
				COALESCE(updated.image_requests, h.image_requests) AS image_requests,
				COALESCE(updated.image_tokens, h.image_tokens) AS image_tokens,
				COALESCE(updated.video_requests, h.video_requests) AS video_requests,
				COALESCE(updated.video_tokens, h.video_tokens) AS video_tokens
			FROM usage_dashboard_hourly AS h
			LEFT JOIN updated ON h.bucket_start = updated.bucket_start
			WHERE h.bucket_start >= $2 AND h.bucket_start < $3
		), totals AS (
			SELECT SUM(total_requests) AS total_requests, SUM(total_tokens) AS total_tokens` + dashboardDailyMediaAggregates + `
			FROM hours
		)
		UPDATE usage_dashboard_daily AS d
		SET image_requests = t.image_requests, image_tokens = t.image_tokens,
			video_requests = t.video_requests, video_tokens = t.video_tokens
		FROM totals AS t
		WHERE d.bucket_date = $1::date
			AND (d.image_requests IS NULL OR d.image_tokens IS NULL OR d.video_requests IS NULL OR d.video_tokens IS NULL)
			AND t.image_requests IS NOT NULL AND t.image_tokens IS NOT NULL AND t.video_requests IS NOT NULL AND t.video_tokens IS NOT NULL
			AND d.total_requests = t.total_requests
			AND d.input_tokens + d.output_tokens + d.cache_creation_tokens + d.cache_read_tokens = t.total_tokens
	`
	_, err := r.sql.ExecContext(ctx, query, date, start, end, firstHour, cutoff, timezone.Name())
	return err
}
