package admin

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type adminStatsWindow struct {
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	GroupID     int64  `json:"group_id"`
}

func parseAdminStatsWindow(c *gin.Context, groupID int64, now time.Time) (start, end time.Time, window *adminStatsWindow, exact bool, err error) {
	start, end, exact, err = parseAdminRecentRange(c, false)
	if err != nil {
		return
	}
	startDate, endDate := c.Query("start_date"), c.Query("end_date")
	if !exact {
		start, end, err = service.ResolveCacheHitRateWindow(startDate, endDate, c.Query("timezone"), now)
		if err != nil {
			return
		}
	}
	date, lastDate := start.Format(time.DateOnly), end.Add(-time.Nanosecond).Format(time.DateOnly)
	if !start.Before(end) || !exact && (date != startDate || lastDate != endDate) {
		err = errors.New("invalid statistics date range")
		return
	}
	window = &adminStatsWindow{
		StartDate: date, EndDate: lastDate, WindowStart: start.Format(time.RFC3339Nano),
		WindowEnd: end.Format(time.RFC3339Nano), GroupID: max(groupID, 0),
	}
	return
}

func requireAdminStatsWindowAccess(c *gin.Context) bool {
	if (!fullAdminKeyRead(c) && c.GetString("auth_method") != "jwt") ||
		adminaccess.RestrictedFromContext(c.Request.Context()) != nil ||
		adminaccess.AccountRestrictedFromContext(c.Request.Context()) != nil ||
		adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
		response.Forbidden(c, "Statistics windows require full administrator access")
		return false
	}
	return true
}

func (h *UsageHandler) windowStats(c *gin.Context, dimension string, now time.Time) {
	if !requireAdminStatsWindowAccess(c) {
		return
	}
	if dimension != "account" && dimension != "group" && dimension != "account_group" {
		response.BadRequest(c, "statistics windows require account, group or account_group dimension")
		return
	}

	query := c.Request.URL.Query()
	for name := range query {
		switch name {
		case "dimension", "include_window_stats", "start_date", "end_date", "start_time", "end_time", "timezone":
			continue
		case "account_ids", "group_id", "include_upstream_errors":
			if dimension == "account" {
				continue
			}
		}
		response.BadRequest(c, "unsupported statistics window filter: "+name)
		return
	}

	var groupID int64
	if values, present := query["group_id"]; present {
		var err error
		groupID, err = strconv.ParseInt(values[0], 10, 64)
		if err != nil || groupID <= 0 || len(values) != 1 {
			response.BadRequest(c, "invalid group_id")
			return
		}
	}
	start, end, window, exact, err := parseAdminStatsWindow(c, groupID, now)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ctx := c.Request.Context()
	if dimension == "account_group" {
		var rows []usagestats.AccountGroupStat
		if exact {
			rows, err = h.usageService.GetAccountGroupWindowStats(ctx, start, end)
		} else {
			key := start.UTC().Format(time.RFC3339Nano) + "/" + end.UTC().Format(time.RFC3339Nano)
			var entry snapshotCacheEntry
			entry, _, err = h.accountGroupWindowStatsCache.GetOrLoad(key, func() (any, error) {
				h.accountGroupWindowStatsCache.pruneExpired()
				return h.usageService.GetAccountGroupWindowStats(ctx, start, end)
			})
			if err == nil {
				rows, err = snapshotPayloadAs[[]usagestats.AccountGroupStat](entry.Payload)
			}
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if rows == nil {
			rows = []usagestats.AccountGroupStat{}
		}
		response.Success(c, struct {
			Rows   []usagestats.AccountGroupStat `json:"rows"`
			Window *adminStatsWindow             `json:"stats_window"`
		}{rows, window})
		return
	}
	if dimension == "group" {
		var groups []usagestats.GroupStat
		filters := usagestats.UsageLogFilters{}
		if exact {
			groups, err = h.usageService.GetGroupStatsWithFilters(ctx, start, end, filters)
		} else {
			groups, _, err = getDashboardGroupStatsCached(ctx, start, end, filters, h.usageService.GetGroupStatsWithFilters)
		}
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if groups == nil {
			groups = []usagestats.GroupStat{}
		}
		response.Success(c, struct {
			Groups []usagestats.GroupStat `json:"groups"`
			Window *adminStatsWindow      `json:"stats_window"`
		}{groups, window})
		return
	}
	ids, present, ok := parseCacheHitRateAccountIDs(c, dimension)
	if !ok {
		return
	}
	if !present {
		response.BadRequest(c, "account_ids is required")
		return
	}
	reader, ok := h.adminService.(service.AccountWindowStatsService)
	if !ok {
		response.Error(c, http.StatusServiceUnavailable, "Account window statistics are unavailable")
		return
	}
	stats, err := reader.GetAccountAdminWindowStats(ctx, ids, start, end, groupID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	includeErrors := c.Query("include_upstream_errors") == "1" && h.opsService != nil && h.opsService.IsMonitoringEnabled(ctx)
	response.Success(c, struct {
		Stats  map[int64]service.AccountAdminWindowStats `json:"stats"`
		Window *adminStatsWindow                         `json:"stats_window"`
	}{service.AccountAdminWindowPage(ctx, reader, stats, ids, start, end, groupID, includeErrors), window})
}
