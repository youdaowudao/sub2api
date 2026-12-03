package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func scheduledWhitelistRequest(method, auth, body string, principal *adminaccess.Principal) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, "/admin/accounts/12/whitelist-test-run", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "id", Value: "12"}}
	if auth != "" {
		c.Set("auth_method", auth)
	}
	if principal != nil {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
	}
	return c, w
}

func TestManualWhitelistEndpointsRequireAuthenticatedAdministratorJWT(t *testing.T) {
	// No service is configured: rejected identities must never reach storage.
	h := NewScheduledTestHandler(nil)
	for _, identity := range []struct {
		name, method string
		principal    *adminaccess.Principal
	}{
		{"no authentication", "", nil},
		{"customer key", "api_key", nil},
		{"legacy management key", service.AuditAuthMethodAdminAPIKey, nil},
		{"full management key", service.AuditAuthMethodAdminAPIKey, &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}},
		{"restricted management key", service.AuditAuthMethodAdminAPIKey, &adminaccess.Principal{}},
		{"restricted principal remains restricted", service.AuditAuthMethodJWT, &adminaccess.Principal{}},
	} {
		t.Run(identity.name, func(t *testing.T) {
			for _, endpoint := range []gin.HandlerFunc{h.StartManualWhitelistRun, h.GetManualWhitelistRun, h.CancelManualWhitelistRun} {
				c, rec := scheduledWhitelistRequest(http.MethodPost, identity.method, `{"run_id":"fixture-run"}`, identity.principal)
				endpoint(c)
				require.Equal(t, http.StatusForbidden, rec.Code)
			}
		})
	}
}

func TestWhitelistPeriodicCreateDeniedToManagementKeys(t *testing.T) {
	h := NewScheduledTestHandler(service.NewScheduledTestService(nil, nil, nil))
	for _, auth := range []string{"", service.AuditAuthMethodAdminAPIKey} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, auth, `{"account_id":12,"plan_kind":"whitelist_periodic","cron_expression":"*/30 * * * *"}`, nil)
		h.Create(c)
		require.Equal(t, http.StatusForbidden, rec.Code)
	}
}

type scheduledLegacyHandlerStore struct {
	service.ScheduledTestPlanRepository
	got, created, updated *service.ScheduledTestPlan
	updates               int
}

func (r *scheduledLegacyHandlerStore) GetByID(_ context.Context, _ int64) (*service.ScheduledTestPlan, error) {
	copy := *r.got
	return &copy, nil
}
func (r *scheduledLegacyHandlerStore) Create(_ context.Context, p *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	r.created = p
	return p, nil
}
func (r *scheduledLegacyHandlerStore) Update(_ context.Context, p *service.ScheduledTestPlan) (*service.ScheduledTestPlan, error) {
	r.updates++
	r.updated = p
	return p, nil
}

func TestScheduledPlanKindCannotBeChangedAndLegacyRequestStillWorks(t *testing.T) {
	r := &scheduledLegacyHandlerStore{got: &service.ScheduledTestPlan{ID: 12, AccountID: 13, Kind: service.ScheduledTestSingle, ModelID: "old-model", CronExpression: "17 11 * * 2", MaxResults: 42, Enabled: true, AutoRecover: true}}
	h := NewScheduledTestHandler(service.NewScheduledTestService(r, nil, nil))
	for _, auth := range []string{service.AuditAuthMethodJWT, service.AuditAuthMethodAdminAPIKey} {
		c, rec := scheduledWhitelistRequest(http.MethodPut, auth, `{"plan_kind":"whitelist_periodic"}`, nil)
		h.Update(c)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Zero(t, r.updates)
	}
	c, rec := scheduledWhitelistRequest(http.MethodPut, service.AuditAuthMethodAdminAPIKey, `{"enabled":false}`, nil)
	h.Update(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, r.updates)
	require.Equal(t, "17 11 * * 2", r.updated.CronExpression, "custom cron stays when toggling enabled")
	require.Equal(t, "old-model", r.updated.ModelID)
	require.True(t, r.updated.AutoRecover)
	require.False(t, r.updated.Enabled)
	require.Equal(t, 42, r.updated.MaxResults)
	c, rec = scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodAdminAPIKey, `{"account_id":13,"model_id":"old-model","cron_expression":"17 11 * * 2","auto_recover":true}`, nil)
	h.Create(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, service.ScheduledTestSingle, r.created.Kind)
	require.True(t, r.created.AutoRecover)
	require.NotNil(t, r.created.NextRunAt)
}

func TestWhitelistPeriodicUpdateRejectsSingleModelFields(t *testing.T) {
	r := &scheduledLegacyHandlerStore{got: &service.ScheduledTestPlan{ID: 12, AccountID: 13, Kind: service.ScheduledTestWhitelistPeriodic, CronExpression: "*/30 * * * *", Enabled: true}}
	h := NewScheduledTestHandler(service.NewScheduledTestService(r, nil, nil))
	for _, body := range []string{`{"model_id":"other"}`, `{"auto_recover":true}`, `{"max_results":2}`, `{"plan_kind":"single"}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPut, service.AuditAuthMethodJWT, body, nil)
		h.Update(c)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Zero(t, r.updates)
	}
}
