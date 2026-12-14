//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestScopedVideoTaskReadAndChargeChecks(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	for _, grant := range []string{"granular", "full", "mixed"} {
		for _, billing := range []string{service.VideoRelayCharged, service.VideoRelayRefunded} {
			t.Run(grant+"/"+billing, func(t *testing.T) {
				requestID := "private-" + uuid.NewString()
				task := newChargeCheckRefund(t, "https://fixture.test/"+uuid.NewString(), requestID)
				t.Cleanup(func() { cleanupScopedVideoFixture(t, *task) })
				require.NoError(t, accounts.BindGroups(ctx, task.AccountID, []int64{task.GroupID}))
				status, reason := service.VideoRelayStatusCompleted, ""
				if billing == service.VideoRelayRefunded {
					status, reason = service.VideoRelayStatusFailed, service.VideoRelayUpstreamFailed
				}
				// A synthetic terminal row isolates the newly eligible states. The existing
				// real submit/storage integration tests independently exercise settlement.
				_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET billing_state=$2,status=$3,failure_reason=$4,charged_amount=CASE WHEN $2='charged' THEN hold_amount/2 ELSE NULL END,error_message='PRIVATE_FAILURE_SENTINEL' WHERE task_id=$1`, task.TaskID, billing, status, reason)
				require.NoError(t, err)
				principal := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{GroupIDs: []int64{task.GroupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}, Permissions: []string{"video_tasks.read", "video_tasks.charge_check"}}}}}
				scoped := adminaccess.WithPrincipal(ctx, principal)
				if grant != "granular" {
					if grant == "full" {
						principal.Policy.Rules[0].Permissions = []string{"accounts.full"}
					} else {
						principal.Policy.Rules = append(principal.Policy.Rules, adminaccess.Rule{Permissions: []string{"accounts.full"}, GroupIDs: []int64{task.GroupID + 999999}, AccountTypes: []string{"apikey"}})
					}
					scoped = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(scoped))
				}
				base := NewVideoRelayRepository(integrationDB)
				repo := base.(*videoRelayRepository)
				row, err := repo.GetScopedVideoTask(scoped, task.TaskID, false)
				require.NoError(t, err)
				require.Equal(t, task.AccountID, row.AccountID)
				require.Equal(t, task.GroupID, row.GroupID)
				if billing == service.VideoRelayCharged {
					require.InDelta(t, row.HoldAmount/2, row.ChargedAmount, 1e-8)
					require.InDelta(t, row.HoldAmount/2, row.RefundedAmount, 1e-8)
				} else {
					require.Zero(t, row.ChargedAmount)
					require.Equal(t, row.HoldAmount, row.RefundedAmount)
				}
				require.True(t, row.ChargeIdentifierAvailable)
				require.NotNil(t, row.SentAt)
				require.False(t, row.Risk)
				encoded, err := json.Marshal(row)
				require.NoError(t, err)
				for _, sentinel := range []string{requestID, "PRIVATE_FAILURE_SENTINEL", `"user_id"`, `"user_email"`, `"api_key_id"`} {
					require.NotContains(t, string(encoded), sentinel)
				}
				_, err = base.GetAdminChargeCheck(ctx, task.TaskID)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound, "full-admin original eligibility unchanged")
				transport := &chargeCheckIntegrationHTTP{log: fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":2,"request_id":%q,"model_name":%q,"other":{"task_id":"diagnostic","request_path":"/v1/videos"}}]}`, requestID, task.UpstreamModel), ratio: `{"success":true,"data":{"quota_per_unit":1,"quota_display_type":"USD"}}`}
				relay := service.NewVideoRelayService(base, newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{upstream: transport}), nil)
				before := chargeCheckBusinessJSON(t, task.TaskID)
				result, err := relay.CheckUpstreamCharge(scoped, task.TaskID)
				require.NoError(t, err)
				require.Equal(t, "confirmed", result.Outcome)
				require.False(t, result.Risk)
				require.Equal(t, "2", result.UpstreamChargeCheck.Quota)
				require.Equal(t, 1, transport.logCalls)
				require.Equal(t, 1, transport.ratioCalls)
				require.JSONEq(t, before, chargeCheckBusinessJSON(t, task.TaskID))
				row, err = repo.GetScopedVideoTask(scoped, task.TaskID, false)
				require.NoError(t, err)
				require.Equal(t, "2", row.UpstreamChargeCheck.Quota)
				principal.Policy.GlobalPermissions = []string{"video.full"}
				_, err = repo.GetAdminChargeCheck(scoped, task.TaskID)
				require.NoError(t, err)
				listed, total, err := repo.ListAdmin(scoped, service.VideoRelayAdminFilter{TaskID: task.TaskID}, 0, 1)
				require.NoError(t, err)
				require.EqualValues(t, 1, total)
				require.Len(t, listed, 1)
				require.NotNil(t, listed[0].UpstreamChargeCheck)
				require.Equal(t, "2", listed[0].UpstreamChargeCheck.Quota)
				principal.Policy.GlobalPermissions = nil
				other := mustCreateGroup(t, client, &service.Group{Name: "scoped-other-" + uuid.NewString(), Platform: "openai"})
				t.Cleanup(func() {
					_, err := integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1 AND group_id=$2", task.AccountID, other.ID)
					require.NoError(t, err)
					_, err = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", other.ID)
					require.NoError(t, err)
				})
				require.NoError(t, accounts.BindGroups(ctx, task.AccountID, []int64{task.GroupID, other.ID}))
				originalRule := principal.Policy.Rules[0]
				// Membership in another authorized group must not grant the task's original group.
				principal.Policy.Rules[0].GroupIDs = []int64{other.ID}
				_, err = repo.GetScopedVideoTask(scoped, task.TaskID, false)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				_, err = relay.CheckUpstreamCharge(scoped, task.TaskID)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				require.Equal(t, 1, transport.logCalls)
				// Nor may two rules separately supply the group and account type.
				wrongType := originalRule
				wrongType.AccountTypes = []string{"oauth"}
				otherGroup := originalRule
				otherGroup.GroupIDs = []int64{other.ID}
				principal.Policy.Rules = []adminaccess.Rule{wrongType, otherGroup}
				_, err = repo.GetScopedVideoTask(scoped, task.TaskID, false)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				_, err = relay.CheckUpstreamCharge(scoped, task.TaskID)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				require.Equal(t, 1, transport.logCalls)
				principal.Policy.Rules = []adminaccess.Rule{originalRule}
				var evidenceBefore, evidenceAfter string
				require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT upstream_charge_check::text FROM video_relay_tasks WHERE task_id=$1", task.TaskID).Scan(&evidenceBefore))
				// Lose the original group between the authorized route read and Save.
				changing := &chargeCheckIntegrationRepo{VideoRelayRepository: base, beforeSave: func() {
					require.NoError(t, accounts.BindGroups(ctx, task.AccountID, []int64{other.ID}))
				}}
				cas := service.NewVideoRelayService(changing, newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{upstream: transport}), nil)
				_, err = cas.CheckUpstreamCharge(scoped, task.TaskID)
				require.ErrorIs(t, err, service.ErrVideoRelayChargeChanged)
				require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT upstream_charge_check::text FROM video_relay_tasks WHERE task_id=$1", task.TaskID).Scan(&evidenceAfter))
				require.JSONEq(t, evidenceBefore, evidenceAfter)
				require.Equal(t, 2, transport.logCalls)
				_, err = repo.GetScopedVideoTask(scoped, task.TaskID, false)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				_, err = relay.CheckUpstreamCharge(scoped, task.TaskID)
				require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
				require.Equal(t, 2, transport.logCalls)
			})
		}
	}
}

func TestScopedVideoTaskRoutesAndAudit(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	task := newChargeCheckRefund(t, "https://fixture.test/"+uuid.NewString(), "fixture-private-request")
	t.Cleanup(func() { cleanupScopedVideoFixture(t, *task) })
	accounts := NewAccountRepository(client, integrationDB, nil)
	require.NoError(t, accounts.BindGroups(ctx, task.AccountID, []int64{task.GroupID}))
	operator := mustCreateUser(t, client, &service.User{Email: "video-operator-" + uuid.NewString() + "@example.invalid", Role: service.RoleAdmin})
	t.Cleanup(func() { cleanupScopedVideoOperator(t, operator.ID) })
	settings := service.NewSettingService(NewSettingRepository(client), nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	_, err := settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{AdminUserID: operator.ID, Language: "en", Phrase: service.AdminComplianceAckPhraseEN})
	require.NoError(t, err)
	issue := func(permissions []string, groupID int64) string {
		raw, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "video-operator-fixture", Enabled: true, Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: permissions, GroupIDs: []int64{groupID}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}}, operator.ID)
		require.NoError(t, err)
		return raw
	}
	read := issue([]string{"video_tasks.read"}, task.GroupID)
	check := issue([]string{"video_tasks.charge_check"}, task.GroupID)
	denied := issue([]string{"video_tasks.read", "video_tasks.charge_check"}, task.GroupID+999999)
	transport := &chargeCheckIntegrationHTTP{log: fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":0,"request_id":"fixture-private-request","model_name":%q,"other":{"task_id":"fixture-id","request_path":"/v1/videos"}}]}`, task.UpstreamModel)}
	base := NewVideoRelayRepository(integrationDB)
	relay := service.NewVideoRelayService(base, newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{upstream: transport}), nil)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	audit := service.NewAuditLogService(NewAuditLogRepository(integrationDB), settings)
	audit.Start()
	t.Cleanup(audit.Stop)
	r := gin.New()
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil), settings, audit)
	routes.RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{VideoTask: admin.NewVideoTaskHandler(base, relay, cfg)}}, auth, middleware.NewAuditLogMiddleware(audit), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), settings, middleware.NewPanelRateLimiter(testRedis(t), settings))
	root := "/api/v1/admin/video-tasks"
	query := root + "?task_id=" + task.TaskID
	action := root + "/" + task.TaskID + "/check-upstream-charge"
	call := func(method, path, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("x-api-key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, 403, call("POST", action, read).Code)
	require.Equal(t, 403, call("GET", query, check).Code)
	require.Equal(t, 404, call("GET", query, denied).Code)
	require.Equal(t, 404, call("POST", action, denied).Code)
	require.Equal(t, 400, call("GET", root, read).Code)
	require.Zero(t, transport.logCalls)
	detail := call("GET", query, read)
	require.Equal(t, 200, detail.Code, detail.Body.String())
	require.NotContains(t, detail.Body.String(), "fixture-private-request")
	require.NotContains(t, detail.Body.String(), `"user_email"`)
	checked := call("POST", action, check)
	require.Equal(t, 200, checked.Code, checked.Body.String())
	require.Contains(t, checked.Body.String(), `"outcome":"confirmed"`)
	require.Equal(t, 1, transport.logCalls)
	require.Zero(t, transport.ratioCalls)
	detail = call("GET", query, read)
	require.Equal(t, 200, detail.Code, detail.Body.String())
	require.Contains(t, detail.Body.String(), `"quota":"0"`)
	require.Equal(t, 1, transport.logCalls)
	full := issue([]string{"accounts.full"}, task.GroupID)
	fullOutside := issue([]string{"accounts.full"}, task.GroupID+999999)
	standard := func(path, key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("x-api-key", key)
		req.Header.Set("X-Admin-Account-Contract", "standard")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	list := standard(root, full)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"total":1`)
	for _, hidden := range []string{"user_id", "user_email", "api_key_id", "private-request"} {
		require.NotContains(t, list.Body.String(), hidden)
	}
	require.Equal(t, 403, call("GET", root, full).Code, "standard contract remains explicit")
	require.Equal(t, 200, standard(query, read).Code, "old exact read accepts the existing caller header")
	require.Equal(t, 200, standard(query, full).Code)
	require.Equal(t, 404, standard(query, fullOutside).Code)
	list = standard(root, fullOutside)
	require.Equal(t, 200, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), `"total":0`)
	require.Equal(t, 400, standard(root+"?status=queued", full).Code)
	require.Equal(t, 400, standard(root+"?user_id=1", full).Code)
	require.Equal(t, 1, transport.logCalls, "listing never triggers upstream verification")
	beforeBusiness := chargeCheckBusinessJSON(t, task.TaskID)
	post := httptest.NewRequest("POST", action, nil)
	post.Header.Set("x-api-key", full)
	post.Header.Set("X-Admin-Account-Contract", "standard")
	postResult := httptest.NewRecorder()
	r.ServeHTTP(postResult, post)
	require.Equal(t, 200, postResult.Code, postResult.Body.String())
	require.Equal(t, beforeBusiness, chargeCheckBusinessJSON(t, task.TaskID), "manual verification must not change customer funds or task state")
	audit.Stop()
	var ops int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE actor_user_id=$1 AND extra->'configuration_changes'->'video_operation'->>'action' IN ('read','check')`, operator.ID).Scan(&ops))
	require.Equal(t, 6, ops, "original three operations plus two standard exact reads and one explicit check")
}
