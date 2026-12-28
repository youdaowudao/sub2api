package repository

import (
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/ent/group"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *groupRepository) ListAutoConnectGroups(ctx context.Context, ids []int64) (map[int64]service.GroupOption, error) {
	rows, err := r.client.Group.Query().
		Where(group.IDIn(ids...), group.StatusEQ(service.StatusActive)).
		Select(group.FieldID, group.FieldPlatform, group.FieldDisplayCategory).All(ctx)
	if err != nil {
		return nil, err
	}
	options := make(map[int64]service.GroupOption, len(rows))
	for _, row := range rows {
		options[row.ID] = service.GroupOption{ID: row.ID, Platform: row.Platform, DisplayCategory: row.DisplayCategory}
	}
	return options, nil
}

func (r *groupRepository) ListGroupOptions(ctx context.Context, request service.GroupOptionsQuery) ([]service.GroupOption, int64, error) {
	// No joins: projection and scalar ordering need no distinct operation.
	q := r.client.Group.Query().Unique(false)
	if request.StandardOnly {
		q.Where(group.SubscriptionTypeEQ(service.SubscriptionTypeStandard))
	}
	params := request.Pagination
	var total int64
	if request.All {
		params = pagination.PaginationParams{Page: 1, PageSize: 10000}
		if request.IncludeInactive {
			// Preserve the old limit-before-simple-filter contract, but don't
			// count a total that the array response never exposes.
			q.Limit(params.Limit())
		} else {
			q = filterGroupList(q, request.Platform, service.StatusActive, "", nil)
		}
	} else {
		if strings.EqualFold(strings.TrimSpace(params.SortBy), "account_count") {
			return nil, 0, infraerrors.BadRequest("GROUP_OPTIONS_SORT_UNSUPPORTED", "account_count sorting requires the full group list")
		}
		if request.SimpleMode {
			q.Where(group.PlatformNEQ(service.PlatformComposite))
		}
		q = filterGroupList(q, request.Platform, request.Status, request.Search, request.IsExclusive)
		count, err := q.Clone().Count(ctx)
		if err != nil {
			return nil, 0, err
		}
		total = int64(count)
		q.Offset(params.Offset()).Limit(params.Limit())
	}
	if request.All && request.SimpleMode && !request.IncludeInactive {
		q.Where(group.PlatformNEQ(service.PlatformComposite))
	}
	for _, order := range groupListOrder(params) {
		q.Order(order)
	}
	fields := []string{group.FieldID, group.FieldName, group.FieldDescription, group.FieldPlatform, group.FieldStatus, group.FieldSortOrder, group.FieldDisplayIcon, group.FieldDisplayCategory, group.FieldAllowImageGeneration}
	if !request.SimpleMode {
		fields = append(fields, group.FieldSubscriptionType, group.FieldIsExclusive, group.FieldRateMultiplier, group.FieldPeakRateEnabled, group.FieldPeakStart, group.FieldPeakEnd, group.FieldPeakRateMultiplier, group.FieldLongContextPricingEnabled, group.FieldDailyLimitUsd, group.FieldWeeklyLimitUsd, group.FieldMonthlyLimitUsd)
	}
	rows, err := q.Select(fields...).All(ctx)
	if err != nil {
		return nil, 0, err
	}
	options := make([]service.GroupOption, 0, len(rows))
	ids := make([]int64, 0, len(rows))
	for _, row := range rows {
		if request.SimpleMode && row.Platform == service.PlatformComposite {
			continue
		}
		opt := service.GroupOption{
			ID: row.ID, Name: row.Name, Description: derefString(row.Description), Platform: row.Platform,
			Status: row.Status, SortOrder: row.SortOrder, DisplayIcon: row.DisplayIcon, DisplayCategory: row.DisplayCategory, AllowImageGeneration: row.AllowImageGeneration,
		}
		if !request.SimpleMode {
			opt.GroupOptionCommercial = &service.GroupOptionCommercial{
				SubscriptionType: row.SubscriptionType, IsExclusive: row.IsExclusive, RateMultiplier: row.RateMultiplier,
				PeakRateEnabled: row.PeakRateEnabled, PeakStart: row.PeakStart, PeakEnd: row.PeakEnd, PeakRateMultiplier: row.PeakRateMultiplier,
				LongContextPricingEnabled: row.LongContextPricingEnabled, DailyLimitUSD: row.DailyLimitUsd,
				WeeklyLimitUSD: row.WeeklyLimitUsd, MonthlyLimitUSD: row.MonthlyLimitUsd,
			}
		}
		options = append(options, opt)
		ids = append(ids, row.ID)
	}
	if request.WithAccountCount {
		counts, err := r.loadAccountCounts(ctx, ids)
		for i := range options {
			var count int64
			if err == nil {
				count = counts[options[i].ID].Total
			}
			options[i].AccountCount = &count
		}
	}
	return options, total, nil
}
