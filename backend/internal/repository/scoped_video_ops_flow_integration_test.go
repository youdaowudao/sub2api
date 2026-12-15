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

	operator := mustCreateUser(t, client, &service.User{Email: "scoped-video-ops-" + uuid.NewString() + "@example.invalid", Role: service.RoleAdmin})
	t.Cleanup(func() { cleanupScopedVideoOperator(t, operator.ID) })
	settings := service.NewSettingService(NewSettingRepository(client), nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	_, err = settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{AdminUserID: operator.ID, Language: "en", Phrase: service.AdminComplianceAckPhraseEN})
	require.NoError(t, err)
	permissions := []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write", "groups.pricing.read", "groups.pricing.write", "accounts.video_cost.preview", "video_tasks.read", "video_tasks.charge_check", "accounts.create", "accounts.credentials", "accounts.network", "accounts.status", "accounts.schedule", "groups.list.read", "groups.models.read", "groups.models.write"}
	key, item, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "video-ops-fixture", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: permissions, GroupIDs: []int64{fixture.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}}, operator.ID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	customer := newVideoRelayAuditRouter(t, integrationDB, repo, provider)
	relay := service.NewVideoRelayService(repo, customer.gateway, nil)
	plaza := service.ProvideModelPlazaService(nil, groups, nil, nil, nil, customer.gateway)
	gh := admin.NewGroupHandlerWithVideo(adminService, nil, nil, cfg, plaza)
	router := gin.New()
	audit := service.NewAuditLogService(NewAuditLogRepository(integrationDB), settings)
	audit.Start()
	t.Cleanup(audit.Stop)
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil), settings, audit)
	routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{ModelPlaza: handler.NewModelPlazaHandler(plaza, nil, settings), Admin: &handler.AdminHandlers{Account: ah, Group: gh, VideoTask: admin.NewVideoTaskHandler(repo, relay, cfg)}}, auth, middleware.NewAuditLogMiddleware(audit), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), settings, middleware.NewPanelRateLimiter(testRedis(t), settings))
	standard := false
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/admin"+path, strings.NewReader(body))
		req.Header.Set("x-api-key", key)
		if standard {
			req.Header.Set("X-Admin-Account-Contract", "standard")
		}
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.NotContains(t, w.Body.String(), "fixture-private-upstream")
		require.NotContains(t, w.Body.String(), "pricing.example.com")
		return w
	}
	call := func(method, path, body string) map[string]json.RawMessage {
		return scopedConfigData(t, request(method, path, body))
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
	// Finish the old granular audit checks before issuing any new management calls.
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

	t.Run("existing key conversion and revocation", func(t *testing.T) {
		router = gin.New()
		auth = middleware.NewAdminAuthMiddleware(nil, service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil), settings, nil)
		routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{ModelPlaza: handler.NewModelPlazaHandler(plaza, nil, settings), Admin: &handler.AdminHandlers{Account: ah, Group: gh, VideoTask: admin.NewVideoTaskHandler(repo, relay, cfg)}}, auth, middleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() }), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), settings, middleware.NewPanelRateLimiter(testRedis(t), settings))
		scope := adminaccess.Rule{Permissions: []string{"groups.full"}, GroupIDs: []int64{fixture.GroupID}}
		update := func(policy adminaccess.Policy) {
			input := item.ScopedAdminKeyInput
			input.Policy = policy
			input.ClientExpectedUpdatedAt = &item.UpdatedAt
			item, err = settings.UpdateScopedAdminKey(ctx, item.ID, input)
			require.NoError(t, err)
			persisted, err := NewScopedAdminKeyRepository(integrationDB).GetScopedAdminKey(ctx, item.ID)
			require.NoError(t, err)
			require.Equal(t, policy, persisted.Policy)
			item = persisted
		}
		// Read the database timestamp first, as the edit page would.
		item, err = NewScopedAdminKeyRepository(integrationDB).GetScopedAdminKey(ctx, item.ID)
		require.NoError(t, err)
		update(adminaccess.Policy{Rules: []adminaccess.Rule{scope}, GlobalPermissions: []string{"video.full"}})
		main := fmt.Sprintf("/video-models?group_id=%d", fixture.GroupID)
		read := func() map[string]json.RawMessage {
			var selected map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(call("GET", main, "")["selected"], &selected))
			return selected
		}
		standard = true
		call("GET", groupPath+"?video_view=official", "")
		call("GET", groupPath+"?video_view=sale", "")
		patch := func(field, body string) map[string]json.RawMessage {
			version := read()["updated_at"]
			return call("PATCH", groupPath, fmt.Sprintf(`{"expected_updated_at":%s,"%s":%s}`, version, field, body))
		}
		saved := patch("video_presentation_patch", `{"notes":{"video-public":"updated"},"official_comparisons":{"video-public":{"720p/5/10/false/per_item/":{"amount":2,"discount":5}}}}`)
		require.Contains(t, string(saved["video_presentation"]), "updated")
		require.JSONEq(t, string(saved["video_presentation"]), string(read()["presentation"]))
		patch("video_sale_patch", `{"action":"pause","model":"video-public"}`)
		require.Contains(t, string(call("GET", groupPath+"?video_view=sale", "")["video_models"]), "paused")
		require.Contains(t, string(read()["presentation"]), "paused")
		patch("video_sale_patch", `{"action":"resume","model":"video-public"}`)
		require.NotContains(t, string(read()["presentation"]), `"paused":true`)
		patch("model_pricing_patch", `{"create_only":true,"upsert":[{"platform":"openai","models":["future-video"],"billing_mode":"video","video_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":10,"unit":"per_item","price":2,"has_reference_video":false}]}]}`)
		patch("video_presentation_patch", `{"notes":{"future-video":"new"}}`)
		require.Contains(t, string(read()["presentation"]), "future-video")
		call("PUT", groupPath, `{"model_allowlist":{"enabled":true,"models":["video-public","future-video"]}}`)
		patch("video_sale_patch", `{"action":"delist","model":"future-video"}`)
		require.NotContains(t, string(read()["presentation"]), "future-video")
		require.NotContains(t, string(call("GET", groupPath, "")["model_allowlist"]), "future-video")
		require.NotEmpty(t, call("GET", "/video-tasks?page=1", "")["items"])
		standard = false
		update(adminaccess.Policy{GlobalPermissions: []string{"video.full"}})
		require.NotEmpty(t, read()["updated_at"])
		source := func() service.VideoSettingsSource {
			var sources []service.VideoSettingsSource
			require.NoError(t, json.Unmarshal(call("GET", fmt.Sprintf("/video-models/repair-accounts?group_id=%d", fixture.GroupID), "")["accounts"], &sources))
			for _, a := range sources {
				if a.AccountID == id {
					return a
				}
			}
			t.Fatal("missing video account")
			return service.VideoSettingsSource{}
		}
		original := source()
		spec := fmt.Sprintf(`{"group_id":%d,"target":"override","base_model":"base","expected_revision":%q,"spec":{"resolutions":["720p"],"default_seconds":10}}`, fixture.GroupID, original.ExpectedRevision)
		call("PATCH", path+"/video-settings", spec)
		fresh := source()
		require.NotEqual(t, original.ExpectedRevision, fresh.ExpectedRevision)
		require.EqualValues(t, 10, fresh.Overrides["base"]["default_seconds"])
		require.Equal(t, 409, request("PATCH", path+"/video-settings", spec).Code)
		require.Contains(t, string(call("GET", path, "")["credentials"]), "cost_rules")
		require.Equal(t, 403, request("GET", "/accounts", "").Code)
		require.GreaterOrEqual(t, request("PATCH", groupPath, `{"image_price_1k":9}`).Code, 400)
		require.GreaterOrEqual(t, request("PUT", path, `{"name":"blocked"}`).Code, 400)
		update(adminaccess.Policy{Rules: []adminaccess.Rule{scope}})
		require.NotEmpty(t, read()["updated_at"])
		call("PUT", groupPath, `{"allow_image_generation":true,"allow_batch_image_generation":true}`)
		require.JSONEq(t, "false", string(call("GET", groupPath, "")["allow_batch_image_generation"]))
		require.GreaterOrEqual(t, request("PUT", groupPath, fmt.Sprintf(`{"fallback_group_id":%d,"allow_image_generation":false}`, fixture.GroupID+1)).Code, 400)
		require.JSONEq(t, "true", string(call("GET", groupPath, "")["allow_image_generation"]))
		call("PUT", path, `{"extra":{"base_rpm":45}}`)
		require.Contains(t, string(call("GET", path, "")["extra"]), `"base_rpm":45`)
		other := mustCreateGroup(t, client, &service.Group{Name: "other-" + uuid.NewString(), Platform: service.PlatformOpenAI})
		t.Cleanup(func() {
			_, e := integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", id, other.ID)
			require.NoError(t, e)
			_, e = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", other.ID)
			require.NoError(t, e)
		})
		batch := fmt.Sprintf(`{"account_ids":[%d]}`, id)
		require.JSONEq(t, "1", string(call("POST", "/accounts/batch-clear-error", batch)["success"]))
		// The fixture is an API-key account: reaches the ordinary non-OAuth business error, never an external refresh.
		require.JSONEq(t, "1", string(call("POST", "/accounts/batch-refresh", batch)["failed"]))
		extra := mustCreateAccount(t, client, &service.Account{Name: "batch-" + uuid.NewString(), Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI, Status: service.StatusActive})
		t.Cleanup(func() {
			for _, q := range []string{"DELETE FROM account_groups WHERE account_id=$1", "DELETE FROM scheduler_outbox WHERE account_id=$1", "DELETE FROM accounts WHERE id=$1"} {
				_, e := integrationDB.ExecContext(ctx, q, extra.ID)
				require.NoError(t, e)
			}
		})
		mustBindAccountToGroup(t, client, extra.ID, fixture.GroupID, 2)
		legacy := adminaccess.Rule{GroupIDs: []int64{other.ID + 1000000}, AccountTypes: []string{"apikey"}, Permissions: []string{"accounts.full"}}
		update(adminaccess.Policy{Rules: []adminaccess.Rule{scope, legacy}, GlobalPermissions: []string{"video.full"}})
		standard = true
		require.Contains(t, string(call("GET", path, "")["credentials"]), "cost_rules")
		call("POST", "/accounts/video-pricing-preview", fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default"}`, id))
		update(adminaccess.Policy{Rules: []adminaccess.Rule{scope, legacy}})
		call("POST", "/accounts/video-pricing-preview", fmt.Sprintf(`{"account_id":%d,"models":["base"],"conversion_factor":"1","upstream_group":"default"}`, id))
		// The account was authorized when the first request began, then acquired a second binding.
		actor := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: item.Policy})
		locked := adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(actor))
		require.NoError(t, service.StandardAccountAccess(locked, &service.Account{ID: id, GroupIDs: []int64{fixture.GroupID}, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey}))
		mustBindAccountToGroup(t, client, id, other.ID, 1)
		writer := adminService.(interface {
			RunGroupAccountWrite(context.Context, int64, func(context.Context) error) error
		})
		entered := false
		require.ErrorIs(t, writer.RunGroupAccountWrite(locked, id, func(context.Context) error { entered = true; return nil }), service.ErrAccountNotFound)
		require.False(t, entered)
		require.ErrorIs(t, adminService.RevertAccountProxyFallback(locked, id), service.ErrAccountNotFound)
		standard = false
		mixedBatch := fmt.Sprintf(`{"account_ids":[%d,%d]}`, extra.ID, id)
		for _, action := range []string{"batch-delete", "batch-refresh", "batch-clear-error"} {
			require.GreaterOrEqual(t, request("POST", "/accounts/"+action, mixedBatch).Code, 400)
		}
		require.NotEmpty(t, call("GET", fmt.Sprintf("/accounts/%d", extra.ID), "")["id"])
		call("POST", "/accounts/batch-delete", fmt.Sprintf(`{"account_ids":[%d]}`, extra.ID))
		require.Equal(t, 404, request("GET", fmt.Sprintf("/accounts/%d", extra.ID), "").Code)
		standard = true
		_, err = adminService.StartAccountScheduleTimer(locked, id, 1)
		require.ErrorIs(t, err, service.ErrAccountNotFound)
		require.GreaterOrEqual(t, request("POST", path+"/schedulable", `{"schedulable":false}`).Code, 400)
		var enabled bool
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT schedulable AND schedule_resume_at IS NULL FROM accounts WHERE id=$1", id).Scan(&enabled))
		require.True(t, enabled)
		require.GreaterOrEqual(t, request("PUT", path, `{"extra":{"base_rpm":99}}`).Code, 400)
		require.GreaterOrEqual(t, request("DELETE", path, "").Code, 400)
		require.GreaterOrEqual(t, request("PUT", groupPath, fmt.Sprintf(`{"model_routing":{"test":[%d]}}`, id+10000000)).Code, 400)
		call("PUT", path, `{"group_ids":[]}`)
		var remaining, rpm int64
		require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT ag.group_id,(a.extra->>'base_rpm')::bigint FROM accounts a JOIN account_groups ag ON ag.account_id=a.id WHERE a.id=$1`, id).Scan(&remaining, &rpm))
		require.Equal(t, other.ID, remaining)
		require.EqualValues(t, 45, rpm)
		require.Equal(t, 404, request("GET", path, "").Code)
		update(adminaccess.Policy{})
		require.Equal(t, 403, request("GET", main, "").Code)
		require.Equal(t, 403, request("GET", groupPath, "").Code)
	})
}

func TestGroupAccountCascadeUsesLockedTargetsAndCommittedSnapshots(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	cache := &schedulerCacheRecorder{}
	accounts := newAccountRepositoryWithSQL(client, integrationDB, cache)
	groups := NewAdminGroupRepository(client, integrationDB)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	adminService := service.NewAdminService(cfg, nil, groups, accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	writer := adminService.(interface {
		PrepareStandardBatchDelete(context.Context, []int64) (context.Context, error)
		RunGroupAccountWrite(context.Context, int64, func(context.Context) error) error
	})
	group := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	other := mustCreateGroup(t, client, &service.Group{Name: uuid.NewString(), Platform: service.PlatformOpenAI})
	proxy := mustCreateProxy(t, client, &service.Proxy{Name: uuid.NewString()})
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id IN ($1,$2)", group.ID, other.ID)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "DELETE FROM proxies WHERE id=$1", proxy.ID)
		require.NoError(t, err)
	})
	create := func(a *service.Account) *service.Account {
		a.Name, a.Platform = uuid.NewString(), service.PlatformOpenAI
		a = mustCreateAccount(t, client, a)
		t.Cleanup(func() {
			// Bulk updates identify the affected fixtures in payload, not account_id.
			for _, q := range []string{
				"DELETE FROM account_groups WHERE account_id=$1",
				"DELETE FROM scheduler_outbox WHERE account_id=$1 OR payload->'account_ids' @> jsonb_build_array($1::bigint)",
				"DELETE FROM accounts WHERE id=$1",
			} {
				_, err := integrationDB.ExecContext(ctx, q, a.ID)
				require.NoError(t, err)
			}
		})
		mustBindAccountToGroup(t, client, a.ID, group.ID, 1)
		return a
	}
	parent := create(&service.Account{})
	actor := adminaccess.WithPrincipal(ctx, &adminaccess.Principal{KeyID: "fixture", Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{group.ID}, Permissions: []string{"groups.full"}}}}})
	scoped := adminaccess.WithGroupAccountContract(adminaccess.WithAccountDomain(actor))
	ids := []int64{parent.ID}
	empty, err := writer.PrepareStandardBatchDelete(scoped, ids)
	require.NoError(t, err)
	shadow := create(&service.Account{ParentAccountID: &parent.ID, QuotaDimension: "spark"})
	prepared, err := writer.PrepareStandardBatchDelete(scoped, ids)
	require.NoError(t, err)
	mustBindAccountToGroup(t, client, shadow.ID, other.ID, 1)
	require.NoError(t, client.Account.UpdateOneID(parent.ID).SetProxyFallbackOriginID(proxy.ID).Exec(ctx))
	for _, preflight := range []context.Context{empty, prepared} {
		require.ErrorIs(t, adminService.DeleteAccount(preflight, parent.ID), service.ErrAccountNotFound)
	}
	require.ErrorIs(t, adminService.RevertAccountProxyFallback(scoped, parent.ID), service.ErrAccountNotFound)
	_, err = adminService.BulkUpdateAccounts(scoped, &service.BulkUpdateAccountsInput{AccountIDs: ids, ProxyID: &proxy.ID})
	require.Error(t, err)
	// Migration 175 also writes the shadow, even for edits without a proxy.
	const billing = "openai_long_context_billing_enabled"
	change := func(enabled bool) map[string]any { return map[string]any{billing: enabled} }
	_, err = adminService.UpdateAccount(scoped, parent.ID, &service.UpdateAccountInput{Extra: change(true)})
	require.ErrorIs(t, err, service.ErrAccountNotFound)
	_, err = adminService.BulkUpdateAccounts(scoped, &service.BulkUpdateAccountsInput{AccountIDs: ids, Extra: change(true)})
	require.ErrorIs(t, err, service.ErrAccountNotFound)
	require.ErrorIs(t, adminService.UpdateAccountExtra(scoped, parent.ID, change(true)), service.ErrAccountNotFound)
	for _, id := range []int64{parent.ID, shadow.ID} {
		current, err := client.Account.Get(ctx, id)
		require.NoError(t, err)
		require.Nil(t, current.ProxyID)
		require.Equal(t, false, current.Extra[billing])
	}
	require.Empty(t, cache.setAccounts)
	// No propagation on an unchanged value; the ordinary group edit still works.
	require.NoError(t, adminService.UpdateAccountExtra(scoped, parent.ID, change(false)))
	cache.setAccounts = nil
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", shadow.ID, other.ID)
	require.NoError(t, err)
	require.NoError(t, writer.RunGroupAccountWrite(scoped, parent.ID, func(context.Context) error { return nil }))
	rollback := fmt.Errorf("rollback fixture")
	require.ErrorIs(t, writer.RunGroupAccountWrite(scoped, parent.ID, func(txctx context.Context) error {
		if err := accounts.SetSchedulable(txctx, parent.ID, false); err != nil {
			return err
		}
		if err := accounts.Delete(txctx, shadow.ID); err != nil {
			return err
		}
		return rollback
	}), rollback)
	require.Empty(t, cache.setAccounts)
	require.Empty(t, cache.deleteIDs)

	// Reverting the parent only enqueues an outbox event. The linked proxy
	// edit refreshes exactly the shadow, with the committed proxy.
	require.NoError(t, adminService.RevertAccountProxyFallback(scoped, parent.ID))
	require.Len(t, cache.setAccounts, 1)
	require.Equal(t, shadow.ID, cache.setAccounts[0].ID)
	require.Equal(t, &proxy.ID, cache.setAccounts[0].ProxyID)
	clear := int64(0)
	_, err = adminService.BulkUpdateAccounts(scoped, &service.BulkUpdateAccountsInput{AccountIDs: ids, ProxyID: &clear})
	require.NoError(t, err)
	require.Len(t, cache.setAccounts, 2)
	require.Equal(t, shadow.ID, cache.setAccounts[1].ID)
	require.Nil(t, cache.setAccounts[1].ProxyID)
	// The writer must acquire the shadow lock *before* the statement that
	// checks group membership. A statement waiting for a lock retains its
	// initial snapshot even when the other transaction commits a new binding.
	for _, tc := range []struct {
		name  string
		write func(context.Context) error
	}{
		{"edit", func(ctx context.Context) error {
			_, err := adminService.UpdateAccount(ctx, parent.ID, &service.UpdateAccountInput{Extra: change(true)})
			return err
		}},
		{"bulk", func(ctx context.Context) error {
			_, err := adminService.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: ids, Extra: change(true)})
			return err
		}},
		{"extra", func(ctx context.Context) error { return adminService.UpdateAccountExtra(ctx, parent.ID, change(true)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raceCtx, cancel := context.WithTimeout(scoped, 15*time.Second)
			defer cancel()
			tx, err := integrationDB.BeginTx(raceCtx, nil)
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			var blocker int
			require.NoError(t, tx.QueryRowContext(raceCtx, "SELECT pg_backend_pid() FROM accounts WHERE id=$1 FOR UPDATE", shadow.ID).Scan(&blocker))
			done := make(chan error, 1)
			go func() { done <- tc.write(raceCtx) }()
			require.Eventually(t, func() bool {
				var waiting bool
				e := integrationDB.QueryRowContext(raceCtx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, blocker).Scan(&waiting)
				return e == nil && waiting
			}, 5*time.Second, 10*time.Millisecond)
			_, err = tx.ExecContext(raceCtx, "INSERT INTO account_groups (account_id,group_id,priority,created_at) VALUES ($1,$2,1,NOW())", shadow.ID, other.ID)
			require.NoError(t, err)
			require.NoError(t, tx.Commit())
			require.ErrorIs(t, <-done, service.ErrAccountNotFound)
			for _, id := range []int64{parent.ID, shadow.ID} {
				current, err := client.Account.Get(ctx, id)
				require.NoError(t, err)
				require.Equal(t, false, current.Extra[billing])
			}
			_, err = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", shadow.ID, other.ID)
			require.NoError(t, err)
		})
	}
	require.Len(t, cache.setAccounts, 2)
	_, err = adminService.UpdateAccount(scoped, parent.ID, &service.UpdateAccountInput{Extra: change(true)})
	require.NoError(t, err)
	for _, id := range []int64{parent.ID, shadow.ID} {
		current, err := client.Account.Get(ctx, id)
		require.NoError(t, err)
		require.Equal(t, true, current.Extra[billing])
	}
	require.Len(t, cache.setAccounts, 3)
	require.NoError(t, adminService.DeleteAccount(prepared, parent.ID))
	require.ElementsMatch(t, []int64{parent.ID, shadow.ID}, cache.deleteIDs)
	require.Len(t, cache.setAccounts, 3)
}
