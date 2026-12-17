package service

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

// GroupOption is a read-only selection summary. Advanced fields are absent
// in simple mode, and count is present only when explicitly requested.
type GroupOption struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Platform        string `json:"platform"`
	Status          string `json:"status"`
	SortOrder       int    `json:"sort_order"`
	DisplayIcon     string `json:"display_icon"`
	DisplayCategory string `json:"display_category"`

	AllowImageGeneration bool `json:"allow_image_generation"`
	*GroupOptionCommercial
	AccountCount *int64 `json:"account_count,omitempty"`
}

type GroupOptionCommercial struct {
	SubscriptionType          string   `json:"subscription_type"`
	IsExclusive               bool     `json:"is_exclusive"`
	RateMultiplier            float64  `json:"rate_multiplier"`
	PeakRateEnabled           bool     `json:"peak_rate_enabled"`
	PeakStart                 string   `json:"peak_start"`
	PeakEnd                   string   `json:"peak_end"`
	PeakRateMultiplier        float64  `json:"peak_rate_multiplier"`
	LongContextPricingEnabled bool     `json:"long_context_pricing_enabled"`
	DailyLimitUSD             *float64 `json:"daily_limit_usd"`
	WeeklyLimitUSD            *float64 `json:"weekly_limit_usd"`
	MonthlyLimitUSD           *float64 `json:"monthly_limit_usd"`
}

type GroupOptionsQuery struct {
	Pagination                                         pagination.PaginationParams
	Platform, Status, Search                           string
	IsExclusive                                        *bool
	All, IncludeInactive, WithAccountCount, SimpleMode bool
	StandardOnly                                       bool // Internal deletion-preview filter; normal callers leave it false.
}

type AdminGroupOptionsService interface {
	ListGroupOptions(context.Context, GroupOptionsQuery) ([]GroupOption, int64, error)
}

func (s *adminServiceImpl) ListGroupOptions(ctx context.Context, query GroupOptionsQuery) ([]GroupOption, int64, error) {
	query.SimpleMode = query.SimpleMode || s.cfg != nil && s.cfg.RunMode == config.RunModeSimple
	if query.SimpleMode {
		query.IsExclusive = nil
	}
	repo, ok := s.groupRepo.(AdminGroupOptionsService)
	if !ok {
		return nil, 0, errors.New("group options reading is unavailable")
	}
	return repo.ListGroupOptions(ctx, query)
}
