package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type ipRelatedUsersRepoStub struct {
	service.AuditLogRepository
	calls  int
	filter service.IPRelatedUsersFilter
	result *service.IPRelatedUsersPage
}

func (r *ipRelatedUsersRepoStub) ListIPRelatedUsers(_ context.Context, f service.IPRelatedUsersFilter) (*service.IPRelatedUsersPage, error) {
	r.calls++
	r.filter = f
	return r.result, nil
}

func TestAuditIPRelatedUsersParametersAndResult(t *testing.T) {
	created := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	repo := &ipRelatedUsersRepoStub{result: &service.IPRelatedUsersPage{Total: 21, Items: []service.IPRelatedUser{{UserID: 42, Email: "fixture@example.test", CreatedAt: &created, Status: "disabled"}}}}
	svc := service.NewAuditLogService(repo, nil)
	t.Cleanup(svc.Stop)
	r := gin.New()
	const path = "/api/v1/admin/audit-logs/ip-related-users"
	r.GET(path, NewAuditLogHandler(svc, nil).ListIPRelatedUsers)
	get := func(v url.Values) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path+"?"+v.Encode(), nil))
		return w
	}
	for _, v := range []url.Values{
		{"kind": {"registered"}}, {"ip": {"example.test"}, "kind": {"registered"}},
		{"ip": {"192.0.2.1/24"}, "kind": {"registered"}}, {"ip": {"192.0.2.1"}},
		{"ip": {"192.0.2.1"}, "kind": {"login"}}, {"ip": {"192.0.2.1"}, "kind": {"registered"}, "window": {""}},
		{"ip": {"192.0.2.1"}, "kind": {"used"}, "window": {"30d"}}, {"ip": {"192.0.2.1"}, "kind": {"used"}, "window": {""}},
	} {
		require.Equal(t, http.StatusBadRequest, get(v).Code, v.Encode())
	}
	require.Zero(t, repo.calls)
	w := get(url.Values{"ip": {" ::ffff:192.0.2.1 "}, "kind": {"registered"}, "page": {"2"}, "page_size": {"1000"}})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, 1, repo.calls)
	require.Equal(t, "::ffff:192.0.2.1", repo.filter.IP)
	require.Equal(t, "192.0.2.1", repo.filter.CanonicalIP)
	require.Equal(t, "registered", repo.filter.Kind)
	require.Equal(t, 2, repo.filter.Page)
	require.Equal(t, 20, repo.filter.PageSize)
	require.True(t, repo.filter.UsageStart.IsZero())
	var body struct {
		Data struct {
			Items []map[string]any `json:"items"`
			Total int64            `json:"total"`
			Page  int              `json:"page"`
			Pages int              `json:"pages"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Equal(t, int64(21), body.Data.Total)
	require.Equal(t, 2, body.Data.Page)
	require.Equal(t, 2, body.Data.Pages)
	require.Equal(t, float64(42), body.Data.Items[0]["user_id"])
	require.Equal(t, "disabled", body.Data.Items[0]["status"])
	require.NotContains(t, body.Data.Items[0], "usage_count")

	count := int64(3)
	repo.result = &service.IPRelatedUsersPage{Total: 1, Items: []service.IPRelatedUser{{UserID: 42, Email: "fixture@example.test", LastUsedAt: &created, UsageCount: &count}}}
	for _, window := range []string{"", "24h", "7d"} {
		q := url.Values{"ip": {"2001:db8::1"}, "kind": {"used"}}
		if window != "" {
			q.Set("window", window)
		}
		before := time.Now().UTC()
		w = get(q)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		duration := 24 * time.Hour
		if window == "7d" {
			duration *= 7
		}
		require.Equal(t, duration, repo.filter.UsageEnd.Sub(repo.filter.UsageStart))
		require.False(t, repo.filter.UsageEnd.Before(before))
		require.False(t, repo.filter.UsageEnd.After(time.Now().UTC()))
		require.Contains(t, w.Body.String(), `"usage_count":3`)
		require.NotContains(t, w.Body.String(), `"created_at"`)
	}
	require.Equal(t, 4, repo.calls)
}
