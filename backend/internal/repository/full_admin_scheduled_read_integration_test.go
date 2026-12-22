//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFullAdminKeyScheduledReads(t *testing.T) {
	ctx := context.Background()
	a, accounts := scheduledWhitelistFixture(t)
	plans := NewScheduledTestPlanRepository(integrationDB)
	results := NewScheduledTestResultRepository(integrationDB)
	svc := service.NewScheduledTestService(plans, results, accounts)
	h := adminhandler.NewScheduledTestHandler(svc)
	now := time.Now().Add(time.Hour)
	single, err := plans.Create(ctx, &service.ScheduledTestPlan{AccountID: a.ID, ModelID: "gemini-good", CronExpression: "*/30 * * * *", Enabled: true, MaxResults: 5, NextRunAt: &now})
	require.NoError(t, err)
	periodic, err := plans.(service.ScheduledWhitelistRepo).CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistPeriodic, now))
	require.NoError(t, err)
	manual, err := plans.(service.ScheduledWhitelistRepo).CreateWhitelistPlan(ctx, scheduledWhitelistDue(a.ID, service.ScheduledTestWhitelistManual, now))
	require.NoError(t, err)
	for _, p := range []*service.ScheduledTestPlan{single, periodic, manual} {
		_, err = results.Create(ctx, &service.ScheduledTestResult{PlanID: p.ID, Status: "success", StartedAt: time.Now(), FinishedAt: time.Now()})
		require.NoError(t, err)
	}
	base := fmt.Sprintf("/accounts/%d", a.ID)
	routers := make(map[string]*gin.Engine)
	for _, identity := range []string{"global", "custom-full", "restricted"} {
		t.Run(identity, func(t *testing.T) {
			r := gin.New()
			routers[identity] = r
			r.Use(func(c *gin.Context) {
				c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 9})
				c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
				reqCtx := service.WithSingleScheduledPlans(c.Request.Context())
				if identity != "global" {
					reqCtx = adminaccess.WithPrincipal(reqCtx, &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: identity == "custom-full"}})
				}
				c.Request = c.Request.WithContext(reqCtx)
				c.Next()
			})
			r.GET("/accounts/:id/scheduled-test-plans", h.ListByAccount)
			r.GET("/scheduled-test-plans/:id/results", h.ListResults)
			r.GET("/accounts/:id/whitelist-test-run", h.GetManualWhitelistRun)
			r.POST("/accounts/:id/whitelist-test-run", h.StartManualWhitelistRun)
			r.POST("/accounts/:id/whitelist-test-run/cancel", h.CancelManualWhitelistRun)
			call := func(method, path string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				return w
			}
			w := call(http.MethodGet, base+"/scheduled-test-plans")
			require.Equal(t, http.StatusOK, w.Code)
			var list []service.ScheduledTestPlan
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
			ids := make([]int64, 0, len(list))
			for _, p := range list {
				ids = append(ids, p.ID)
			}
			want := []int64{single.ID, periodic.ID}
			if identity == "restricted" {
				want = []int64{single.ID}
			}
			require.ElementsMatch(t, want, ids)
			for _, p := range []*service.ScheduledTestPlan{single, periodic, manual} {
				w := call(http.MethodGet, fmt.Sprintf("/scheduled-test-plans/%d/results", p.ID))
				require.Equal(t, http.StatusOK, w.Code)
				var history []service.ScheduledTestResult
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &history))
				if p.ID == manual.ID || identity == "restricted" && p.ID == periodic.ID {
					require.Empty(t, history)
				} else {
					require.Len(t, history, 1)
					require.Equal(t, p.ID, history[0].PlanID)
				}
			}
			w = call(http.MethodGet, base+"/whitelist-test-run")
			if identity == "restricted" {
				require.Equal(t, http.StatusForbidden, w.Code)
			} else {
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var view service.ManualWhitelistRunView
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
				require.NotNil(t, view.Plan)
				require.Equal(t, manual.ID, view.Plan.ID)
			}
			require.Equal(t, http.StatusForbidden, call(http.MethodPost, base+"/whitelist-test-run").Code)
			require.Equal(t, http.StatusForbidden, call(http.MethodPost, base+"/whitelist-test-run/cancel").Code)
		})
	}

	// A finished manual round reads its result from the history repository. The
	// generic history endpoint must still exclude it, even for a full admin key.
	batch, err := json.Marshal(service.WhitelistBatchState{RunID: "completed-fixture", StartedAt: now, Models: []service.WhitelistModelResult{{Model: "gemini-good", Status: "success"}}})
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE scheduled_test_results SET batch_details=$2::jsonb WHERE plan_id=$1`, manual.ID, string(batch))
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE scheduled_test_plans SET enabled=false,batch_state=NULL,last_run_at=NOW(),next_run_at=NULL WHERE id=$1`, manual.ID)
	require.NoError(t, err)
	for _, identity := range []string{"global", "custom-full"} {
		t.Run(identity+"/completed", func(t *testing.T) {
			r := routers[identity]
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base+"/whitelist-test-run", nil))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var view service.ManualWhitelistRunView
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &view))
			require.NotNil(t, view.Result)
			require.Equal(t, manual.ID, view.Result.PlanID)
			require.NotNil(t, view.Result.Batch)
			require.Equal(t, "completed-fixture", view.Result.Batch.RunID)
			require.Len(t, view.Result.Batch.Models, 1)
			require.Equal(t, "gemini-good", view.Result.Batch.Models[0].Model)
			w = httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/scheduled-test-plans/%d/results", manual.ID), nil))
			require.Equal(t, http.StatusOK, w.Code)
			var history []service.ScheduledTestResult
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &history))
			require.Empty(t, history)
		})
	}
}
