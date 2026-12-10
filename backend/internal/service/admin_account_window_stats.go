package service

import (
	"context"
	"log/slog"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

type AccountAdminWindowStats struct {
	WindowStats
	CacheHitRate *float64 `json:"cache_hit_rate"`
}

type AccountWindowMetricListService interface {
	ListAccountsByWindowMetric(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string, locateID int64, start, end time.Time, force bool) (AccountMetricSortResult, error)
}

type AccountWindowStatsService interface {
	GetAccountAdminWindowStats(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]AccountAdminWindowStats, error)
	GetAccountAdminWindowErrors(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]int64, error)
}

type accountWindowMetricListRepository interface {
	ListWithWindowMetricSort(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string, locateID int64, start, end time.Time, force bool) (AccountMetricSortResult, error)
}

type accountAdminWindowStatsRepository interface {
	GetAccountAdminWindowStats(ctx context.Context, ids []int64, start, end time.Time, groupID int64, cached, force bool) (map[int64]AccountAdminWindowStats, error)
	GetAccountAdminWindowErrors(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]int64, error)
}

func (s *adminServiceImpl) ListAccountsByWindowMetric(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string, locateID int64, start, end time.Time, force bool) (AccountMetricSortResult, error) {
	if err := s.validateAccountMetricListGroup(ctx, groupID, platform, accountType); err != nil {
		return AccountMetricSortResult{}, err
	}
	repo, ok := s.accountRepo.(accountWindowMetricListRepository)
	if !ok {
		return AccountMetricSortResult{}, infraerrors.ServiceUnavailable("ACCOUNT_WINDOW_STATS_UNAVAILABLE", "Account window statistics are unavailable")
	}
	return repo.ListWithWindowMetricSort(ctx, params, platform, accountType, status, search, groupID, privacyMode, locateID, start, end, force)
}

func (s *adminServiceImpl) GetAccountAdminWindowStats(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]AccountAdminWindowStats, error) {
	repo, ok := s.accountRepo.(accountAdminWindowStatsRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("ACCOUNT_WINDOW_STATS_UNAVAILABLE", "Account window statistics are unavailable")
	}
	return repo.GetAccountAdminWindowStats(ctx, ids, start, end, groupID, true, false)
}

func (s *adminServiceImpl) GetAccountAdminWindowErrors(ctx context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]int64, error) {
	repo, ok := s.accountRepo.(accountAdminWindowStatsRepository)
	if !ok {
		return nil, infraerrors.ServiceUnavailable("ACCOUNT_WINDOW_STATS_UNAVAILABLE", "Account window statistics are unavailable")
	}
	return repo.GetAccountAdminWindowErrors(ctx, ids, start, end, groupID)
}

// AccountAdminWindowPage copies cached rows before adding page-only errors, and
// supplies the existing zero-usage representation for accounts without logs.
func AccountAdminWindowPage(ctx context.Context, reader AccountWindowStatsService, stats map[int64]AccountAdminWindowStats, ids []int64, start, end time.Time, groupID int64, includeErrors bool) map[int64]AccountAdminWindowStats {
	var counts map[int64]int64
	if includeErrors && reader != nil && len(ids) > 0 {
		var err error
		counts, err = reader.GetAccountAdminWindowErrors(ctx, ids, start, end, groupID)
		if err != nil {
			counts = nil
			slog.Warn("account_window_upstream_errors_query_failed", "accounts", len(ids), "error", err)
		}
	}
	page := make(map[int64]AccountAdminWindowStats, len(ids))
	for _, id := range ids {
		row := stats[id]
		if counts != nil {
			count := counts[id]
			row.UpstreamErrors = &count
		}
		page[id] = row
	}
	return page
}
