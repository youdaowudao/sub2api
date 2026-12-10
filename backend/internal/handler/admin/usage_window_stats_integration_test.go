//go:build integration

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountCivilWindowCapture struct {
	*stubAdminService
	start, end time.Time
	errorCalls int
	errorIDs   []int64
	errorGroup int64
	errorStart time.Time
	errorEnd   time.Time
	errorRead  error
}

func (s *accountCivilWindowCapture) GetAccountAdminWindowStats(_ context.Context, ids []int64, start, end time.Time, _ int64) (map[int64]service.AccountAdminWindowStats, error) {
	s.start, s.end = start, end
	return map[int64]service.AccountAdminWindowStats{ids[0]: {WindowStats: service.WindowStats{Requests: 2}}}, nil
}

func (s *accountCivilWindowCapture) GetAccountAdminWindowErrors(_ context.Context, ids []int64, start, end time.Time, groupID int64) (map[int64]int64, error) {
	s.errorCalls++
	s.errorIDs, s.errorGroup, s.errorStart, s.errorEnd = ids, groupID, start, end
	if s.errorRead != nil {
		return nil, s.errorRead
	}
	return map[int64]int64{7: 3}, nil
}

func (s *accountCivilWindowCapture) ListAccountsByWindowMetric(ctx context.Context, _ pagination.PaginationParams, _, _, _, _ string, groupID int64, _ string, _ int64, start, end time.Time, _ bool) (service.AccountMetricSortResult, error) {
	stats, err := s.GetAccountAdminWindowStats(ctx, []int64{7}, start, end, groupID)
	return service.AccountMetricSortResult{
		Accounts: []service.Account{{ID: 7, Name: "test account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusActive}},
		Total:    1, WindowStats: stats,
	}, err
}

func TestAdminWindowStatsCivilMidnight(t *testing.T) {
	for _, tc := range []struct {
		zone, date, first, last string
	}{
		{"America/Santiago", "2026-09-06", "2026-09-06T01:00:00-03:00", "2026-09-07T00:00:00-03:00"},
		{"America/Havana", "2020-11-01", "2020-11-01T00:00:00-04:00", "2020-11-02T00:00:00-05:00"},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			require.NoError(t, err)
			now, err := time.ParseInLocation(time.DateOnly+" 15:04", tc.date+" 12:00", loc)
			require.NoError(t, err)
			repo := &groupWindowStatsCapture{}
			usage := service.NewUsageService(repo, nil, nil, nil)
			accounts := &accountCivilWindowCapture{stubAdminService: newStubAdminService()}
			h := NewUsageHandler(usage, nil, accounts, nil, nil)
			router := gin.New()
			router.GET("/cache", func(c *gin.Context) {
				c.Set("auth_method", "jwt")
				h.windowStats(c, c.Query("dimension"), now)
			})
			q := url.Values{"start_date": {tc.date}, "end_date": {tc.date}, "timezone": {tc.zone}, "include_window_stats": {"1"}}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cache?dimension=group&"+q.Encode(), nil))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())

			var result struct {
				Data struct {
					Window adminStatsWindow       `json:"stats_window"`
					Groups []usagestats.GroupStat `json:"groups"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Equal(t, tc.date, result.Data.Window.StartDate)
			require.Equal(t, tc.date, result.Data.Window.EndDate)
			require.Equal(t, tc.first, result.Data.Window.WindowStart)
			require.Equal(t, tc.last, result.Data.Window.WindowEnd)
			require.Equal(t, tc.first, repo.filters.StartTime.Format(time.RFC3339))
			require.Equal(t, tc.last, repo.filters.EndTime.Format(time.RFC3339))
			w = httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cache?dimension=account&account_ids=7&group_id=9&"+q.Encode(), nil))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var accountResult struct {
				Data struct {
					Window adminStatsWindow                          `json:"stats_window"`
					Stats  map[int64]service.AccountAdminWindowStats `json:"stats"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accountResult))
			wantWindow := result.Data.Window
			wantWindow.GroupID = 9
			require.Equal(t, wantWindow, accountResult.Data.Window)
			require.EqualValues(t, 2, accountResult.Data.Stats[7].Requests)
			require.Equal(t, tc.first, accounts.start.Format(time.RFC3339))
			require.Equal(t, tc.last, accounts.end.Format(time.RFC3339))
		})
	}
}

func TestAdminAccountWindowStatsUpstreamErrors(t *testing.T) {
	accounts := &accountCivilWindowCapture{stubAdminService: newStubAdminService()}
	ops := &service.OpsService{}
	usage := NewUsageHandler(nil, nil, accounts, nil, ops)
	accountList := &AccountHandler{
		adminService:        accounts,
		accountUsageService: service.ProvideAccountUsageService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, ops),
	}
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("auth_method", "jwt") })
	router.GET("/cache", usage.CacheHitRate)
	router.GET("/accounts", accountList.List)

	const window = "&include_window_stats=1&timezone=UTC&start_time=2026-12-09T03:00:00Z&end_time=2026-12-09T03:30:00Z"
	for _, endpoint := range []struct{ name, path string }{
		{"batch", "/cache?dimension=account&account_ids=7&group_id=9"},
		{"list", "/accounts?sort_by=cache_hit_rate&group=9&lite=1"},
		{"numeric sort", "/accounts?sort_by=today_requests&group=9&lite=1"},
	} {
		for _, scenario := range []struct {
			name            string
			enabled, wanted bool
			failure         error
		}{
			{name: "enabled", enabled: true, wanted: true},
			{name: "option omitted", enabled: true},
			{name: "monitoring disabled", wanted: true},
			{name: "count failed", enabled: true, wanted: true, failure: errors.New("test error repository unavailable")},
		} {
			t.Run(endpoint.name+"/"+scenario.name, func(t *testing.T) {
				ops.SetMonitoringEnabled(scenario.enabled)
				accounts.errorCalls, accounts.errorRead = 0, scenario.failure
				uri := endpoint.path + window
				if scenario.wanted {
					uri += "&include_upstream_errors=1"
				}
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, uri, nil))
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var result struct {
					Data struct {
						Stats map[int64]service.AccountAdminWindowStats `json:"stats"`
						Items []struct {
							Stats service.AccountAdminWindowStats `json:"window_stats"`
						} `json:"items"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				stats := result.Data.Stats[7]
				if endpoint.name != "batch" {
					require.Len(t, result.Data.Items, 1)
					stats = result.Data.Items[0].Stats
				}
				require.EqualValues(t, 2, stats.Requests)
				if !scenario.enabled || !scenario.wanted || endpoint.name == "numeric sort" {
					require.Zero(t, accounts.errorCalls)
					require.Nil(t, stats.UpstreamErrors)
					return
				}
				require.Equal(t, 1, accounts.errorCalls)
				require.Equal(t, []int64{7}, accounts.errorIDs)
				require.EqualValues(t, 9, accounts.errorGroup)
				require.Equal(t, accounts.start, accounts.errorStart)
				require.Equal(t, accounts.end, accounts.errorEnd)
				if scenario.failure != nil {
					require.Nil(t, stats.UpstreamErrors)
				} else {
					require.NotNil(t, stats.UpstreamErrors)
					require.EqualValues(t, 3, *stats.UpstreamErrors)
				}
			})
		}
	}
}
