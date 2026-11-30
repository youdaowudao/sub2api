//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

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
		"hold_amount", "status", "billing_state", "failure_reason", "upstream_task_id", "created_at", "settled_at", "risk",
		"storage_state", "storage_due_at", "storage_size", "storage_attempts", "storage_error", "storage_versioned", "retention_expires_at", "storage_expired",
	}, slices.Collect(maps.Keys(item)))
	require.JSONEq(t, `null`, string(item["storage_state"]))
	require.JSONEq(t, `null`, string(item["retention_expires_at"]))
	require.JSONEq(t, `"confirmation"`, string(item["status"]))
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
		require.JSONEq(t, `"original-query-id"`, string(result.Data.Items[0]["upstream_task_id"]))
		require.JSONEq(t, `{"id":{"first":"first-record-id","latest":"recent-record-id"},"task_id":{"first":"unchanged-record-task","latest":"unchanged-record-task"}}`, string(result.Data.Items[0]["upstream_status_ids"]))
		require.Equal(t, http.StatusForbidden, do(http.MethodGet, suffix, limited).Code)
	}
	assertVideoRelayFunds(t, integrationDB, withHistory, 5, 5, 0)
}
