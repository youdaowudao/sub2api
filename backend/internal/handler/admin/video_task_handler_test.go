//go:build unit

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type adminVideoTaskStore struct {
	service.VideoRelayRepository
	filter        service.VideoRelayAdminFilter
	offset, limit int
	rows          []service.VideoRelayAdminRow
}

func (repo *adminVideoTaskStore) ListAdmin(_ context.Context, filter service.VideoRelayAdminFilter, offset, limit int) ([]service.VideoRelayAdminRow, int64, error) {
	repo.filter, repo.offset, repo.limit = filter, offset, limit
	return repo.rows, 501, nil
}

func TestAdminVideoTasksFiltersAndPageLimit(t *testing.T) {
	const task = "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	repo := &adminVideoTaskStore{}
	router := gin.New()
	router.GET("/video-tasks", NewVideoTaskHandler(repo, nil, nil).List)
	for _, query := range []string{"status=queued", "user_id=0", "user_id=", "task_id=bad", "risk_only=1", "risk_only="} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/video-tasks?"+query, nil))
		require.Equal(t, http.StatusBadRequest, response.Code)
		require.Zero(t, repo.limit, "invalid filters must be rejected before a database read")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/video-tasks?status=failed&user_id=42&risk_only=true&page=2&page_size=500&task_id="+task, nil))
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, service.VideoRelayAdminFilter{UserID: 42, TaskID: task, Status: "failed", RiskOnly: true}, repo.filter)
	require.Equal(t, 200, repo.offset)
	require.Equal(t, 200, repo.limit)
	require.Contains(t, response.Body.String(), `"total":501`)
}

func TestVideoRelayAdminProfitHiddenInSimpleMode(t *testing.T) {
	zero, negative := 0.0, -0.2
	repo := &adminVideoTaskStore{rows: []service.VideoRelayAdminRow{{UpstreamCost: &zero, Profit: &negative}}}
	for _, tc := range []struct {
		mode string
		want bool
	}{{config.RunModeStandard, true}, {config.RunModeSimple, false}} {
		router := gin.New()
		router.GET("/video-tasks", NewVideoTaskHandler(repo, nil, &config.Config{RunMode: tc.mode}).List)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks", nil))
		require.Equal(t, http.StatusOK, rec.Code)
		if tc.want {
			require.Contains(t, rec.Body.String(), `"upstream_cost":0`)
			require.Contains(t, rec.Body.String(), `"profit":-0.2`)
		} else {
			require.NotContains(t, rec.Body.String(), "upstream_cost")
			require.NotContains(t, rec.Body.String(), "profit")
		}
	}
}

func TestVideoRelayAdminFiltersAndDates(t *testing.T) {
	repo := &adminVideoTaskStore{}
	router := gin.New()
	router.GET("/video-tasks", NewVideoTaskHandler(repo, nil, nil).List)
	for _, query := range []string{"account_id=0", "group_id=abc", "start_date=%ZZ&end_date=%ZZ", "start_date=2026-12-1&end_date=2026-12-1", "start_date=2011-12-30&end_date=2011-12-30&timezone=Pacific%2FApia", "start_time=2026-12-01T02:00:00Z&end_time=2026-12-01T01:00:00Z", "api_key_id=1&api_key_id=2", "model=", "billing_state=unknown", "failure_reason=unknown", "start_date=2026-12-01", "start_date=2026-12-02&end_date=2026-12-01", "start_time=2026-12-01T01:00:00Z", "start_date=2026-12-01&end_date=2026-12-01&start_time=2026-12-01T00:00:00Z&end_time=2026-12-01T01:00:00Z"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?"+query, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, query)
		require.Zero(t, repo.limit)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?account_id=1&group_id=2&api_key_id=3&model=fixture&billing_state=refunded&failure_reason=not_sent&start_date=2026-12-01&end_date=2026-12-01&timezone=Asia%2FTokyo", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	fields := reflect.ValueOf(repo.filter)
	for key, want := range map[string]int64{"AccountID": 1, "GroupID": 2, "APIKeyID": 3} {
		require.Equal(t, want, fields.FieldByName(key).Int())
	}
	for key, want := range map[string]string{"Model": "fixture", "BillingState": "refunded", "FailureReason": "not_sent"} {
		require.Equal(t, want, fields.FieldByName(key).String())
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?start_time=2026-12-01T01:00:00Z&end_time=2026-12-01T02:30:00Z", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	for field, want := range map[string]string{"StartAt": "2026-12-01T01:00:00Z", "EndAt": "2026-12-01T02:30:00Z"} {
		value := reflect.ValueOf(repo.filter).FieldByName(field).Interface().(*time.Time)
		require.Equal(t, want, value.UTC().Format(time.RFC3339))
	}
	for _, tc := range []struct{ date, zone, from, to string }{
		{"2026-12-01", "Asia%2FTokyo", "2026-11-30T15:00:00Z", "2026-12-01T15:00:00Z"},
		{"2026-09-06", "America%2FSantiago", "2026-09-06T04:00:00Z", "2026-09-07T03:00:00Z"},
		// Use the historical repeated midnight, not a future DST forecast.
		{"2020-11-01", "America%2FHavana", "2020-11-01T04:00:00Z", "2020-11-02T05:00:00Z"},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?start_date="+tc.date+"&end_date="+tc.date+"&timezone="+tc.zone, nil))
		require.Equal(t, http.StatusOK, rec.Code, tc.zone)
		f := reflect.ValueOf(repo.filter)
		for field, want := range map[string]string{"StartAt": tc.from, "EndAt": tc.to} {
			value := f.FieldByName(field).Interface().(*time.Time)
			require.Equal(t, want, value.UTC().Format(time.RFC3339), tc.zone)
		}
	}
}

func TestVideoRelayBillingCheckFilterAndKindPermissions(t *testing.T) {
	repo := &adminVideoTaskStore{}
	id := "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, mode := range []string{config.RunModeStandard, config.RunModeSimple} {
		h := NewVideoTaskHandler(repo, nil, &config.Config{RunMode: mode})
		router := gin.New()
		router.GET("/video-tasks", h.List)
		router.POST("/video-tasks/:task_id/check-upstream-charge", h.CheckUpstreamCharge)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?billing_check=alert", nil))
		if mode == config.RunModeStandard {
			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "alert", repo.filter.BillingCheck)
		} else {
			require.Equal(t, http.StatusForbidden, rec.Code)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/video-tasks/"+id+"/check-upstream-charge?kind=unknown", nil))
		if mode == config.RunModeStandard {
			require.Equal(t, http.StatusBadRequest, rec.Code)
		} else {
			require.Equal(t, http.StatusForbidden, rec.Code)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/video-tasks/"+id+"/check-upstream-charge?kind=net_v1", nil))
		if mode == config.RunModeStandard {
			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		} else {
			require.Equal(t, http.StatusForbidden, rec.Code)
		}
	}
}

func TestVideoDiagnosticDetailRequiresExplicitSingleTask(t *testing.T) {
	const task = "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, query := range []string{
		"include_upstream_diagnostic=true", "include_upstream_diagnostic=false&task_id=" + task,
		"include_upstream_diagnostic=true&task_id=" + task + "&page=2",
		"include_upstream_diagnostic=true&task_id=" + task + "&page_size=1",
		"include_upstream_diagnostic=true&task_id=" + task + "&status=failed",
		"include_upstream_diagnostic=true&task_id=" + task + "&task_id=" + task,
	} {
		repo := &adminVideoTaskStore{}
		router := gin.New()
		router.GET("/video-tasks", NewVideoTaskHandler(repo, nil, nil).List)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?"+query, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code, query)
		require.Zero(t, repo.limit)
	}
	repo := &adminVideoTaskStore{}
	router := gin.New()
	router.GET("/video-tasks", NewVideoTaskHandler(repo, nil, nil).List)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/video-tasks?include_upstream_diagnostic=true&task_id="+task+"&page=1&page_size=20&timezone=Asia%2FTokyo", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	require.Equal(t, 20, repo.limit)
	require.Equal(t, 0, repo.offset)
	field := reflect.ValueOf(repo.filter).FieldByName("IncludeUpstreamDiagnostic")
	require.True(t, field.IsValid())
	require.True(t, field.Bool())
}
