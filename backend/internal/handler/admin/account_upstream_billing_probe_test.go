package admin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func setupUpstreamBillingProbeRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	handler := NewAccountHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	handler.SetUpstreamBillingProbeService(service.NewUpstreamBillingProbeService(nil, nil, nil))

	router := gin.New()
	router.GET("/admin/accounts/upstream-billing-probe/settings", handler.GetUpstreamBillingProbeSettings)
	router.POST("/admin/accounts/upstream-billing-probe/batch", handler.ProbeUpstreamBillingBatch)
	router.POST("/admin/accounts/upstream-billing-probe/group-preview", handler.PreviewUpstreamGroup)
	router.PUT("/admin/accounts/:id/upstream-billing-probe", handler.SetUpstreamBillingProbeEnabled)
	return router
}

func TestAccountHandlerUpstreamBillingGroupPreviewKeepsStoredCredentialsBound(t *testing.T) {
	router := setupUpstreamBillingProbeRouter()
	for _, body := range []string{
		`{"account_id":7,"base_url":"https://different.example"}`,
		`{"account_id":7,"proxy_id":8}`,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/admin/accounts/upstream-billing-probe/group-preview", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code)
	}
}

func TestAccountHandlerGetUpstreamBillingProbeSettingsReturnsDefaults(t *testing.T) {
	router := setupUpstreamBillingProbeRouter()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/admin/accounts/upstream-billing-probe/settings", nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Data service.UpstreamBillingProbeSettings `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Data.Enabled)
	require.Equal(t, 720, response.Data.IntervalMinutes)
	require.Equal(t, service.UpstreamBillingScheduleTwiceDaily, response.Data.ScheduleMode)
}

func TestAccountHandlerProbeUpstreamBillingBatchValidatesIDs(t *testing.T) {
	router := setupUpstreamBillingProbeRouter()

	for _, body := range []string{`{"account_ids":[]}`, `{"account_ids":[0]}`} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, "/admin/accounts/upstream-billing-probe/batch", bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusBadRequest, recorder.Code)
	}
}

func TestAccountHandlerSetUpstreamBillingProbeEnabledRejectsInvalidID(t *testing.T) {
	router := setupUpstreamBillingProbeRouter()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/admin/accounts/not-an-id/upstream-billing-probe", bytes.NewBufferString(`{"enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

func TestAccountHandlerSetUpstreamBillingProbeEnabledRequiresValue(t *testing.T) {
	router := setupUpstreamBillingProbeRouter()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/admin/accounts/1/upstream-billing-probe", bytes.NewBufferString(`{}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

type newAPIGroupHandlerRepo struct {
	service.AccountRepository
	account *service.Account
	writes  int
}

func (r *newAPIGroupHandlerRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	if r.account.ID != id {
		return nil, service.ErrAccountNotFound
	}
	return r.account, nil
}
func (r *newAPIGroupHandlerRepo) UpdateUpstreamNewAPIGroup(_ context.Context, _ *service.Account, group string) error {
	r.writes++
	r.account.Extra[service.UpstreamBillingNewAPIGroupExtraKey] = group
	return nil
}
func (r *newAPIGroupHandlerRepo) UpdateExtra(_ context.Context, _ int64, updates map[string]any) error {
	for key, value := range updates {
		r.account.Extra[key] = value
	}
	return nil
}
func TestAccountHandlerNewAPIGroupJSONContractAndScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := &newAPIGroupHandlerRepo{account: &service.Account{ID: 7, Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, GroupIDs: []int64{9}, Credentials: map[string]any{"api_key": "synthetic", "base_url": "https://relay.example/v1"}, Extra: map[string]any{}}}
	handler := NewAccountHandler(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	handler.SetUpstreamBillingProbeService(service.NewUpstreamBillingProbeService(repo, nil, nil))
	router := gin.New()
	router.PUT("/accounts/:id", handler.SetUpstreamBillingProbeEnabled)
	router.PUT("/restricted/:id", func(c *gin.Context) {
		ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{AccountFullAccess: true, Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AccountTypes: []string{service.AccountTypeAPIKey}, GroupIDs: []int64{8}}}}})
		c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	}, handler.SetUpstreamBillingProbeEnabled)
	put := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("synthetic")))
	update := fmt.Sprintf(`{"newapi_group_update":{"group":"fixed","expected_group":"","expected_base_url":"https://relay.example/v1","expected_api_key_sha256":"%s"}}`, hash)
	for _, bad := range []string{`{"newapi_group_update":{}}`, `{"enabled":true,"newapi_group_update":{}`, `{"newapi_group_update":{"group":1}}`, `{"enabled":true,` + update[1:]} {
		require.Equal(t, http.StatusBadRequest, put("/accounts/7", bad).Code)
	}
	require.Equal(t, http.StatusNotFound, put("/restricted/7", update).Code)
	require.Zero(t, repo.writes)
	rec := put("/accounts/7", update)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"upstream_newapi_group":"fixed"`)
	require.Contains(t, rec.Body.String(), `"changed":true`)
	require.Equal(t, 1, repo.writes)
	rec = put("/accounts/7", update)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"changed":false`)
	require.Equal(t, 1, repo.writes)
	rec = put("/accounts/7", `{"enabled":false}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"enabled":false`)
	require.Equal(t, "fixed", repo.account.Extra[service.UpstreamBillingNewAPIGroupExtraKey])
}

func TestAccountHandlerNewAPIGroupCreateAndBatchForwarding(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := newStubAdminService()
	handler := NewAccountHandler(stub, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.POST("/accounts", handler.Create)
	router.POST("/accounts/batch", handler.BatchCreate)
	post := func(path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}
	prefix := `{"name":"fixture","platform":"anthropic","type":"apikey","credentials":{"api_key":"synthetic"},`
	for _, invalid := range []string{`null`, `true`, `"auto"`, `""`} {
		rec := post("/accounts", prefix+`"upstream_newapi_group":`+invalid+`}`)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	require.Empty(t, stub.createdAccounts)
	rec := post("/accounts", prefix+`"upstream_newapi_group":"fixed"}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.createdAccounts, 1)
	require.Equal(t, "fixed", *stub.createdAccounts[0].UpstreamNewAPIGroup)
	require.True(t, stub.createdAccounts[0].OrdinaryVideoForm)
	require.Nil(t, stub.createdAccounts[0].ProbeEnabled)
	rec = post("/accounts/batch", `{"accounts":[`+prefix+`"upstream_newapi_group":"fixed","upstream_billing_probe_enabled":false},`+prefix+`"upstream_billing_group_sync_enabled":true}]}`)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.createdAccounts, 3)
	require.Equal(t, "fixed", *stub.createdAccounts[1].UpstreamNewAPIGroup)
	require.False(t, *stub.createdAccounts[1].ProbeEnabled)
	require.Nil(t, stub.createdAccounts[2].UpstreamNewAPIGroup)
	require.Nil(t, stub.createdAccounts[2].GroupSyncEnabled)
	// Older Go callers serialize the exported request without the optional group.
	// An absent field must stay absent; explicit raw JSON null remains invalid above.
	oldBody, err := json.Marshal(CreateAccountRequest{Name: "legacy", Platform: service.PlatformAnthropic, Type: service.AccountTypeAPIKey, Credentials: map[string]any{"api_key": "synthetic"}})
	require.NoError(t, err)
	require.NotContains(t, string(oldBody), `"upstream_newapi_group"`)
	rec = post("/accounts", string(oldBody))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.createdAccounts, 4)
	require.Nil(t, stub.createdAccounts[3].UpstreamNewAPIGroup)
}
