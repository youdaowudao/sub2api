package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

var dashboardSnapshotV2Cache = newSnapshotCache(30 * time.Second)

type dashboardSnapshotV2Stats struct {
	usagestats.DashboardStats
	Uptime int64 `json:"uptime"`
}

type dashboardSnapshotV2Response struct {
	GeneratedAt string `json:"generated_at"`

	StartDate              string `json:"start_date"`
	EndDate                string `json:"end_date"`
	Granularity            string `json:"granularity"`
	TrendUnavailableReason string `json:"trend_unavailable_reason,omitempty"`

	Stats             *dashboardSnapshotV2Stats        `json:"stats,omitempty"`
	Trend             any                              `json:"trend,omitempty"`
	Models            []usagestats.ModelStat           `json:"models,omitempty"`
	Groups            []usagestats.GroupStat           `json:"groups,omitempty"`
	UsersTrend        []usagestats.UserUsageTrendPoint `json:"users_trend,omitempty"`
	PricingAnomalies  *usagestats.PricingAnomalyDays   `json:"pricing_anomalies,omitempty"`
	pricingAnomalyDay string
}

type dashboardSnapshotV2Filters struct {
	UserID                int64
	APIKeyID              int64
	AccountID             int64
	GroupID               int64
	Model                 string
	RequestType           *int16
	Stream                *bool
	NativeCompactionV2    *bool
	BillingType           *int8
	UpstreamModelMismatch *bool
}

type dashboardSnapshotV2CacheKey struct {
	StartTime               string `json:"start_time"`
	EndTime                 string `json:"end_time"`
	Granularity             string `json:"granularity"`
	UserID                  int64  `json:"user_id"`
	APIKeyID                int64  `json:"api_key_id"`
	AccountID               int64  `json:"account_id"`
	GroupID                 int64  `json:"group_id"`
	Model                   string `json:"model"`
	MatchUsageFilters       bool   `json:"match_usage_filters,omitempty"`
	BillingMode             string `json:"billing_mode,omitempty"`
	RequestType             *int16 `json:"request_type"`
	Stream                  *bool  `json:"stream"`
	NativeCompactionV2      *bool  `json:"native_compaction_v2"`
	BillingType             *int8  `json:"billing_type"`
	UpstreamModelMismatch   *bool  `json:"upstream_model_mismatch"`
	IncludeStats            bool   `json:"include_stats"`
	IncludePricingAnomalies bool   `json:"include_pricing_anomalies,omitempty"`
	IncludeTrend            bool   `json:"include_trend"`
	IncludeTrendBreakdown   bool   `json:"include_trend_breakdown,omitempty"`
	IncludeModels           bool   `json:"include_models"`
	IncludeGroups           bool   `json:"include_groups"`
	IncludeUsersTrend       bool   `json:"include_users_trend"`
	UsersTrendLimit         int    `json:"users_trend_limit"`
}

func (h *DashboardHandler) GetSnapshotV2(c *gin.Context) {
	matchUsage := parseBoolQueryWithDefault(c.Query("match_usage_filters"), false)
	startTime, endTime, precise, err := parseDashboardRange(c)
	if matchUsage {
		startTime, endTime, precise, err = resolveAdminUsageStatsWindow(c, true)
	}
	if err != nil || (precise && endTime.Sub(startTime) > maxAdminRecentRange) {
		response.BadRequest(c, "invalid start_time/end_time")
		return
	}
	granularity := strings.TrimSpace(c.DefaultQuery("granularity", "day"))
	if precise {
		granularity = "minute"
	} else if granularity != "hour" {
		granularity = "day"
	}

	includeStats := parseBoolQueryWithDefault(c.Query("include_stats"), true)
	includePricingAnomalies := includeStats && parseBoolQueryWithDefault(c.Query("include_pricing_anomalies"), false)
	var pricingAsOf time.Time
	if includePricingAnomalies {
		pricingAsOf = timezone.Now()
	}
	includeTrend := parseBoolQueryWithDefault(c.Query("include_trend"), true)
	includeTrendBreakdown := includeTrend && parseBoolQueryWithDefault(c.Query("include_trend_breakdown"), false)
	includeModels := parseBoolQueryWithDefault(c.Query("include_model_stats"), true)
	includeGroups := parseBoolQueryWithDefault(c.Query("include_group_stats"), false)
	includeUsersTrend := parseBoolQueryWithDefault(c.Query("include_users_trend"), false)
	if precise && includeUsersTrend {
		response.BadRequest(c, "include_users_trend is not supported with start_time/end_time")
		return
	}
	usersTrendLimit := 12
	if raw := strings.TrimSpace(c.Query("users_trend_limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 50 {
			usersTrendLimit = parsed
		}
	}

	var scoped *usagestats.UsageLogFilters
	var filters *dashboardSnapshotV2Filters
	if matchUsage {
		parsed, ok := parseAdminUsageStatsFilters(c)
		if !ok {
			return
		}
		scoped = &parsed
		filters = &dashboardSnapshotV2Filters{UserID: parsed.UserID, APIKeyID: parsed.APIKeyID, AccountID: parsed.AccountID, GroupID: parsed.GroupID, Model: parsed.Model, RequestType: parsed.RequestType, Stream: parsed.Stream, NativeCompactionV2: parsed.NativeCompactionV2, BillingType: parsed.BillingType, UpstreamModelMismatch: parsed.UpstreamModelMismatch}
	} else {
		filters, err = parseDashboardSnapshotV2Filters(c)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
	}
	billingMode := ""
	forceGroup := false
	if scoped != nil {
		billingMode = scoped.BillingMode
		if !precise && includeGroups && parseBoolQueryWithDefault(c.Query("nocache"), false) {
			a, b, e := service.ResolveCacheHitRateWindow(c.Query("start_date"), c.Query("end_date"), c.Query("timezone"), time.Now())
			forceGroup = e == nil && a.Equal(startTime) && b.Equal(endTime)
		}
	}

	load := func() (any, error) {
		resp, err := h.buildSnapshotV2Response(
			c.Request.Context(),
			startTime,
			endTime,
			granularity,
			precise,
			filters,
			scoped, forceGroup,
			includeStats,
			includeTrend,
			includeTrendBreakdown,
			includeModels,
			includeGroups,
			includeUsersTrend,
			usersTrendLimit,
		)
		if err == nil && includePricingAnomalies {
			h.fillPricingAnomalies(c.Request.Context(), resp, pricingAsOf)
		}
		return resp, err
	}
	var entry snapshotCacheEntry
	var hit bool
	if precise {
		// Minute windows change continuously; do not retain them in process caches.
		entry.Payload, err = load()
		if err == nil {
			entry.ETag = buildETagFromAny(entry.Payload)
		}
	} else {
		keyRaw, _ := json.Marshal(dashboardSnapshotV2CacheKey{
			StartTime:         startTime.UTC().Format(time.RFC3339),
			EndTime:           endTime.UTC().Format(time.RFC3339),
			Granularity:       granularity,
			UserID:            filters.UserID,
			APIKeyID:          filters.APIKeyID,
			AccountID:         filters.AccountID,
			GroupID:           filters.GroupID,
			Model:             filters.Model,
			MatchUsageFilters: matchUsage, BillingMode: billingMode,
			RequestType:             filters.RequestType,
			Stream:                  filters.Stream,
			NativeCompactionV2:      filters.NativeCompactionV2,
			BillingType:             filters.BillingType,
			UpstreamModelMismatch:   filters.UpstreamModelMismatch,
			IncludeStats:            includeStats,
			IncludePricingAnomalies: includePricingAnomalies,
			IncludeTrend:            includeTrend,
			IncludeTrendBreakdown:   includeTrendBreakdown,
			IncludeModels:           includeModels,
			IncludeGroups:           includeGroups,
			IncludeUsersTrend:       includeUsersTrend,
			UsersTrendLimit:         usersTrendLimit,
		})
		if forceGroup {
			// Refresh only the selected group's aggregate; do not reload a warm trend or mutate a shared snapshot.
			if cached, ok := dashboardSnapshotV2Cache.Get(string(keyRaw)); ok {
				var original *dashboardSnapshotV2Response
				original, err = snapshotPayloadAs[*dashboardSnapshotV2Response](cached.Payload)
				if err == nil {
					copy := *original
					copy.Groups, err = h.dashboardService.GetGroupStatsWithUsageFilters(c.Request.Context(), startTime, endTime, *scoped)
					if err != nil {
						err = errors.New("failed to get group statistics")
					}
					copy.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
					entry.Payload = &copy
				}
			} else {
				entry.Payload, err = load()
			}
			if err == nil {
				entry.ETag = buildETagFromAny(entry.Payload)
			}
		} else {
			entry, hit, err = dashboardSnapshotV2Cache.GetOrLoad(string(keyRaw), load)
		}
	}
	if err != nil {
		response.Error(c, 500, err.Error())
		return
	}
	if includePricingAnomalies {
		entry = h.refreshCrossDayPricingAnomalies(c.Request.Context(), entry, pricingAsOf)
	}
	if entry.ETag != "" {
		c.Header("ETag", entry.ETag)
		c.Header("Vary", "If-None-Match")
		if ifNoneMatchMatched(c.GetHeader("If-None-Match"), entry.ETag) {
			c.Status(http.StatusNotModified)
			return
		}
	}
	c.Header("X-Snapshot-Cache", cacheStatusValue(hit))
	response.Success(c, entry.Payload)
}

// Treat missing-price statistics as an independent, optional projection.
func (h *DashboardHandler) fillPricingAnomalies(ctx context.Context, resp *dashboardSnapshotV2Response, asOf time.Time) {
	resp.pricingAnomalyDay = timezone.StartOfDay(asOf).Format("2006-01-02")
	resp.PricingAnomalies = nil
	data, err := h.dashboardService.GetPricingAnomalyDays(ctx, asOf)
	if err != nil {
		// The optional read must not fail the dashboard or add an Ops DB log write.
		logger.L().Warn("dashboard.pricing_anomalies_unavailable",
			zap.Bool(logger.OpsSystemLogSkipField, true), zap.Error(err))
		return
	}
	resp.PricingAnomalies = data
}

// Retain the old cache key and expiry even across midnight. Refresh only the
// anomaly projection in a request-local copy; never mutate a shared snapshot.
func (h *DashboardHandler) refreshCrossDayPricingAnomalies(ctx context.Context, entry snapshotCacheEntry, asOf time.Time) snapshotCacheEntry {
	original, ok := entry.Payload.(*dashboardSnapshotV2Response)
	if !ok || original == nil || original.pricingAnomalyDay == timezone.StartOfDay(asOf).Format("2006-01-02") {
		return entry
	}
	copy := *original
	h.fillPricingAnomalies(ctx, &copy, asOf)
	entry.Payload = &copy
	entry.ETag = buildETagFromAny(entry.Payload)
	return entry
}

func (h *DashboardHandler) buildSnapshotV2Response(
	ctx context.Context,
	startTime, endTime time.Time,
	granularity string,
	precise bool,
	filters *dashboardSnapshotV2Filters,
	scoped *usagestats.UsageLogFilters, forceGroup bool,
	includeStats, includeTrend, includeTrendBreakdown, includeModels, includeGroups, includeUsersTrend bool,
	usersTrendLimit int,
) (*dashboardSnapshotV2Response, error) {
	resp := &dashboardSnapshotV2Response{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		StartDate:   startTime.Format("2006-01-02"),
		EndDate:     dashboardRangeEndDate(endTime, precise),
		Granularity: granularity,
	}

	if includeStats {
		stats, err := h.dashboardService.GetDashboardStats(ctx)
		if err != nil {
			return nil, errors.New("failed to get dashboard statistics")
		}
		resp.Stats = &dashboardSnapshotV2Stats{
			DashboardStats: *stats,
			Uptime:         int64(time.Since(h.startTime).Seconds()),
		}
	}

	// Model and group queries deliberately use the same filters as their cached
	// counterparts (the model filter only applies to the trend).
	usageFilters := usagestats.UsageLogFilters{
		UserID:                filters.UserID,
		APIKeyID:              filters.APIKeyID,
		AccountID:             filters.AccountID,
		GroupID:               filters.GroupID,
		RequestType:           filters.RequestType,
		Stream:                filters.Stream,
		NativeCompactionV2:    filters.NativeCompactionV2,
		BillingType:           filters.BillingType,
		UpstreamModelMismatch: filters.UpstreamModelMismatch,
	}
	trendFilters := usageFilters
	trendFilters.Model = filters.Model
	groupFilters := usageFilters
	if scoped != nil {
		resp.EndDate = endTime.Add(-time.Nanosecond).Format("2006-01-02")
		trendFilters = *scoped
		groupFilters = *scoped
	}
	if includeTrend {
		withoutBilling := trendFilters
		withoutBilling.BillingMode = ""
		if scoped != nil && !precise && trendFilters.BillingMode != "" && usagestats.CanUsePreaggregatedTrend(granularity, withoutBilling) {
			resp.TrendUnavailableReason = "billing_mode_date_scope"
		} else if includeTrendBreakdown {
			var trend []usagestats.AdminTrendPoint
			var err error
			if precise {
				trend, err = h.dashboardService.GetAdminUsageTrend(ctx, startTime, endTime, granularity, trendFilters)
			} else {
				trend, err = h.getAdminUsageTrendCached(ctx, startTime, endTime, granularity, trendFilters)
			}
			if err != nil {
				return nil, errors.New("failed to get usage trend")
			}
			if len(trend) > 0 {
				resp.Trend = trend
			}
		} else {
			var trend []usagestats.TrendDataPoint
			var err error
			if precise {
				trend, err = h.dashboardService.GetMinuteUsageTrendWithUsageFilters(ctx, startTime, endTime, trendFilters)
			} else {
				trend, _, err = h.getUsageTrendWithFiltersCached(ctx, startTime, endTime, granularity, trendFilters)
			}
			if err != nil {
				return nil, errors.New("failed to get usage trend")
			}
			if len(trend) > 0 {
				resp.Trend = trend
			}
		}
	}

	if includeModels {
		var models []usagestats.ModelStat
		var err error
		if precise {
			models, err = h.dashboardService.GetModelStatsWithUsageFiltersBySource(ctx, startTime, endTime, usageFilters, usagestats.ModelSourceRequested)
		} else {
			models, _, err = h.getModelStatsCached(
				ctx,
				startTime,
				endTime,
				filters.UserID,
				filters.APIKeyID,
				filters.AccountID,
				filters.GroupID,
				usagestats.ModelSourceRequested,
				filters.RequestType,
				filters.Stream,
				filters.NativeCompactionV2,
				filters.BillingType,
				filters.UpstreamModelMismatch,
			)
		}
		if err != nil {
			return nil, errors.New("failed to get model statistics")
		}
		resp.Models = models
	}

	if includeGroups {
		var groups []usagestats.GroupStat
		var err error
		if precise || forceGroup {
			groups, err = h.dashboardService.GetGroupStatsWithUsageFilters(ctx, startTime, endTime, groupFilters)
		} else {
			groups, _, err = h.getGroupStatsWithFiltersCached(ctx, startTime, endTime, groupFilters)
		}
		if err != nil {
			return nil, errors.New("failed to get group statistics")
		}
		resp.Groups = groups
	}

	if includeUsersTrend {
		usersTrend, _, err := h.getUserUsageTrendCached(ctx, startTime, endTime, granularity, usersTrendLimit, "tokens")
		if err != nil {
			return nil, errors.New("failed to get user usage trend")
		}
		resp.UsersTrend = usersTrend
	}

	return resp, nil
}

func parseDashboardSnapshotV2Filters(c *gin.Context) (*dashboardSnapshotV2Filters, error) {
	filters := &dashboardSnapshotV2Filters{
		Model: strings.TrimSpace(c.Query("model")),
	}

	if userIDStr := strings.TrimSpace(c.Query("user_id")); userIDStr != "" {
		id, err := strconv.ParseInt(userIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.UserID = id
	}
	if apiKeyIDStr := strings.TrimSpace(c.Query("api_key_id")); apiKeyIDStr != "" {
		id, err := strconv.ParseInt(apiKeyIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.APIKeyID = id
	}
	if accountIDStr := strings.TrimSpace(c.Query("account_id")); accountIDStr != "" {
		id, err := strconv.ParseInt(accountIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.AccountID = id
	}
	if groupIDStr := strings.TrimSpace(c.Query("group_id")); groupIDStr != "" {
		id, err := strconv.ParseInt(groupIDStr, 10, 64)
		if err != nil {
			return nil, err
		}
		filters.GroupID = id
	}

	if requestTypeStr := strings.TrimSpace(c.Query("request_type")); requestTypeStr != "" {
		parsed, err := service.ParseUsageRequestType(requestTypeStr)
		if err != nil {
			return nil, err
		}
		value := int16(parsed)
		filters.RequestType = &value
	} else if streamStr := strings.TrimSpace(c.Query("stream")); streamStr != "" {
		streamVal, err := strconv.ParseBool(streamStr)
		if err != nil {
			return nil, err
		}
		filters.Stream = &streamVal
	}

	if nativeCompactionV2Str := strings.TrimSpace(c.Query("native_compaction_v2")); nativeCompactionV2Str != "" {
		value, err := strconv.ParseBool(nativeCompactionV2Str)
		if err != nil {
			return nil, err
		}
		filters.NativeCompactionV2 = &value
	}

	if billingTypeStr := strings.TrimSpace(c.Query("billing_type")); billingTypeStr != "" {
		v, err := strconv.ParseInt(billingTypeStr, 10, 8)
		if err != nil {
			return nil, err
		}
		bt := int8(v)
		filters.BillingType = &bt
	}

	if mismatchStr := strings.TrimSpace(c.Query("upstream_model_mismatch")); mismatchStr != "" {
		value, err := strconv.ParseBool(mismatchStr)
		if err != nil {
			return nil, err
		}
		filters.UpstreamModelMismatch = &value
	}

	return filters, nil
}
