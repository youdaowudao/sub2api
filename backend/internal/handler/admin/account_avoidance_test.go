package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountAvoidanceListContract(t *testing.T) {
	svc := newStubAdminService()
	svc.accounts = []service.Account{{ID: 41, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"model_mapping": map[string]any{"alpha": "alpha"}}, Extra: map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"paused": map[string]any{"alpha": map[string]any{"reason": "private-reason"}}}}}}
	h := NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	get := func(query, method, etag string, code int) (map[string]any, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/accounts?"+query, nil)
		req.Header.Set("If-None-Match", etag)
		if method == "restricted" {
			req = req.WithContext(adminaccess.WithPrincipal(req.Context(), &adminaccess.Principal{}))
			method = "jwt"
		}
		router := gin.New()
		router.GET("/api/v1/admin/accounts", func(c *gin.Context) {
			c.Set("auth_method", method)
			h.List(c)
		})
		router.ServeHTTP(rec, req)
		require.Equal(t, code, rec.Code)
		if code == 304 {
			require.Equal(t, etag, rec.Header().Get("ETag"))
			require.Empty(t, rec.Body.Bytes())
			return nil, ""
		}
		var body struct {
			Data map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.NotEmpty(t, rec.Header().Get("ETag"))
		return body.Data, rec.Header().Get("ETag")
	}
	object := func(value any) map[string]any {
		t.Helper()
		result, ok := value.(map[string]any)
		require.True(t, ok)
		return result
	}
	for _, base := range []string{"lite=1", "lite=0"} {
		old, tag := get(base, "jwt", "", 200)
		require.NotContains(t, old, "avoidance_snapshot")
		query := base + "&include_avoidance=1"
		page, v := get(query, "jwt", tag, 200)
		snap := object(page["avoidance_snapshot"])
		require.Equal(t, "unavailable", snap["reason"])
		require.Len(t, snap["coverage"], 3)
		row := object(object(snap["by_account"])["41"])
		require.Equal(t, float64(1), row["whitelist_count"])
		require.NotContains(t, row, "active_count")
		require.Equal(t, []any{map[string]any{"kind": "whitelist_pause", "state": "paused", "model": "alpha"}}, row["items"])
		get(query, "jwt", v, 304)
		denied, _ := get(query, "api_key", v, 200)
		require.Equal(t, map[string]any{"available": false, "scope": "instance", "reason": "not_authorized"}, denied["avoidance_snapshot"])
	}
	require.Equal(t, 8, svc.lastListAccounts.calls)
	restricted, _ := get("include_avoidance=1", "restricted", "", 200)
	require.Equal(t, map[string]any{"available": false, "scope": "instance", "reason": "not_authorized"}, restricted["avoidance_snapshot"])
	svc.accounts = nil
	empty, _ := get("include_avoidance=1&include_running=1", "jwt", "", 200)
	require.Equal(t, map[string]any{}, object(empty["avoidance_snapshot"])["by_account"])
}

func TestAccountAvoidanceContentETag(t *testing.T) {
	s := &service.AccountAvoidanceSnapshot{Scope: "instance", Available: true, CollectedAt: time.Now(), ByAccount: map[int64]*service.AccountAvoidanceSummary{1: {TotalCount: 1}}}
	tag := accountAvoidanceETag("page", s)
	s.CollectedAt = s.CollectedAt.Add(time.Second)
	require.Equal(t, tag, accountAvoidanceETag("page", s))
	s.ByAccount[1].NextChangeAt = s.CollectedAt
	require.NotEqual(t, tag, accountAvoidanceETag("page", s))
	require.Equal(t, "page", accountAvoidanceETag("page", nil))
}

func TestAccountAvoidanceErrorRecordsParams(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/errors?scope=all&display=raw&view=errors&finance=include&error_owner=provider&account_id=41&group_id=9&start_time=2022-08-18T00:00:00Z&end_time=2022-08-19T12:00:00Z", nil)
	f, err := parseOpsErrorRecordsFilter(c, false)
	require.NoError(t, err)
	require.EqualValues(t, 41, *f.AccountID)
	require.EqualValues(t, 9, *f.GroupID)
	require.Equal(t, []string{"all", "raw", "errors", "include", "provider"}, []string{f.Scope, f.Display, f.View, f.Finance, f.Owner})
}
