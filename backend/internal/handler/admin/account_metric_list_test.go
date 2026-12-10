package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type metricListStub struct {
	*stubAdminService
	calls      int
	freshCalls int
}

func (s *metricListStub) ListAccountsByMetric(_ context.Context, params pagination.PaginationParams, _, _, _, _ string, _ int64, _ string, _ int64, _, _ time.Time) (service.AccountMetricSortResult, error) {
	s.calls++
	out := service.AccountMetricSortResult{Accounts: []service.Account{{ID: 5, Name: "metric", Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth, Status: service.StatusActive}}, Total: 1}
	if params.SortBy == service.AccountSortCacheHitRate {
		rate := 82.5
		out.CacheStats = map[int64]usagestats.CacheHitRateItem{5: {ID: 5, Requests: 3, CacheHitRate: &rate}}
	} else {
		out.TodayStats = map[int64]*usagestats.AccountStats{5: {Requests: 9, Tokens: 11, Cost: 2, UserCost: 3}}
	}
	return out, nil
}

func (s *metricListStub) ListAccountsByMetricFresh(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string, locateID int64, start, end time.Time) (service.AccountMetricSortResult, error) {
	s.freshCalls++
	return s.ListAccountsByMetric(ctx, params, platform, accountType, status, search, groupID, privacyMode, locateID, start, end)
}

func TestAccountMetricExplicitRefresh(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &metricListStub{stubAdminService: newStubAdminService()}
	h := &AccountHandler{adminService: svc}
	r := gin.New()
	r.GET("/accounts", h.List)
	today := time.Now().UTC().Format("2006-01-02")
	rateQuery := "sort_by=cache_hit_rate&start_date=" + today + "&end_date=" + today + "&timezone=UTC"
	for _, query := range []string{rateQuery, rateQuery + "&nocache=1", "sort_by=today_requests&nocache=1"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/accounts?"+query, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	}
	require.Equal(t, 3, svc.calls)
	require.Equal(t, 1, svc.freshCalls)
}

func TestAccountMetricListResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &metricListStub{stubAdminService: newStubAdminService()}
	h := &AccountHandler{adminService: svc}
	router := gin.New()
	router.GET("/accounts", h.List)
	router.GET("/rates", h.GetUpstreamBillingRates)
	for _, q := range []string{
		"sort_by=cache_hit_rate&start_date=" + time.Now().UTC().Format("2006-01-02") + "&end_date=" + time.Now().UTC().Format("2006-01-02") + "&timezone=UTC",
		"sort_by=today_requests",
	} {
		for _, lite := range []string{"0", "1"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/accounts?"+q+"&lite="+lite, nil)
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var payload struct {
				Data struct {
					Items []map[string]json.RawMessage `json:"items"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			require.Len(t, payload.Data.Items, 1)
			if q == "sort_by=today_requests" {
				require.Contains(t, payload.Data.Items[0], "today_stats")
			} else {
				require.Contains(t, payload.Data.Items[0], "cache_hit_rate_stats")
			}
			tag := rec.Header().Get("ETag")
			require.NotEmpty(t, tag)
			req = httptest.NewRequest(http.MethodGet, "/accounts?"+q+"&lite="+lite, nil)
			req.Header.Set("If-None-Match", tag)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusNotModified, rec.Code)
		}
	}
	require.Equal(t, 8, svc.calls)
	for _, query := range []string{"account_ids=3,7,2", "account_ids=3,3", "account_ids=3&sort_by=name", "account_ids=0"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/rates?"+query, nil))
		if query == "account_ids=3,7,2" {
			require.Equal(t, 200, rec.Code)
			require.Contains(t, rec.Body.String(), "\"account_id\":3")
		} else {
			require.Equal(t, 400, rec.Code)
		}
	}
}

func TestAccountMetricCacheWindowMetadata(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AccountHandler{adminService: &metricListStub{stubAdminService: newStubAdminService()}}
	r := gin.New()
	r.GET("/accounts", h.List)
	today := time.Now().UTC().Format("2006-01-02")
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	load := func(date, group, etag string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/accounts?sort_by=cache_hit_rate&lite=1&timezone=UTC&start_date="+date+"&end_date="+date+"&group="+group, nil)
		req.Header.Set("If-None-Match", etag)
		r.ServeHTTP(w, req)
		return w
	}
	for _, group := range []string{"7", "8"} {
		w := load(today, group, "")
		require.Equal(t, 200, w.Code, w.Body.String())
		var payload struct {
			Data struct {
				Window map[string]any `json:"cache_hit_rate_window"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, today, payload.Data.Window["start_date"])
		require.Equal(t, today, payload.Data.Window["end_date"])
		require.Equal(t, group, fmt.Sprint(payload.Data.Window["group_id"]))
		require.Equal(t, 304, load(today, group, w.Header().Get("ETag")).Code)
		require.Equal(t, 200, load(yesterday, group, w.Header().Get("ETag")).Code)
	}
	a := load(today, "7", "")
	require.Equal(t, 200, load(today, "8", a.Header().Get("ETag")).Code)
}

type accountWindowListStub struct {
	*metricListStub
	windowCalls int
	force       bool
	groupID     int64
}

func (s *accountWindowListStub) ListAccountsByWindowMetric(ctx context.Context, params pagination.PaginationParams, platform, accountType, status, search string, groupID int64, privacyMode string, locateID int64, start, end time.Time, force bool) (service.AccountMetricSortResult, error) {
	s.windowCalls++
	s.force, s.groupID = force, groupID
	return s.ListAccountsByMetric(ctx, params, platform, accountType, status, search, groupID, privacyMode, locateID, start, end)
}

func TestAccountListWindowStats(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &accountWindowListStub{metricListStub: &metricListStub{stubAdminService: newStubAdminService()}}
	h := &AccountHandler{adminService: svc}
	r := gin.New()
	r.GET("/accounts", func(c *gin.Context) {
		if c.Query("auth") != "key" {
			c.Set("auth_method", "jwt")
		}
		h.List(c)
	})
	now := time.Now().UTC()
	today := now.Format(time.DateOnly)
	query := "/accounts?sort_by=cache_hit_rate&include_window_stats=1&nocache=1&group=7&timezone=UTC&start_date=" + today + "&end_date=" + today
	etags := map[string]string{}
	for _, lite := range []string{"0", "1"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, query+"&lite="+lite, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var payload struct {
			Data struct {
				Window struct {
					Start   string `json:"window_start"`
					GroupID int64  `json:"group_id"`
				} `json:"stats_window"`
				Items []map[string]json.RawMessage `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &payload))
		require.Equal(t, today+"T00:00:00Z", payload.Data.Window.Start)
		require.EqualValues(t, 7, payload.Data.Window.GroupID)
		require.Len(t, payload.Data.Items, 1)
		etags[lite] = w.Header().Get("ETag")
		require.NotEmpty(t, etags[lite])
		require.Contains(t, payload.Data.Items[0], "window_stats")
		require.NotContains(t, payload.Data.Items[0], "today_stats")
	}
	req := httptest.NewRequest(http.MethodGet, strings.ReplaceAll(query, today, now.AddDate(0, 0, -1).Format(time.DateOnly))+"&lite=1", nil)
	req.Header.Set("If-None-Match", etags["1"])
	changed := httptest.NewRecorder()
	r.ServeHTTP(changed, req)
	require.Equal(t, http.StatusOK, changed.Code, changed.Body.String())
	require.NotEqual(t, etags["1"], changed.Header().Get("ETag"))
	for _, scenario := range []struct {
		suffix string
		status int
	}{{"&auth=key", http.StatusForbidden}, {"&start_time=", http.StatusBadRequest}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, query+scenario.suffix, nil))
		require.Equal(t, scenario.status, w.Code, w.Body.String())
	}
	require.Equal(t, 3, svc.windowCalls)
	require.True(t, svc.force)
	require.EqualValues(t, 7, svc.groupID)
}
