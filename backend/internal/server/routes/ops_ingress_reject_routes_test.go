package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestIngressRejectAdminRoutesRequireAdminAuthentication(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{Ops: adminhandler.NewOpsHandler(nil)}}
	adminAuth := servermiddleware.AdminAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			servermiddleware.AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authorization required")
			return
		}
		servermiddleware.AbortWithError(c, http.StatusForbidden, "FORBIDDEN", "Admin access required")
	})
	auditLog := servermiddleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() })
	stepUp := servermiddleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() })
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, adminAuth, auditLog, stepUp, nil, nil)

	for _, path := range []string{
		"/api/v1/admin/ops/ingress-rejections",
		"/api/v1/admin/ops/ingress-rejections/health",
		"/api/v1/admin/ops/error-records?timezone=UTC&recovery_state=high_risk",
		"/api/v1/admin/ops/error-records/2/members?timezone=UTC",
		"/api/v1/admin/ops/errors/1",
		"/api/v1/admin/ops/request-errors/1",
		"/api/v1/admin/ops/upstream-errors/1",
	} {
		for _, tc := range []struct {
			name       string
			auth       string
			wantStatus int
		}{
			{name: "unauthenticated", wantStatus: http.StatusUnauthorized},
			{name: "non-admin", auth: "Bearer user-token", wantStatus: http.StatusForbidden},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				request := httptest.NewRequest(http.MethodGet, path, nil)
				if tc.auth != "" {
					request.Header.Set("Authorization", tc.auth)
				}
				router.ServeHTTP(recorder, request)
				require.Equal(t, tc.wantStatus, recorder.Code)
			})
		}
	}
}

type errorRecoveryRouteRepo struct {
	service.OpsRepository
	listCalls, memberCalls, recoveryCalls int
}

func (r *errorRecoveryRouteRepo) ListErrorRecords(_ context.Context, f *service.OpsErrorRecordsFilter) (*service.OpsErrorRecordsList, error) {
	r.listCalls++
	result := &service.OpsErrorRecordsList{Total: 1, Items: []*service.OpsErrorRecord{{RepresentativeID: 2, RecoveryCandidateID: 2}}}
	if f.RecoveryState != "" {
		result.Recovery = map[int64]*service.OpsErrorRecovery{2: {State: f.RecoveryState}}
	}
	return result, nil
}
func (r *errorRecoveryRouteRepo) ListErrorRecordMembers(_ context.Context, _ *service.OpsErrorRecordsFilter, _ int64) (*service.OpsErrorRecordsList, error) {
	r.memberCalls++
	return &service.OpsErrorRecordsList{Total: 1, Items: []*service.OpsErrorRecord{{RepresentativeID: 2, RecoveryCandidateID: 2}}}, nil
}
func (r *errorRecoveryRouteRepo) LoadErrorRecordRecovery(_ context.Context, _ []int64, _, _ time.Time) (map[int64]*service.OpsErrorRecovery, error) {
	r.recoveryCalls++
	return map[int64]*service.OpsErrorRecovery{2: {State: "high_risk"}}, nil
}
func TestErrorRecoveryRegisteredRoutesSingleRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &errorRecoveryRouteRepo{}
	svc := service.NewOpsService(repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	handlers := &handler.Handlers{Admin: &handler.AdminHandlers{Ops: adminhandler.NewOpsHandler(svc)}}
	router := gin.New()
	authCalls := 0
	auth := servermiddleware.AdminAuthMiddleware(func(c *gin.Context) { authCalls++; c.Next() })
	RegisterAdminRoutes(router.Group("/api/v1"), handlers, auth, servermiddleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), servermiddleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	for _, tc := range []struct {
		path                     string
		lists, members, recovery int
	}{
		{"/error-records?timezone=UTC", 1, 0, 1},
		{"/error-records?timezone=UTC&recovery_state=high_risk", 1, 0, 0},
		{"/error-records/2/members?timezone=UTC", 0, 1, 0},
	} {
		authCalls = 0
		repo.listCalls = 0
		repo.memberCalls = 0
		repo.recoveryCalls = 0
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/ops"+tc.path, nil))
		require.Equal(t, 200, w.Code, w.Body.String())
		require.Equal(t, 1, authCalls)
		require.Equal(t, tc.lists, repo.listCalls)
		require.Equal(t, tc.members, repo.memberCalls)
		require.Equal(t, tc.recovery, repo.recoveryCalls)
	}
}
