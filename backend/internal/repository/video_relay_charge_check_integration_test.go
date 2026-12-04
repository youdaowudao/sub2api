//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func newChargeCheckRefund(t *testing.T, site, requestID string) *service.VideoRelayTask {
	t.Helper()
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 5)
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Concurrency = 1
	const fixtureBearer = "charge-check-fixture"
	account.Credentials = map[string]any{"base_url": site, "api_key": fixtureBearer}
	require.NoError(t, accounts.Update(ctx, account))
	task.SiteFingerprint = fixtureVideoRelayFingerprint(site + "/v1/videos")
	task.CredentialFingerprint = fixtureVideoRelayFingerprint(fixtureBearer)
	task.RouteFingerprint = fixtureVideoRelayFingerprint(task.SiteFingerprint, task.CredentialFingerprint)
	repo := NewVideoRelayRepository(integrationDB)
	require.NoError(t, repo.Reserve(ctx, &task))
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	sent, err = repo.RecordSubmission(ctx, sent, requestID, "")
	require.NoError(t, err)
	finished, _, err := repo.Settle(ctx, sent, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamRejected})
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, finished.BillingState)
	assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
	return finished
}

func chargeCheckEvidence(requestID, taskID, quota string) *service.VideoRelayChargeEvidence {
	now := time.Now().UTC()
	return &service.VideoRelayChargeEvidence{
		CheckedAt: now, RequestID: requestID, TaskID: taskID, Quota: quota, Match: "request_id",
		Model: "fixture-model-480p", PathKind: "standard", QuotaPerUnit: "1", DisplayType: "USD", RatioCheckedAt: &now,
	}
}

func chargeCheckBusinessJSON(t *testing.T, taskID string) string {
	t.Helper()
	var raw string
	require.NoError(t, integrationDB.QueryRowContext(context.Background(), `SELECT (to_jsonb(t)-'upstream_charge_check')::text FROM video_relay_tasks t WHERE task_id=$1`, taskID).Scan(&raw))
	return raw
}

func TestVideoRelayChargeCheckRepositoryProjectionAndCAS(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	task := newChargeCheckRefund(t, "https://fixture.test/"+uuid.NewString(), "request-cas")
	before := chargeCheckBusinessJSON(t, task.TaskID)
	snapshot, err := repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	require.Nil(t, snapshot.Evidence)
	require.Empty(t, snapshot.EvidenceJSON)
	list := func(risk, simple bool, offset, limit int) ([]service.VideoRelayAdminRow, int64) {
		t.Helper()
		rows, total, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID, RiskOnly: risk, HideChargeCheck: simple}, offset, limit)
		require.NoError(t, err)
		return rows, total
	}
	rows, total := list(true, false, 0, 1)
	require.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	require.True(t, rows[0].Risk)
	zero := chargeCheckEvidence("request-cas", "observed-cas", "0")
	saved, conflict, err := repo.SaveAdminChargeCheck(ctx, snapshot, zero)
	require.NoError(t, err)
	require.False(t, conflict)
	require.Equal(t, "0", saved.Quota)
	rows, total = list(true, false, 0, 1)
	require.Empty(t, rows)
	require.Zero(t, total)
	rows, total = list(true, false, 1, 1)
	require.Empty(t, rows)
	require.Zero(t, total, "count uses the same risk predicate")
	rows, total = list(false, false, 0, 1)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, total)
	require.False(t, rows[0].Risk)
	require.Equal(t, "0", rows[0].UpstreamChargeCheck.Quota)
	rows, total = list(true, true, 0, 1)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, total)
	require.True(t, rows[0].Risk)
	require.Nil(t, rows[0].UpstreamChargeCheck)
	require.JSONEq(t, before, chargeCheckBusinessJSON(t, task.TaskID))
	_, _, err = repo.SaveAdminChargeCheck(ctx, snapshot, chargeCheckEvidence("request-cas", "observed-cas", "42"))
	require.ErrorIs(t, err, service.ErrVideoRelayChargeChanged)

	snapshot, err = repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	reloaded, err := NewVideoRelayRepository(videoRelayIndependentDB(t)).GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	require.Equal(t, snapshot.Evidence, reloaded.Evidence)
	positive := chargeCheckEvidence("request-cas", "observed-cas", "9223372036854775807")
	saved, conflict, err = repo.SaveAdminChargeCheck(ctx, snapshot, positive)
	require.NoError(t, err)
	require.False(t, conflict)
	require.Equal(t, "9223372036854775807", saved.Summary().Amount)
	rows, total = list(true, false, 0, 1)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, total)
	require.True(t, rows[0].Risk)
	require.Equal(t, "9223372036854775807", rows[0].UpstreamChargeCheck.Quota)
	encoded, err := json.Marshal(rows[0])
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"amount":"9223372036854775807"`)
	require.NotContains(t, string(encoded), "observed-cas")
	require.NotContains(t, string(encoded), "request-cas")
	require.JSONEq(t, before, chargeCheckBusinessJSON(t, task.TaskID))

	// Two simultaneous writers with the exact same original evidence: only
	// one can save. Neither touches the ordinary task's timestamps or funds.
	left, err := repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	other := NewVideoRelayRepository(videoRelayIndependentDB(t))
	right, err := other.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, candidate := range []*service.VideoRelayChargeSnapshot{left, right} {
		writer := []service.VideoRelayRepository{repo, other}[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := writer.SaveAdminChargeCheck(ctx, candidate, chargeCheckEvidence("request-cas", "observed-cas", fmt.Sprint(i+7)))
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var successes, stale int
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, service.ErrVideoRelayChargeChanged) {
			stale++
		} else {
			require.NoError(t, err)
		}
	}
	require.Equal(t, 1, successes)
	require.Equal(t, 1, stale)
	require.JSONEq(t, before, chargeCheckBusinessJSON(t, task.TaskID))

	// A later persisted number contradicts the observation, so both page and
	// count restore unknown risk, but the old evidence stays stored.
	snapshot, err = repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	_, _, err = repo.SaveAdminChargeCheck(ctx, snapshot, zero)
	require.NoError(t, err)
	staleSnapshot, err := repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='late-different' WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	_, _, err = repo.SaveAdminChargeCheck(ctx, staleSnapshot, positive)
	require.ErrorIs(t, err, service.ErrVideoRelayChargeChanged)
	rows, total = list(true, false, 0, 1)
	require.Len(t, rows, 1)
	require.EqualValues(t, 1, total)
	require.True(t, rows[0].Risk)
	require.Nil(t, rows[0].UpstreamChargeCheck)
	rows, total = list(true, false, 1, 1)
	require.Empty(t, rows)
	require.EqualValues(t, 1, total)
	current, err := repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	require.Equal(t, "0", current.Evidence.Quota)
	require.Equal(t, "late-different", current.Task.UpstreamTaskID)
	// Reason changes during verification also invalidate the observation.
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET failure_reason='upstream_failed' WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	_, _, err = repo.SaveAdminChargeCheck(ctx, current, positive)
	require.ErrorIs(t, err, service.ErrVideoRelayChargeChanged)
	_, err = repo.GetAdminChargeCheck(ctx, task.TaskID)
	require.ErrorIs(t, err, service.ErrVideoRelayNotFound)
	rows, total = list(false, false, 0, 1)
	require.Len(t, rows, 1)
	require.False(t, rows[0].Risk)
	require.Nil(t, rows[0].UpstreamChargeCheck)
	assertVideoRelayFunds(t, integrationDB, *task, 10, 0, 0)
}

func TestVideoRelayChargeCheckBothIdentifiersMustBeUnowned(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	site := "https://fixture.test/" + uuid.NewString()
	target := newChargeCheckRefund(t, site, "target-request")
	other := newChargeCheckRefund(t, site, "other-request")
	_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='other-task' WHERE task_id=$1`, other.TaskID)
	require.NoError(t, err)
	before := chargeCheckBusinessJSON(t, target.TaskID)
	for _, tc := range []struct{ name, primaryTask, primaryRequest, logTask, logRequest string }{
		{"match_request_but_task_owned", "", "target-request", "other-task", "target-request"},
		{"match_task_but_request_owned", "target-task", "", "target-task", "other-request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id=$2,upstream_request_id=$3,upstream_charge_check=NULL WHERE task_id=$1`, target.TaskID, tc.primaryTask, tc.primaryRequest)
			require.NoError(t, err)
			unchanged := chargeCheckBusinessJSON(t, target.TaskID)
			snapshot, err := repo.GetAdminChargeCheck(ctx, target.TaskID)
			require.NoError(t, err)
			conflicting := chargeCheckEvidence(tc.logRequest, tc.logTask, "0")
			saved, conflict, err := repo.SaveAdminChargeCheck(ctx, snapshot, conflicting)
			require.NoError(t, err)
			require.True(t, conflict)
			require.Nil(t, saved)
			current, err := repo.GetAdminChargeCheck(ctx, target.TaskID)
			require.NoError(t, err)
			require.Nil(t, current.Evidence)
			// Existing evidence must be revoked by the same statement when
			// the newly observed secondary number belongs to another task.
			valid := chargeCheckEvidence(tc.primaryRequest, tc.primaryTask, "20")
			saved, conflict, err = repo.SaveAdminChargeCheck(ctx, current, valid)
			require.NoError(t, err)
			require.NotNil(t, saved)
			require.False(t, conflict)
			current, err = repo.GetAdminChargeCheck(ctx, target.TaskID)
			require.NoError(t, err)
			saved, conflict, err = repo.SaveAdminChargeCheck(ctx, current, conflicting)
			require.NoError(t, err)
			require.True(t, conflict)
			require.Nil(t, saved)
			rows, total, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: target.TaskID, RiskOnly: true}, 0, 1)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, rows, 1)
			require.True(t, rows[0].Risk)
			require.Nil(t, rows[0].UpstreamChargeCheck)
			require.JSONEq(t, unchanged, chargeCheckBusinessJSON(t, target.TaskID))
		})
	}
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='',upstream_request_id='target-request' WHERE task_id=$1`, target.TaskID)
	require.NoError(t, err)
	require.JSONEq(t, before, chargeCheckBusinessJSON(t, target.TaskID))
	assertVideoRelayFunds(t, integrationDB, *target, 10, 0, 0)
	assertVideoRelayFunds(t, integrationDB, *other, 10, 0, 0)
}

type chargeCheckIntegrationHTTP struct {
	service.HTTPUpstream
	log, ratio           string
	logCalls, ratioCalls int
}

func (h *chargeCheckIntegrationHTTP) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	var body string
	switch {
	case strings.HasSuffix(req.URL.Path, "/api/log/token"):
		h.logCalls++
		body = h.log
	case strings.HasSuffix(req.URL.Path, "/api/status"):
		h.ratioCalls++
		body = h.ratio
	default:
		return nil, fmt.Errorf("unexpected fixture HTTP path")
	}
	if body == "" {
		return nil, errors.New("isolated fixture failure")
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

type chargeCheckIntegrationRepo struct {
	service.VideoRelayRepository
	reads, writes int
	beforeSave    func()
	saveErr       error
}

func (r *chargeCheckIntegrationRepo) GetAdminChargeCheck(ctx context.Context, id string) (*service.VideoRelayChargeSnapshot, error) {
	r.reads++
	return r.VideoRelayRepository.GetAdminChargeCheck(ctx, id)
}
func (r *chargeCheckIntegrationRepo) SaveAdminChargeCheck(ctx context.Context, snapshot *service.VideoRelayChargeSnapshot, e *service.VideoRelayChargeEvidence) (*service.VideoRelayChargeEvidence, bool, error) {
	r.writes++
	if r.beforeSave != nil {
		r.beforeSave()
	}
	if r.saveErr != nil {
		return nil, false, r.saveErr
	}
	return r.VideoRelayRepository.SaveAdminChargeCheck(ctx, snapshot, e)
}

func TestVideoRelayChargeCheckRealAdminRoutes(t *testing.T) {
	ctx := context.Background()
	task := newChargeCheckRefund(t, "https://fixture.test/"+uuid.NewString(), "private-request-fixture")
	base := NewVideoRelayRepository(integrationDB)
	repo := &chargeCheckIntegrationRepo{VideoRelayRepository: base}
	before := chargeCheckBusinessJSON(t, task.TaskID)
	client := testEntClient(t)
	operator := mustCreateUser(t, client, &service.User{Email: "charge-check-admin-" + uuid.NewString() + "@example.invalid", Role: service.RoleAdmin})
	settings := service.NewSettingService(NewSettingRepository(client), nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	issue := func(owner int64, full bool) string {
		key, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{
			Name: "charge-check-" + uuid.NewString(), Enabled: true, ConfirmFullAccess: full, Policy: adminaccess.Policy{FullAccess: full},
		}, owner)
		require.NoError(t, err)
		return key
	}
	full, restricted, nonAdmin := issue(operator.ID, true), issue(operator.ID, false), issue(task.UserID, true)
	cfg := &config.Config{RunMode: config.RunModeStandard, JWT: config.JWTConfig{Secret: "isolated-fixture-signing-value", ExpireHour: 1}}
	users := service.NewUserService(NewUserRepository(client, integrationDB), nil, nil, nil)
	authService := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	jwt, err := authService.GenerateToken(ctx, operator)
	require.NoError(t, err)
	normalUser, err := users.GetByID(ctx, task.UserID)
	require.NoError(t, err)
	normalJWT, err := authService.GenerateToken(ctx, normalUser)
	require.NoError(t, err)
	httpFixture := &chargeCheckIntegrationHTTP{ratio: `{"success":true,"data":{"quota_per_unit":1,"quota_display_type":"USD"}}`}
	accounts := NewAccountRepository(client, integrationDB, nil)
	gateway := newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{upstream: httpFixture})
	relay := service.NewVideoRelayService(repo, gateway, nil)
	audit := service.NewAuditLogService(NewAuditLogRepository(integrationDB), settings)
	audit.Start()
	t.Cleanup(audit.Stop)
	auth := middleware.NewAdminAuthMiddleware(authService, users, settings, audit)
	router := gin.New()
	routes.RegisterAdminRoutes(router.Group("/api/v1"), &handler.Handlers{
		Admin: &handler.AdminHandlers{VideoTask: admin.NewVideoTaskHandler(repo, relay, cfg)},
	}, auth, middleware.NewAuditLogMiddleware(audit), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), settings, middleware.NewPanelRateLimiter(testRedis(t), settings))
	path := "/api/v1/admin/video-tasks"
	action := path + "/" + task.TaskID + "/check-upstream-charge"
	request := func(method, uri, key, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, uri, strings.NewReader(`{"account_id":99999,"base_url":"https://not-the-original.invalid"}`))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("x-api-key", key)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	require.Equal(t, http.StatusUnauthorized, request(http.MethodPost, action, "", "").Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, action, restricted, "").Code)
	require.Equal(t, http.StatusUnauthorized, request(http.MethodPost, action, nonAdmin, "").Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, action, "", normalJWT).Code)
	require.Equal(t, http.StatusLocked, request(http.MethodPost, action, full, "").Code)
	require.Equal(t, http.StatusLocked, request(http.MethodPost, action, "", jwt).Code)
	require.Equal(t, http.StatusOK, request(http.MethodGet, path+"?task_id="+task.TaskID, "", jwt).Code)
	require.Zero(t, repo.reads)
	require.Zero(t, repo.writes)
	require.Zero(t, httpFixture.logCalls)
	_, err = settings.AcceptAdminCompliance(ctx, service.AdminComplianceAcceptInput{AdminUserID: operator.ID, Language: "en", Phrase: service.AdminComplianceAckPhraseEN})
	require.NoError(t, err)
	cfg.RunMode = config.RunModeSimple
	require.Equal(t, http.StatusForbidden, request(http.MethodPost, action, full, "").Code)
	require.Zero(t, repo.reads)
	require.Zero(t, httpFixture.logCalls)
	cfg.RunMode = config.RunModeStandard
	require.Equal(t, http.StatusBadRequest, request(http.MethodPost, path+"/bad/check-upstream-charge", full, "").Code)
	require.Zero(t, repo.reads)
	require.Equal(t, http.StatusNotFound, request(http.MethodPost, path+"/video_00000000000000000000000000000000/check-upstream-charge", full, "").Code)
	require.Equal(t, 1, repo.reads)
	require.Zero(t, httpFixture.logCalls)
	log := func(quota string) string {
		return fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":%s,"request_id":"private-request-fixture","model_name":%q,"other":{"task_id":"private-observed-task","request_path":"/v1/videos"}}]}`, quota, task.UpstreamModel)
	}
	httpFixture.log = log("9223372036854775807")
	res := request(http.MethodPost, action, full, "")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"outcome":"confirmed"`)
	require.Contains(t, res.Body.String(), `"quota":"9223372036854775807"`)
	require.Contains(t, res.Body.String(), `"amount":"9223372036854775807"`)
	require.NotContains(t, res.Body.String(), "private-request-fixture")
	require.NotContains(t, res.Body.String(), "private-observed-task")
	require.Equal(t, 1, httpFixture.logCalls)
	require.Equal(t, 1, httpFixture.ratioCalls)
	require.Equal(t, 1, repo.writes)
	list := request(http.MethodGet, path+"?task_id="+task.TaskID+"&risk_only=true", "", jwt)
	require.Equal(t, http.StatusOK, list.Code)
	require.Contains(t, list.Body.String(), `"amount":"9223372036854775807"`)
	require.NotContains(t, list.Body.String(), "private-observed-task")
	require.Equal(t, 1, httpFixture.logCalls, "GET never checks upstream")
	snapshot, err := base.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	httpFixture.log = `{"success":true,"data":[]}`
	res = request(http.MethodPost, action, "", jwt)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"outcome":"no_record"`)
	current, err := base.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	require.JSONEq(t, string(snapshot.EvidenceJSON), string(current.EvidenceJSON))
	httpFixture.log = `{"success":true,"data":[{"type":5,"other":{"task_id":"private-observed-task"}}]}`
	res = request(http.MethodPost, action, full, "")
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"outcome":"invalidated"`)
	require.Equal(t, 2, repo.writes)
	httpFixture.log = log("0")
	res = request(http.MethodPost, action, "", jwt)
	require.Equal(t, http.StatusOK, res.Code)
	require.Contains(t, res.Body.String(), `"risk":false`)
	require.Contains(t, res.Body.String(), `"quota":"0"`)
	require.Equal(t, 1, httpFixture.ratioCalls)
	// The actual POST maps stale conditional writes and storage failures to
	// actionable status codes while preserving the original evidence.
	zeroSnapshot, err := base.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	repo.beforeSave = func() {
		_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='late-fixture-number' WHERE task_id=$1`, task.TaskID)
		require.NoError(t, err)
	}
	res = request(http.MethodPost, action, "", jwt)
	require.Equal(t, http.StatusConflict, res.Code)
	repo.beforeSave = nil
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_task_id='' WHERE task_id=$1`, task.TaskID)
	require.NoError(t, err)
	repo.saveErr = errors.New("private fixture database message")
	res = request(http.MethodPost, action, full, "")
	require.Equal(t, http.StatusServiceUnavailable, res.Code)
	require.NotContains(t, res.Body.String(), "private fixture database message")
	repo.saveErr = nil
	current, err = base.GetAdminChargeCheck(ctx, task.TaskID)
	require.NoError(t, err)
	require.JSONEq(t, string(zeroSnapshot.EvidenceJSON), string(current.EvidenceJSON))
	list = request(http.MethodGet, path+"?task_id="+task.TaskID+"&risk_only=true", "", jwt)
	require.Contains(t, list.Body.String(), `"total":0`)
	cfg.RunMode = config.RunModeSimple
	list = request(http.MethodGet, path+"?task_id="+task.TaskID+"&risk_only=true", "", jwt)
	require.Contains(t, list.Body.String(), `"total":1`)
	require.Contains(t, list.Body.String(), `"risk":true`)
	require.NotContains(t, list.Body.String(), "upstream_charge_check")
	cfg.RunMode = config.RunModeStandard
	// Customer status stays exactly the original contract, independent of evidence.
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	customer := newVideoRelayAuditRouter(t, integrationDB, base, httpFixture)
	customerResult := videoRelayAuditRequest(customer, key.Key, http.MethodGet, "/v1/videos/"+task.TaskID, "")
	require.Equal(t, http.StatusOK, customerResult.Code)
	var customerFields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(customerResult.Body.Bytes(), &customerFields))
	require.Len(t, customerFields, 11)
	for _, key := range []string{"id", "object", "model", "status", "progress", "created_at", "completed_at", "seconds", "resolution", "error", "billing"} {
		require.Contains(t, customerFields, key)
	}
	require.NotContains(t, customerResult.Body.String(), "upstream_charge_check")
	require.NotContains(t, customerResult.Body.String(), "private-observed-task")
	require.JSONEq(t, before, chargeCheckBusinessJSON(t, task.TaskID))
	assertVideoRelayFunds(t, integrationDB, *task, 10, 0, 0)
	audit.Stop()
	var audited int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE actor_user_id=$1 AND method='POST' AND path='/api/v1/admin/video-tasks/:task_id/check-upstream-charge' AND status_code=200`, operator.ID).Scan(&audited))
	require.Positive(t, audited, "real authorized POST passes through the existing audit chain")
}
