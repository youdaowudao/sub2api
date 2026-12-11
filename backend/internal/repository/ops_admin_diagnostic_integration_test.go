//go:build integration

package repository

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

type diagnosticUserViewSettings struct {
	service.SettingRepository
	enabled bool
}

func (s *diagnosticUserViewSettings) GetMultiple(_ context.Context, _ []string) (map[string]string, error) {
	return map[string]string{service.SettingKeyAllowUserViewErrorRequests: fmt.Sprint(s.enabled)}, nil
}

// Uses the pre-existing HTTP entry points and SQL fixture; older code compiles
// but cannot return the administrator-only diagnosis (RED).
func TestAdminOpsErrorDetailIncludesStoredDiagnostic(t *testing.T) {
	ctx := context.Background()
	_, err := integrationDB.ExecContext(ctx, "ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS admin_diagnostic VARCHAR(256)")
	require.NoError(t, err)
	var id int64
	const owner = int64(741001)
	const message = "Service temporarily unavailable（服务暂时不可用，请稍后重试）"
	const body = `{"error":{"type":"api_error","message":"Service temporarily unavailable"}}`
	err = integrationDB.QueryRowContext(ctx, `INSERT INTO ops_error_logs
      (user_id,error_phase,error_type,error_owner,error_source,severity,status_code,error_message,error_body,created_at)
      VALUES ($1,'routing','api_error','platform','gateway','P1',503,$2,$3,NOW()) RETURNING id`, owner, message, body).Scan(&id)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM ops_error_logs WHERE id=$1", id)
	})

	repo := NewOpsRepository(integrationDB)
	ops := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	admin := adminhandler.NewOpsHandler(ops)
	settings := &diagnosticUserViewSettings{}
	usage := handler.NewUsageHandler(nil, nil, ops, service.NewSettingService(settings, nil), nil)
	r := gin.New()
	r.GET("/admin/ops/errors/:id", admin.GetErrorLogByID)
	r.GET("/admin/ops/request-errors/:id", admin.GetRequestError)
	r.GET("/admin/ops/upstream-errors/:id", admin.GetUpstreamError)
	user := r.Group("/usage", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: owner})
		c.Next()
	})
	user.GET("/errors", usage.ListErrors)
	user.GET("/errors/:id", usage.GetErrorDetail)
	r.GET("/other/errors/:id", func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: owner + 1})
		usage.GetErrorDetail(c)
	})
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	detailPath := fmt.Sprintf("/usage/errors/%d", id)
	require.Equal(t, http.StatusForbidden, get(detailPath).Code)
	require.Equal(t, http.StatusForbidden, get("/usage/errors").Code)
	settings.enabled = true
	oldDetail := get(detailPath)
	oldList := get("/usage/errors")
	require.Equal(t, http.StatusOK, oldDetail.Code)
	require.Equal(t, http.StatusOK, oldList.Code)
	require.Contains(t, oldDetail.Body.String(), message)

	const diag = `{"kind":"routing_selection","pool":9,"filtered":{"model_not_supported":7,"runtime_blocked":2}}`
	_, err = integrationDB.ExecContext(ctx, "UPDATE ops_error_logs SET admin_diagnostic=$1 WHERE id=$2", diag, id)
	require.NoError(t, err)
	for _, base := range []string{"/admin/ops/errors/", "/admin/ops/request-errors/", "/admin/ops/upstream-errors/"} {
		reply := get(fmt.Sprintf("%s%d", base, id))
		require.Equal(t, http.StatusOK, reply.Code)
		require.Equal(t, "routing_selection", gjson.Get(reply.Body.String(), "data.admin_diagnostic.kind").String())
		require.EqualValues(t, 9, gjson.Get(reply.Body.String(), "data.admin_diagnostic.pool").Int())
	}
	require.Equal(t, oldDetail.Body.String(), get(detailPath).Body.String())
	require.Equal(t, oldList.Body.String(), get("/usage/errors").Body.String())
	require.NotContains(t, get(detailPath).Body.String(), "admin_diagnostic")
	require.Equal(t, http.StatusNotFound, get(fmt.Sprintf("/other/errors/%d", id)).Code)
	settings.enabled = false
	require.Equal(t, http.StatusForbidden, get(detailPath).Code)
}

// The normal repository write paths must persist only bounded diagnostics.
func TestOpsAdminDiagnosticSingleAndBatchPersistence(t *testing.T) {
	ctx := context.Background()
	repo := NewOpsRepository(integrationDB)
	const raw = `{"kind":"stream_missing_terminal"}`
	const req = "ops-admin-diagnostic-fixture"
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM ops_error_logs WHERE request_id=$1", req)
	})
	newEntry := func(diagnostic string) *service.OpsInsertErrorLogInput {
		e := &service.OpsInsertErrorLogInput{RequestID: req, ErrorPhase: "upstream", ErrorType: "upstream_error", ErrorOwner: "provider", ErrorSource: "upstream_http", Severity: "P1", StatusCode: 502, ErrorMessage: "Upstream request failed", CreatedAt: time.Now()}
		f := reflect.ValueOf(e).Elem().FieldByName("AdminDiagnostic")
		require.True(t, f.IsValid(), "administrator diagnostic input field is required")
		f.SetString(diagnostic)
		return e
	}
	id, err := repo.InsertErrorLog(ctx, newEntry(raw))
	require.NoError(t, err)
	var stored string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT admin_diagnostic FROM ops_error_logs WHERE id=$1", id).Scan(&stored))
	require.JSONEq(t, raw, stored)
	n, err := repo.BatchInsertErrorLogs(ctx, []*service.OpsInsertErrorLogInput{newEntry(raw), newEntry("invalid")})
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
	var withValue, withoutValue int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FILTER (WHERE admin_diagnostic IS NOT NULL),count(*) FILTER (WHERE admin_diagnostic IS NULL) FROM ops_error_logs WHERE request_id=$1", req).Scan(&withValue, &withoutValue))
	require.Equal(t, 2, withValue)
	require.Equal(t, 1, withoutValue)
}
