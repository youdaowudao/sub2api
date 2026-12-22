//go:build !red_old

package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountGroupWindowCapture struct {
	service.UsageLogRepository
	calls atomic.Int32
	read  func(time.Time, time.Time) ([]usagestats.AccountGroupStat, error)
}

func (r *accountGroupWindowCapture) GetAccountGroupWindowStats(_ context.Context, start, end time.Time) ([]usagestats.AccountGroupStat, error) {
	r.calls.Add(1)
	return r.read(start, end)
}

func TestAccountGroupWindowStatsCacheAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	loc, err := time.LoadLocation("Asia/Singapore")
	require.NoError(t, err)
	now := time.Now().In(loc).AddDate(0, 0, -1)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	end := start.AddDate(0, 0, 1)
	firstRead := make(chan struct{})
	release := make(chan struct{})
	var firstReadOnce sync.Once
	row := usagestats.AccountGroupStat{AccountID: 582, GroupID: 16, GroupName: "fixture", AccountStats: usagestats.AccountStats{Requests: 17, StandardCost: 1.2, UserCost: 0.8}}
	repo := &accountGroupWindowCapture{read: func(from, to time.Time) ([]usagestats.AccountGroupStat, error) {
		if !from.Equal(start) || !to.Equal(end) {
			return nil, errors.New("unexpected window")
		}
		firstReadOnce.Do(func() { close(firstRead) })
		<-release
		return []usagestats.AccountGroupStat{row}, nil
	}}
	h := NewUsageHandler(service.NewUsageService(repo, nil, nil, nil), nil, nil, nil, nil)
	cache := h.accountGroupWindowStatsCache
	router := gin.New()
	router.Use(func(c *gin.Context) { c.Set("auth_method", "jwt") })
	router.GET("/usage/cache-hit-rate", h.CacheHitRate)
	get := func(query string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/usage/cache-hit-rate?"+query, nil))
		return w
	}
	const base = "dimension=account_group&include_window_stats=1&"
	day := start.Format(time.DateOnly)
	q := url.Values{"start_date": {day}, "end_date": {day}, "timezone": {"Asia/Singapore"}}
	dayQuery := base + q.Encode()

	for _, filter := range []string{"account_ids=582", "account_ids=", "group_id=0", "group_id=16", "include_upstream_errors=", "include_upstream_errors=0", "include_upstream_errors=1"} {
		require.Equal(t, http.StatusBadRequest, get(dayQuery+"&"+filter).Code, filter)
	}
	require.Equal(t, http.StatusBadRequest, get("dimension=account_group&"+q.Encode()).Code)
	require.Zero(t, repo.calls.Load())
	// A previous civil date may never be requested again. Loading the next
	// date must discard its expired payload while preserving live entries.
	cache.items["old-window"] = snapshotCacheEntry{Payload: []usagestats.AccountGroupStat{row}, ExpiresAt: time.Now().Add(-time.Second)}
	cache.Set("live-window", []usagestats.AccountGroupStat{row})

	const readers = 8
	var wg sync.WaitGroup
	var ready sync.WaitGroup
	ready.Add(readers)
	begin := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, readers)
	for range readers {
		wg.Go(func() {
			ready.Done()
			<-begin
			responses <- get(dayQuery)
		})
	}
	ready.Wait()
	close(begin)
	select {
	case <-firstRead:
	case <-time.After(5 * time.Second):
		close(release)
		wg.Wait()
		t.Fatal("date-window reader was not called")
	}
	// Keep the cold loader in flight while the other ready callers enter.
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	close(responses)
	for w := range responses {
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var result struct {
			Data struct {
				Rows   []usagestats.AccountGroupStat `json:"rows"`
				Window adminStatsWindow              `json:"stats_window"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, []usagestats.AccountGroupStat{row}, result.Data.Rows)
		require.Equal(t, adminStatsWindow{StartDate: day, EndDate: day, WindowStart: start.Format(time.RFC3339Nano), WindowEnd: end.Format(time.RFC3339Nano)}, result.Data.Window)
	}
	require.EqualValues(t, 1, repo.calls.Load(), "concurrent date requests share one read")
	require.NotContains(t, cache.items, "old-window")
	require.Contains(t, cache.items, "live-window")
	cacheKey := start.UTC().Format(time.RFC3339Nano) + "/" + end.UTC().Format(time.RFC3339Nano)
	entry, ok := cache.Get(cacheKey)
	require.True(t, ok)
	require.Equal(t, 30*time.Second, cache.ttl)
	require.True(t, entry.ExpiresAt.After(time.Now()))
	require.LessOrEqual(t, time.Until(entry.ExpiresAt), 30*time.Second)
	require.Equal(t, http.StatusOK, get(dayQuery).Code)
	require.EqualValues(t, 1, repo.calls.Load())

	// Expire the real date-window entry without waiting 30 seconds. Errors must
	// never become a cached success or a partial response.
	entry.ExpiresAt = time.Now().Add(-time.Second)
	cache.mu.Lock()
	cache.items[cacheKey] = entry
	cache.mu.Unlock()
	repo.read = func(time.Time, time.Time) ([]usagestats.AccountGroupStat, error) {
		return []usagestats.AccountGroupStat{row}, errors.New("fixture query failed")
	}
	w := get(dayQuery)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.NotContains(t, w.Body.String(), `"rows"`)
	repo.read = func(time.Time, time.Time) ([]usagestats.AccountGroupStat, error) { return nil, nil }
	w = get(dayQuery)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"rows":[]`)
	require.EqualValues(t, 3, repo.calls.Load())

	// Exact windows always read again, even when the same request is repeated.
	exactEnd := start.Add(time.Hour)
	repo.read = func(from, to time.Time) ([]usagestats.AccountGroupStat, error) {
		require.True(t, from.Equal(start))
		require.True(t, to.Equal(exactEnd))
		return []usagestats.AccountGroupStat{row}, nil
	}
	q = url.Values{"start_time": {start.Format(time.RFC3339)}, "end_time": {exactEnd.Format(time.RFC3339)}, "timezone": {"Asia/Singapore"}}
	for range 2 {
		require.Equal(t, http.StatusOK, get(base+q.Encode()).Code)
	}
	require.EqualValues(t, 5, repo.calls.Load())
}
