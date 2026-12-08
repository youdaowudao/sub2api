//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayRepoAdminEndpointIsReadOnly(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 5)
	repo := NewVideoRelayRepository(integrationDB)
	require.NoError(t, repo.Reserve(ctx, &task))
	_, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `
		UPDATE video_relay_tasks SET
			upstream_task_id='https://example.invalid/test-private-url',
			upstream_request_id='test-private-request',
			error_message='test-private-body'
		WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)

	client := testEntClient(t)
	operator := mustCreateUser(t, client, &service.User{
		Email: "video-admin-" + uuid.NewString() + "@example.com", Role: service.RoleAdmin,
	})
	settings := service.NewSettingService(NewSettingRepository(client), nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	issueKey := func(owner int64, full bool) string {
		t.Helper()
		input := service.ScopedAdminKeyInput{
			Name: "fixture-" + uuid.NewString(), Enabled: true, ConfirmFullAccess: full,
			Policy: adminaccess.Policy{FullAccess: full},
		}
		key, _, err := settings.CreateScopedAdminKey(ctx, input, owner)
		require.NoError(t, err)
		return key
	}
	full := issueKey(operator.ID, true)
	limited := issueKey(operator.ID, false)
	nonAdmin := issueKey(task.UserID, true)
	users := service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil)
	auth := middleware.NewAdminAuthMiddleware(nil, users, settings, nil)
	router := gin.New()
	adminConfig := &config.Config{RunMode: config.RunModeStandard}
	routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{
		Admin: &handler.AdminHandlers{VideoTask: admin.NewVideoTaskHandler(repo, nil, adminConfig)},
	}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }),
		middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	path := "/api/v1/admin/video-tasks"
	do := func(method, suffix, key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path+suffix, nil)
		if key != "" {
			request.Header.Set("x-api-key", key)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	require.Equal(t, http.StatusUnauthorized, do(http.MethodGet, "", "").Code)
	require.Equal(t, http.StatusUnauthorized, do(http.MethodGet, "", nonAdmin).Code)
	require.Equal(t, http.StatusForbidden, do(http.MethodGet, "", limited).Code)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		require.Equal(t, http.StatusNotFound, do(method, "", full).Code)
	}
	for _, param := range []string{"status=queued", "user_id=0", "task_id=invalid", "risk_only=yes"} {
		response := do(http.MethodGet, "?"+param, full)
		require.Equal(t, http.StatusBadRequest, response.Code)
	}

	response := do(http.MethodGet,
		fmt.Sprintf("?status=confirmation&user_id=%d&task_id=%s&page_size=250", task.UserID, task.TaskID), full)
	require.Equal(t, http.StatusOK, response.Code)
	var envelope struct {
		Data struct {
			Items    []map[string]json.RawMessage `json:"items"`
			Total    int                          `json:"total"`
			PageSize int                          `json:"page_size"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	require.Equal(t, 1, envelope.Data.Total)
	require.Equal(t, 200, envelope.Data.PageSize)
	require.Len(t, envelope.Data.Items, 1)
	item := envelope.Data.Items[0]
	require.ElementsMatch(t, []string{
		"task_id", "user_id", "user_email", "user_name", "group_id", "group_name", "account_id", "account_name", "account_deleted", "model", "upstream_model", "seconds", "resolution",
		"hold_amount", "billing", "billing_check", "status", "billing_state", "failure_reason", "upstream_task_id", "created_at", "settled_at", "risk",
		"progress", "display_stage", "api_key_id", "sent_at", "updated_at", "has_upstream_diagnostic",
		"storage_state", "storage_due_at", "storage_size", "storage_attempts", "storage_error", "storage_versioned", "retention_expires_at", "storage_expired",
	}, slices.Collect(maps.Keys(item)))
	require.JSONEq(t, `false`, string(item["has_upstream_diagnostic"]))
	require.NotContains(t, item, "upstream_diagnostic")
	var check map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(item["billing_check"], &check))
	require.ElementsMatch(t, []string{"state", "flags", "can_review", "settlement", "review"}, slices.Collect(maps.Keys(check)))
	require.JSONEq(t, `"not_due"`, string(check["state"]))
	require.JSONEq(t, `false`, string(check["can_review"]))
	require.JSONEq(t, `null`, string(check["review"]))
	require.JSONEq(t, `null`, string(item["storage_state"]))
	require.JSONEq(t, `null`, string(item["retention_expires_at"]))
	require.JSONEq(t, `"confirmation"`, string(item["status"]))
	require.JSONEq(t, `0`, string(item["progress"]))
	require.JSONEq(t, `"confirming"`, string(item["display_stage"]))
	require.JSONEq(t, `""`, string(item["upstream_task_id"]))
	require.NotContains(t, response.Body.String(), "test-private")
	assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)

	// Actual authorized GET returns the non-authoritative diagnostic object in
	// the original list item; the original ID, permissions and projection remain.
	withHistory, original := newStatusIDAcceptedTask(t, repo)
	original.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "first-record-id", TaskID: "unchanged-record-task"}
	updated, err := repo.UpdateProgress(ctx, original, service.VideoRelayStatusInProgress, 15)
	require.NoError(t, err)
	updated.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "recent-record-id"}
	_, err = repo.UpdateProgress(ctx, updated, service.VideoRelayStatusInProgress, 25)
	require.NoError(t, err)
	suffix := "?task_id=" + withHistory.TaskID
	for _, mode := range []string{config.RunModeStandard, config.RunModeSimple} {
		adminConfig.RunMode = mode
		rec := do(http.MethodGet, suffix, full)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var result struct {
			Data struct {
				Items []map[string]json.RawMessage `json:"items"`
				Total int                          `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.Equal(t, 1, result.Data.Total)
		require.Len(t, result.Data.Items, 1)
		if mode == config.RunModeSimple {
			require.NotContains(t, result.Data.Items[0], "billing_check")
		} else {
			require.Contains(t, result.Data.Items[0], "billing_check")
		}
		require.JSONEq(t, `"original-query-id"`, string(result.Data.Items[0]["upstream_task_id"]))
		require.JSONEq(t, `25`, string(result.Data.Items[0]["progress"]))
		require.JSONEq(t, `"generating"`, string(result.Data.Items[0]["display_stage"]))
		require.JSONEq(t, `{"id":{"first":"first-record-id","latest":"recent-record-id"},"task_id":{"first":"unchanged-record-task","latest":"unchanged-record-task"}}`, string(result.Data.Items[0]["upstream_status_ids"]))
		require.Equal(t, http.StatusForbidden, do(http.MethodGet, suffix, limited).Code)
	}
	// Filtering is combined with the original task ID and uses the same total.
	suffix = fmt.Sprintf("?task_id=%s&account_id=%d&group_id=%d&api_key_id=%d&billing_state=held", withHistory.TaskID, withHistory.AccountID, withHistory.GroupID, withHistory.APIKeyID)
	rec := do(http.MethodGet, suffix, full)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"total":1`)
	rec = do(http.MethodGet, suffix+"&start_date=2000-01-01&end_date=2000-01-01", full)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"total":0`)
	assertVideoRelayFunds(t, integrationDB, withHistory, 5, 5, 0)
	const safeMessage = "The total number of reference materials exceeds the limit (maximum: 12). Reduce the number and try again. 参考素材总数量超过限制（上限：12），请减少素材后重试。 The frozen amount was returned. 冻结金额已退回。"
	_, result, err := repo.Settle(ctx, original, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed, ErrorMessage: safeMessage})
	require.NoError(t, err)
	require.True(t, result.Applied)
	rec = do(http.MethodGet, "?task_id="+withHistory.TaskID+"&billing_state=refunded&failure_reason=upstream_failed", full)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"total":1`)
	require.Contains(t, rec.Body.String(), `"progress":25`)
	require.Contains(t, rec.Body.String(), `"failure_message":"`+safeMessage+`"`)
	require.NotContains(t, rec.Body.String(), "submission-request")
	assertVideoRelayFunds(t, integrationDB, withHistory, 10, 0, 0)
}

// Exercise the handler's actual filter contract with several rows for the same
// user, without depending on new Go DTO fields in the RED baseline.
func TestVideoRelayAdminListFiltersAndProgress(t *testing.T) {
	ctx := context.Background()
	base, other := newVideoRelayTask(t, 0, 0), newVideoRelayTask(t, 0, 0)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 1)
	makeRow := func(at time.Time, edit func(*service.VideoRelayTask, *videoListFixtureState)) string {
		t.Helper()
		task := base
		task.TaskID = videoRelayFixtureID()
		state := videoListFixtureState{status: "failed", billing: "refunded", amount: "0", upstreamID: "fixture-" + task.TaskID, failure: service.VideoRelayUpstreamFailed, created: at, settled: &at, sent: true}
		if edit != nil {
			edit(&task, &state)
		}
		insertVideoListFixture(t, task, state)
		_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET progress=20 WHERE task_id=$1`, task.TaskID)
		require.NoError(t, err)
		return task.TaskID
	}
	first := makeRow(start, nil)
	last := makeRow(end.Add(-time.Microsecond), nil)
	makeRow(start.Add(-time.Microsecond), nil)
	makeRow(end, nil)
	middle := start.Add(time.Hour)
	deletedAccount := makeRow(middle, func(task *service.VideoRelayTask, _ *videoListFixtureState) { task.AccountID = other.AccountID })
	makeRow(middle, func(task *service.VideoRelayTask, _ *videoListFixtureState) { task.GroupID = other.GroupID })
	makeRow(middle, func(task *service.VideoRelayTask, _ *videoListFixtureState) { task.APIKeyID = other.APIKeyID })
	makeRow(middle, func(task *service.VideoRelayTask, _ *videoListFixtureState) { task.Model = "fixture-other-model" })
	makeRow(middle, func(_ *service.VideoRelayTask, state *videoListFixtureState) {
		state.status = "in_progress"
		state.billing = "held"
		state.failure = ""
		state.settled = nil
	})
	makeRow(middle, func(_ *service.VideoRelayTask, state *videoListFixtureState) {
		state.failure = service.VideoRelayTrackingExpired
	})
	_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET deleted_at=now() WHERE id=$1`, other.AccountID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	router := gin.New()
	router.GET("/video-tasks", admin.NewVideoTaskHandler(repo, nil, nil).List)
	query := func(params string, wantTotal int) []map[string]json.RawMessage {
		t.Helper()
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/video-tasks?user_id=%d&%s", base.UserID, params), nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var response struct {
			Data struct {
				Items []map[string]json.RawMessage `json:"items"`
				Total int                          `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		require.Equal(t, wantTotal, response.Data.Total, params)
		return response.Data.Items
	}
	query("", 10)
	query(fmt.Sprintf("account_id=%d", base.AccountID), 9)
	query(fmt.Sprintf("group_id=%d", base.GroupID), 9)
	query(fmt.Sprintf("api_key_id=%d", base.APIKeyID), 9)
	query("model=fixture-other-model", 1)
	query("billing_state=refunded", 9)
	query("failure_reason=upstream_failed", 8)
	one := query(fmt.Sprintf("account_id=%d", other.AccountID), 1)
	require.JSONEq(t, fmt.Sprintf(`%q`, deletedAccount), string(one[0]["task_id"]))
	require.JSONEq(t, `true`, string(one[0]["account_deleted"]))
	filters := fmt.Sprintf("account_id=%d&group_id=%d&api_key_id=%d&model=%s&billing_state=refunded&failure_reason=upstream_failed&start_date=2026-12-01&end_date=2026-12-01&timezone=UTC&page_size=1", base.AccountID, base.GroupID, base.APIKeyID, url.QueryEscape(base.Model))
	for page, id := range []string{last, first} {
		rows := query(filters+fmt.Sprintf("&page=%d", page+1), 2)
		require.Len(t, rows, 1)
		require.JSONEq(t, fmt.Sprintf(`%q`, id), string(rows[0]["task_id"]))
		require.JSONEq(t, `20`, string(rows[0]["progress"]))
	}
	require.Empty(t, query(filters+"&page=3", 2))
	exact := query("start_time=2026-12-01T00:00:00Z&end_time=2026-12-01T00:00:01Z", 1)
	require.JSONEq(t, fmt.Sprintf(`%q`, first), string(exact[0]["task_id"]))
}
