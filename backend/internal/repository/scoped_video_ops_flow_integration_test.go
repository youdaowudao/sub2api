//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

// No real external or paid requests: all public price, video and log responses
// come from the existing HTTPUpstream seam; management/customer routes and PG
// are real. Both real submitted terminal tasks must select the created account.
type scopedOpsProvider struct {
	service.HTTPUpstream
	preview, posts, logs, ratios int
}

func (f *scopedOpsProvider) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	var payload string
	switch {
	case req.URL.Path == "/api/pricing" && req.Method == http.MethodGet:
		f.preview++
		if req.Header.Get("Authorization") != "" {
			return nil, fmt.Errorf("public fixture unexpectedly authenticated")
		}
		payload = `{"success":true,"group_ratio":{"default":1},"data":[{"model_name":"base","billing_mode":"per_request","quota_type":1,"model_price":0.8,"enable_groups":["default"]}]}`
	case req.URL.Path == "/v1/videos" && req.Method == http.MethodPost:
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if !strings.Contains(string(body), "base") {
			return nil, fmt.Errorf("wrong fixture model")
		}
		f.posts++
		if strings.Contains(string(body), "actual failure") {
			payload = fmt.Sprintf(`{"id":"scoped-op-%d","status":"failed","error":{"message":"content review failed"}}`, f.posts)
		} else {
			payload = fmt.Sprintf(`{"id":"scoped-op-%d","status":"completed","delivery_status":"ready"}`, f.posts)
		}
	case req.URL.Path == "/api/log/token" && req.Method == http.MethodGet:
		f.logs++
		rows := make([]string, 0, f.posts)
		for i := 1; i <= f.posts; i++ {
			rows = append(rows, fmt.Sprintf(`{"type":2,"quota":%d,"model_name":"base","other":{"task_id":"scoped-op-%d","request_path":"/v1/videos"}}`, i, i))
		}
		payload = `{"success":true,"data":[` + strings.Join(rows, ",") + `]}`
	case req.URL.Path == "/api/status" && req.Method == http.MethodGet:
		f.ratios++
		payload = `{"success":true,"data":{"quota_per_unit":1,"quota_display_type":"USD"}}`
	default:
		return nil, fmt.Errorf("unexpected fixture path %s", req.URL.Path)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(payload))}, nil
}

// These tests use real committed rows because the gateway and management
// transactions read through independent connections. Remove only their own
// fixtures so later repository suites can start with their normal empty users
// and usage totals.
func cleanupScopedVideoFixture(t *testing.T, task service.VideoRelayTask, extraAccountIDs ...int64) {
	t.Helper()
	exec := func(query string, id int64) {
		if _, err := integrationDB.ExecContext(context.Background(), query, id); err != nil {
			t.Errorf("scoped video fixture cleanup: %v", err)
		}
	}
	exec("DELETE FROM video_relay_tasks WHERE user_id=$1", task.UserID)
	exec("DELETE FROM usage_logs WHERE user_id=$1", task.UserID)
	exec("DELETE FROM usage_billing_dedup WHERE api_key_id=$1", task.APIKeyID)
	exec("DELETE FROM api_keys WHERE id=$1", task.APIKeyID)
	exec("DELETE FROM users WHERE id=$1", task.UserID)
	for _, id := range append([]int64{task.AccountID}, extraAccountIDs...) {
		if id <= 0 {
			continue
		}
		exec("DELETE FROM account_groups WHERE account_id=$1", id)
		exec("DELETE FROM scheduler_outbox WHERE account_id=$1", id)
		exec("DELETE FROM accounts WHERE id=$1", id)
	}
	exec("DELETE FROM groups WHERE id=$1", task.GroupID)
}

func cleanupScopedVideoOperator(t *testing.T, id int64) {
	t.Helper()
	for _, query := range []string{
		"DELETE FROM scoped_admin_api_keys WHERE created_by=$1",
		"DELETE FROM audit_logs WHERE actor_user_id=$1",
		"DELETE FROM users WHERE id=$1",
	} {
		_, err := integrationDB.ExecContext(context.Background(), query, id)
		if err != nil {
			t.Errorf("scoped video operator cleanup: %v", err)
		}
	}
}

func TestScopedVideoOpsFullLifecycle(t *testing.T) {
	ctx := context.Background()
	fixture := newVideoRelayTask(t, 10, 0)
	var id int64
	t.Cleanup(func() { cleanupScopedVideoFixture(t, fixture, id) })
	client := testEntClient(t)
	groups := NewAdminGroupRepository(client, integrationDB)
	accounts := NewAdminAccountRepository(client, integrationDB, nil)
	// Existing authorized balance-billed group/customer test key; preparing group
	// prerequisites is deliberately not an additional administrator operation.
	group, err := groups.GetByID(ctx, fixture.GroupID)
	require.NoError(t, err)
	group.AllowImageGeneration = true
	group.RateMultiplier = 1
	group.VideoRateIndependent = true
	group.VideoRateMultiplier = 1
	require.NoError(t, groups.Update(ctx, group))
	cfg := &config.Config{RunMode: config.RunModeStandard}
	provider := &scopedOpsProvider{}
	price := service.NewAccountTestService(nil, nil, nil, nil, nil, provider, cfg, nil)
	adminService := service.NewAdminService(cfg, nil, groups, accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ah := admin.ProvideAccountHandler(cfg, adminService, nil, nil, nil, nil, nil, nil, nil, price, nil, nil, nil, nil, nil, nil)
	gh := admin.NewGroupHandlerWithConfig(adminService, nil, nil, cfg)
	operator := mustCreateUser(t, client, &service.User{Email: "scoped-video-ops-" + uuid.NewString() + "@example.invalid", Role: service.RoleAdmin})
	t.Cleanup(func() { cleanupScopedVideoOperator(t, operator.ID) })
	settings := service.NewSettingService(NewSettingRepository(client), nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	_, err = settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{AdminUserID: operator.ID, Language: "en", Phrase: service.AdminComplianceAckPhraseEN})
	require.NoError(t, err)
	permissions := []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write", "groups.pricing.read", "groups.pricing.write", "accounts.video_cost.preview", "video_tasks.read", "video_tasks.charge_check", "accounts.create", "accounts.credentials", "accounts.network", "accounts.status", "accounts.schedule", "groups.list.read", "groups.models.read", "groups.models.write"}
	key, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "video-ops-fixture", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: permissions, GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}}, operator.ID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	customer := newVideoRelayAuditRouter(t, integrationDB, repo, provider)
	relay := service.NewVideoRelayService(repo, customer.gateway, nil)
	router := gin.New()
	audit := service.NewAuditLogService(NewAuditLogRepository(integrationDB), settings)
	audit.Start()
	t.Cleanup(audit.Stop)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil), settings, audit)
	routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: ah, Group: gh, VideoTask: admin.NewVideoTaskHandler(repo, relay, cfg)}}, auth, middleware.NewAuditLogMiddleware(audit), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), settings, middleware.NewPanelRateLimiter(testRedis(t), settings))
	call := func(method, path, body string) map[string]json.RawMessage {
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("x-api-key", key)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.NotContains(t, w.Body.String(), "fixture-private-upstream")
		require.NotContains(t, w.Body.String(), "pricing.example.com")
		return scopedConfigData(t, w)
	}
	created := call("POST", "/accounts", fmt.Sprintf(`{"name":"scoped-video-created","platform":"openai","type":"apikey","credentials":{"api_key":"fixture-private-upstream","base_url":"https://pricing.example.com"},"group_ids":[%d],"concurrency":1,"priority":1,"schedulable":false,"model_mapping_patch":{"upsert":{"video-public":"base"},"order":["video-public"]},"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":5,"max_seconds":10,"default_seconds":5,"allowed_seconds":[5,10]}}}`, fixture.GroupID))
	require.NoError(t, json.Unmarshal(created["id"], &id))
	require.Positive(t, id)
	path := fmt.Sprintf("/accounts/%d", id)
	paused := call("GET", path, "")
	require.JSONEq(t, "false", string(paused["schedulable"]))
	require.JSONEq(t, "1", string(paused["concurrency"]))
	preview := call("POST", "/accounts/video-pricing-preview", fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default"}`, id))
	var suggestions []service.VideoPricingPreviewRow
	require.NoError(t, json.Unmarshal(preview["rows"], &suggestions))
	require.Len(t, suggestions, 1)
	require.NotEmpty(t, suggestions[0].CostRules)
	cost, err := json.Marshal(suggestions[0].CostRules)
	require.NoError(t, err)
	call("PUT", path, fmt.Sprintf(`{"video_settings_patch":{"overrides":{"upsert":{"base":{"cost_rules":%s}}}}}`, cost))
	groupPath := fmt.Sprintf("/groups/%d", fixture.GroupID)
	call("PATCH", groupPath, `{"model_pricing_patch":{"upsert":[{"platform":"openai","models":["video-public"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":1,"has_reference_video":false}]}]}}`)
	call("PUT", groupPath, `{"model_allowlist":{"enabled":true,"models":["video-public"]}}`)
	detail := call("GET", path, "")
	var creds map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(detail["credentials"], &creds))
	require.Contains(t, string(creds["openai_videos"]), `"cost_rules"`)
	groupDetail := call("GET", groupPath, "")
	require.Contains(t, string(groupDetail["model_pricing"]), `"video_rules"`)
	require.Contains(t, string(groupDetail["model_allowlist"]), `"video-public"`)
	call("POST", path+"/schedulable", `{"schedulable":true}`)
	require.JSONEq(t, "true", string(call("GET", path, "")["schedulable"]))
	// A fresh customer fixture sees the saved account/group via the existing key auth path.
	customer = newVideoRelayAuditRouter(t, integrationDB, repo, provider)
	customerKey, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, fixture.APIKeyID)
	require.NoError(t, err)
	for i, prompt := range []string{"actual success", "actual failure"} {
		accepted := videoRelayAuditRequest(customer, customerKey.Key, "POST", "/v1/videos", fmt.Sprintf(`{"model":"video-public","prompt":%q,"seconds":5,"resolution":"720p"}`, prompt))
		taskID := inlineAcceptedID(t, accepted)
		customer.sendAccepted(t, accepted)
		stored, err := repo.Get(ctx, taskID, fixture.UserID, fixture.APIKeyID)
		require.NoError(t, err)
		require.Equal(t, id, stored.AccountID)
		require.Equal(t, fixture.GroupID, stored.GroupID)
		require.Equal(t, "base", stored.UpstreamModel)
		require.NotNil(t, stored.SentAt)
		wantStatus := service.VideoRelayStatusCompleted
		if i == 0 {
			require.Equal(t, service.VideoRelayCharged, stored.BillingState)
			assertVideoRelayFunds(t, integrationDB, *stored, 9, 0, 1)
		} else {
			wantStatus = service.VideoRelayStatusFailed
			require.Equal(t, service.VideoRelayRefunded, stored.BillingState)
			require.Equal(t, service.VideoRelayUpstreamFailed, stored.FailureReason)
			assertVideoRelayFunds(t, integrationDB, *stored, 9, 0, 0)
		}
		lookup := videoRelayAuditRequest(customer, customerKey.Key, "GET", "/v1/videos/"+taskID, "")
		require.Equal(t, 200, lookup.Code, lookup.Body.String())
		var customerStatus struct{ ID, Status string }
		require.NoError(t, json.Unmarshal(lookup.Body.Bytes(), &customerStatus))
		require.Equal(t, taskID, customerStatus.ID)
		require.Equal(t, wantStatus, customerStatus.Status)
		taskPath := "/video-tasks?task_id=" + taskID
		var rows []service.ScopedVideoTaskRow
		require.NoError(t, json.Unmarshal(call("GET", taskPath, "")["items"], &rows))
		require.Len(t, rows, 1)
		require.Equal(t, id, rows[0].AccountID)
		require.Equal(t, fixture.GroupID, rows[0].GroupID)
		require.Equal(t, "base", rows[0].UpstreamModel)
		require.Equal(t, wantStatus, rows[0].GenerationStatus)
		require.Equal(t, stored.BillingState, rows[0].BillingState)
		require.Equal(t, 1.0, rows[0].HoldAmount)
		require.NotNil(t, rows[0].SettledAt)
		require.NotNil(t, rows[0].SentAt)
		require.Nil(t, rows[0].StorageState, "storage not enabled in this fixture")
		require.NotNil(t, rows[0].UpstreamCost)
		require.InDelta(t, 0.8, *rows[0].UpstreamCost, 1e-9)
		if i == 0 {
			require.Equal(t, 1.0, rows[0].ChargedAmount)
		} else {
			require.Equal(t, 1.0, rows[0].RefundedAmount)
		}
		before := chargeCheckBusinessJSON(t, taskID)
		check := call("POST", "/video-tasks/"+taskID+"/check-upstream-charge", "")
		require.JSONEq(t, `"confirmed"`, string(check["outcome"]))
		require.NoError(t, json.Unmarshal(call("GET", taskPath, "")["items"], &rows))
		require.NotNil(t, rows[0].UpstreamChargeCheck)
		require.Equal(t, fmt.Sprint(i+1), rows[0].UpstreamChargeCheck.Quota)
		require.Equal(t, fmt.Sprint(i+1), rows[0].UpstreamChargeCheck.Amount)
		require.JSONEq(t, before, chargeCheckBusinessJSON(t, taskID))
	}
	require.Equal(t, 1, provider.preview)
	require.Equal(t, 2, provider.posts)
	require.Equal(t, 2, provider.logs)
	require.Equal(t, 2, provider.ratios)
	audit.Stop()
	var audited int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE actor_user_id=$1 AND action='admin.api_key.request' AND status_code=200`, operator.ID).Scan(&audited))
	require.Equal(t, 16, audited, "one successful audit record per management call")
	for action, count := range map[string]int{"preview": 1, "read": 4, "check": 2} {
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE actor_user_id=$1 AND extra->'configuration_changes'->'video_operation'->>'action'=$2`, operator.ID, action).Scan(&audited))
		require.Equal(t, count, audited, action)
	}
	var createdAudit string
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT extra::text FROM audit_logs WHERE actor_user_id=$1 AND method='POST' AND path='/api/v1/admin/accounts'`, operator.ID).Scan(&createdAudit))
	require.NotContains(t, createdAudit, "fixture-private-upstream")
	require.NotContains(t, createdAudit, "pricing.example.com")
	var first struct {
		Changes service.ScopedConfigAudit `json:"configuration_changes"`
	}
	require.NoError(t, json.Unmarshal([]byte(createdAudit), &first))
	require.Len(t, first.Changes.Changes, 1)
	require.Equal(t, id, first.Changes.Changes[0].ID)
	var pausedAudited bool
	for _, field := range first.Changes.Changes[0].Fields {
		if field.Field == "schedulable" {
			require.Nil(t, field.Before)
			require.NotNil(t, field.After)
			require.NotNil(t, field.After.Bool)
			require.False(t, *field.After.Bool)
			pausedAudited = true
		}
	}
	require.True(t, pausedAudited)
}
