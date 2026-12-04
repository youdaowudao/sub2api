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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type videoListFixtureState struct {
	status, billing, amount, upstreamID, failure string
	created                                      time.Time
	sent, pending                                bool
	settled                                      *time.Time
}

func insertVideoListFixture(t *testing.T, task service.VideoRelayTask, state videoListFixtureState) {
	t.Helper()
	var sent *time.Time
	if state.sent {
		at := state.created
		sent = &at
	}
	var payload any
	if state.pending {
		payload = []byte("fixture")
	}
	_, err := integrationDB.ExecContext(context.Background(), `INSERT INTO video_relay_tasks(
		task_id,user_id,api_key_id,group_id,account_id,model,upstream_model,seconds,resolution,total_cost,hold_amount,rate_multiplier,
		upstream_site_fingerprint,upstream_credential_fingerprint,upstream_route_fingerprint,
		upstream_task_id,status,billing_state,failure_reason,error_message,sent_at,created_at,settled_at,queued_payload)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,0,$10::numeric,1,$11,$12,$13,$14,$15,$16,$17,'provider-only-fixture-text',$18,$19,$20,$21)`,
		task.TaskID, task.UserID, task.APIKeyID, task.GroupID, task.AccountID, task.Model, task.UpstreamModel, task.Seconds, task.Resolution, state.amount,
		task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint, state.upstreamID, state.status, state.billing, state.failure, sent, state.created, state.settled, payload)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DELETE FROM video_relay_tasks WHERE task_id=$1", task.TaskID)
		require.NoError(t, err)
	})
}

// Only the backend-mode setting is changed by this fixture's ordinary update;
// all other production settings stay as they were in the isolated database.
type videoListSettingsRepo struct{ service.SettingRepository }

func (r videoListSettingsRepo) SetMultiple(ctx context.Context, values map[string]string) error {
	return r.Set(ctx, service.SettingKeyBackendModeEnabled, values[service.SettingKeyBackendModeEnabled])
}

func registerVideoListJWT(t *testing.T, router *videoRelayAuditHarness, repo service.VideoRelayRepository) (func(int64) string, *service.SettingService, *service.AuthService) {
	t.Helper()
	ctx := context.Background()
	client := testEntClient(t)
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "isolated-video-list-signing-fixture", ExpireHour: 1}}
	auth := service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	users := NewUserRepository(client, integrationDB)
	userService := service.NewUserService(users, nil, nil, nil)
	baseSettings := NewSettingRepository(client)
	settings := service.NewSettingService(videoListSettingsRepo{baseSettings}, cfg)
	settings.SetDefaultSubscriptionGroupReader(NewGroupRepository(client, integrationDB))
	old, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	originalPanel, err := settings.GetPanelRateLimitSettings(ctx)
	require.NoError(t, err)
	originalBinding, bindingErr := baseSettings.GetValue(ctx, service.SettingKeySessionBindingEnabled)
	t.Cleanup(func() {
		require.NoError(t, settings.UpdateSettings(ctx, old))
		require.NoError(t, settings.SetPanelRateLimitSettings(ctx, originalPanel))
		if bindingErr == nil {
			require.NoError(t, baseSettings.Set(ctx, service.SettingKeySessionBindingEnabled, originalBinding))
		} else {
			require.NoError(t, baseSettings.Delete(ctx, service.SettingKeySessionBindingEnabled))
		}
	})
	initial := *old
	initial.BackendModeEnabled = false
	require.NoError(t, settings.UpdateSettings(ctx, &initial))
	require.NoError(t, baseSettings.Set(ctx, service.SettingKeySessionBindingEnabled, "true"))
	require.NoError(t, settings.SetPanelRateLimitSettings(ctx, &service.PanelRateLimitSettings{Enabled: true, UserRPM: 100}))
	relay := service.NewVideoRelayService(repo, router.gateway, nil)
	routes.RegisterUserRoutes(router.Group("/api/v1"), &handler.Handlers{VideoRelay: handler.NewVideoRelayHandler(relay, nil)},
		middleware.NewJWTAuthMiddleware(auth, userService, settings, nil), middleware.NewAuditLogMiddleware(nil), settings, middleware.NewPanelRateLimiter(router.redis, settings))
	return func(id int64) string {
		t.Helper()
		user, err := users.GetByID(ctx, id)
		require.NoError(t, err)
		token, err := auth.GenerateToken(ctx, user)
		require.NoError(t, err)
		return token
	}, settings, auth
}

func decodeVideoListJSON(t *testing.T, rec *httptest.ResponseRecorder, web bool) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	if web {
		return body["data"].(map[string]any)
	}
	return body
}

func videoListIDs(value any) []string {
	rows := value.([]any)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.(map[string]any)["id"].(string))
	}
	return ids
}

func TestVideoRelayUserAndKeyListRealRoutes(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	base := newVideoRelayTask(t, 0, 0)
	other := newVideoRelayTask(t, 10, 0)
	admin := mustCreateUser(t, client, &service.User{Role: service.RoleAdmin})
	keyRepo := NewAPIKeyRepository(client, integrationDB)
	key, err := keyRepo.GetByID(ctx, base.APIKeyID)
	require.NoError(t, err)
	// An exhausted key can still read its own original task history.
	_, err = integrationDB.ExecContext(ctx, "UPDATE api_keys SET quota_used=quota,status='quota_exhausted' WHERE id=$1", base.APIKeyID)
	require.NoError(t, err)
	sameKey := mustCreateApiKey(t, client, &service.APIKey{UserID: base.UserID, GroupID: &base.GroupID, Name: "other-own-key"})
	deletedKey := mustCreateApiKey(t, client, &service.APIKey{UserID: base.UserID, GroupID: &base.GroupID, Name: "deleted-own-key"})
	require.NoError(t, keyRepo.Delete(ctx, deletedKey.ID))
	first := base
	second := base
	second.TaskID = videoRelayFixtureID()
	second.APIKeyID = sameKey.ID
	deleted := base
	deleted.TaskID = videoRelayFixtureID()
	deleted.APIKeyID = deletedKey.ID
	foreign := other
	adminTask := base
	adminTask.TaskID = videoRelayFixtureID()
	adminTask.UserID = admin.ID
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	state := videoListFixtureState{status: service.VideoRelayStatusFailed, billing: service.VideoRelayRefunded, amount: "0.00000001", failure: service.VideoRelayNotSent, created: at, settled: &at}
	for _, task := range []service.VideoRelayTask{first, second, deleted, foreign, adminTask} {
		insertVideoListFixture(t, task, state)
	}
	var upstreamCalls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { upstreamCalls.Add(1); w.WriteHeader(500) }))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, base, provider.URL, "fixture-only")
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	token, settings, auth := registerVideoListJWT(t, router, repo)
	webPath := "/api/v1/user/video-tasks"
	ownerToken := token(base.UserID)
	userRequest := func(path string) *httptest.ResponseRecorder {
		return videoRelayAuditRequest(router, ownerToken, http.MethodGet, webPath+path, "")
	}
	apiRequest := func(path, k string) *httptest.ResponseRecorder {
		return videoRelayAuditRequest(router, k, http.MethodGet, path, "")
	}

	expected := []string{first.TaskID, second.TaskID, deleted.TaskID}
	slices.Sort(expected)
	slices.Reverse(expected)
	all := decodeVideoListJSON(t, userRequest("?view=all"), true)
	require.Equal(t, expected, videoListIDs(all["items"]))
	require.Nil(t, all["next_after"])
	require.False(t, all["has_more"].(bool))
	require.Greater(t, all["server_time"].(float64), float64(at.Unix()))
	for _, raw := range all["items"].([]any) {
		row := raw.(map[string]any)
		require.ElementsMatch(t, []string{"id", "object", "model", "status", "progress", "created_at", "completed_at", "seconds", "resolution", "error", "billing",
			"api_key_id", "api_key_name", "api_key_deleted", "billing_state", "amount", "display_stage", "queue_position", "can_download", "retention_state", "retention_expires_at"}, slices.Collect(maps.Keys(row)))
		require.Equal(t, "legacy", row["retention_state"])
		require.Nil(t, row["retention_expires_at"])
		require.Equal(t, "0.00000001", row["amount"])
		require.NotContains(t, fmt.Sprint(row), "provider-only-fixture-text")
		require.NotContains(t, row, "upstream_task_id")
		if row["id"] == deleted.TaskID {
			require.Equal(t, "deleted-own-key", row["api_key_name"])
			require.Equal(t, true, row["api_key_deleted"])
		}
	}
	page := decodeVideoListJSON(t, userRequest("?view=all&limit=2"), true)
	require.Equal(t, expected[:2], videoListIDs(page["items"]))
	require.Equal(t, true, page["has_more"])
	last := decodeVideoListJSON(t, userRequest("?view=all&limit=2&after="+expected[1]), true)
	require.Equal(t, expected[2:], videoListIDs(last["items"]))
	require.Nil(t, last["next_after"])
	require.Empty(t, videoListIDs(decodeVideoListJSON(t, userRequest("?view=active"), true)["items"]))
	require.Equal(t, []string{deleted.TaskID}, videoListIDs(decodeVideoListJSON(t, userRequest(fmt.Sprintf("?view=all&api_key_id=%d", deletedKey.ID)), true)["items"]))
	require.Equal(t, http.StatusBadRequest, userRequest(fmt.Sprintf("?view=all&api_key_id=%d&after=%s", sameKey.ID, first.TaskID)).Code)
	require.Equal(t, []string{first.TaskID}, videoListIDs(decodeVideoListJSON(t, userRequest("?view=all&task_id="+first.TaskID), true)["items"]))
	require.Empty(t, videoListIDs(decodeVideoListJSON(t, userRequest("?view=all&task_id="+foreign.TaskID), true)["items"]))
	for _, suffix := range []string{"?limit=0", "?limit=101", "?after=invalid", "?view=invalid", "?api_key_id=-1", "?task_id=invalid", "?view=all&after=" + foreign.TaskID, "?view=all&after=" + videoRelayFixtureID(), "?view=all&task_id=" + first.TaskID + "&after=" + second.TaskID} {
		require.Equal(t, http.StatusBadRequest, userRequest(suffix).Code, suffix)
	}
	require.Equal(t, []string{adminTask.TaskID}, videoListIDs(decodeVideoListJSON(t, videoRelayAuditRequest(router, token(admin.ID), http.MethodGet, webPath+"?view=all", ""), true)["items"]))
	require.Equal(t, http.StatusUnauthorized, videoRelayAuditRequest(router, "invalid", http.MethodGet, webPath, "").Code)
	user, err := NewUserRepository(client, integrationDB).GetByID(ctx, base.UserID)
	require.NoError(t, err)
	bound, err := auth.GenerateToken(service.WithSessionBinding(ctx, &service.SessionBinding{IP: "192.0.2.42", UserAgent: "original-fixture"}), user)
	require.NoError(t, err)
	mismatch := httptest.NewRequest(http.MethodGet, webPath, nil)
	mismatch.Header.Set("Authorization", "Bearer "+bound)
	mismatch.Header.Set("User-Agent", "different-fixture")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, mismatch)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Contains(t, rec.Body.String(), "SESSION_BINDING_MISMATCH")

	for _, path := range []string{"/v1/videos", "/videos"} {
		list := decodeVideoListJSON(t, apiRequest(path, key.Key), false)
		require.Equal(t, "list", list["object"])
		require.Equal(t, []string{first.TaskID}, videoListIDs(list["data"]))
		require.Equal(t, first.TaskID, list["first_id"])
		require.Equal(t, first.TaskID, list["last_id"])
		item := list["data"].([]any)[0].(map[string]any)
		require.ElementsMatch(t, []string{"id", "object", "model", "status", "progress", "created_at", "completed_at", "seconds", "resolution", "error", "billing"}, slices.Collect(maps.Keys(item)))
		var single map[string]any
		lookup := apiRequest("/v1/videos/"+first.TaskID, key.Key)
		require.Equal(t, http.StatusOK, lookup.Code, lookup.Body.String())
		require.NoError(t, json.Unmarshal(lookup.Body.Bytes(), &single))
		require.Equal(t, single, item)
		require.Equal(t, http.StatusBadRequest, apiRequest(path+"?after="+second.TaskID, key.Key).Code)
		require.Equal(t, http.StatusBadRequest, apiRequest(path+"?after="+foreign.TaskID, key.Key).Code)
	}
	require.Equal(t, []string{second.TaskID}, videoListIDs(decodeVideoListJSON(t, apiRequest("/v1/videos", sameKey.Key), false)["data"]))
	require.NotEqual(t, http.StatusOK, apiRequest("/v1/videos", deletedKey.Key).Code)
	expiredAt := time.Now().Add(-time.Hour)
	expired := mustCreateApiKey(t, client, &service.APIKey{UserID: base.UserID, GroupID: &base.GroupID, ExpiresAt: &expiredAt})
	disabled := mustCreateApiKey(t, client, &service.APIKey{UserID: base.UserID, GroupID: &base.GroupID, Status: service.StatusAPIKeyDisabled})
	require.Equal(t, http.StatusForbidden, apiRequest("/v1/videos", expired.Key).Code)
	require.Equal(t, http.StatusUnauthorized, apiRequest("/v1/videos", disabled.Key).Code)
	grok := mustCreateGroup(t, client, &service.Group{Name: "video-list-other-platform-" + base.TaskID, Platform: service.PlatformGrok})
	grokKey := mustCreateApiKey(t, client, &service.APIKey{UserID: other.UserID, GroupID: &grok.ID})
	require.Equal(t, http.StatusNotFound, apiRequest("/v1/videos", grokKey.Key).Code)
	afterRead, err := keyRepo.GetByID(ctx, base.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, key.LastUsedAt, afterRead.LastUsedAt, "read endpoints do not touch last-used")
	require.Zero(t, upstreamCalls.Load())

	// The original mode guard and global panel limiter remain on the new user route.
	oldMode, err := settings.GetAllSettings(ctx)
	require.NoError(t, err)
	oldMode.BackendModeEnabled = true
	require.NoError(t, settings.UpdateSettings(ctx, oldMode))
	require.Equal(t, http.StatusForbidden, userRequest("").Code)
	require.Equal(t, http.StatusOK, videoRelayAuditRequest(router, token(admin.ID), http.MethodGet, webPath, "").Code)
	oldMode.BackendModeEnabled = false
	require.NoError(t, settings.UpdateSettings(ctx, oldMode))
	require.NoError(t, settings.SetPanelRateLimitSettings(ctx, &service.PanelRateLimitSettings{Enabled: true, UserRPM: 1}))
	require.Equal(t, http.StatusTooManyRequests, userRequest("").Code)
	require.NoError(t, NewUserRepository(client, integrationDB).Update(ctx, &service.User{ID: base.UserID}, service.UserUpdateFields{IncrementTokenVersion: true}))
	require.Equal(t, http.StatusUnauthorized, userRequest("").Code, "the original JWT token version guard still applies")
}

func TestVideoRelayUserListSnapshotQueuePrecisionAndPlans(t *testing.T) {
	ctx := context.Background()
	_, db := scopedConfigMeasuredClient(t)
	repo := NewVideoRelayRepository(db).(service.VideoRelayListRepository)
	base := newVideoRelayTask(t, 20, 0)
	other := newVideoRelayTask(t, 20, 0)
	rareKey := mustCreateApiKey(t, testEntClient(t), &service.APIKey{UserID: base.UserID, GroupID: &base.GroupID})
	now := time.Now().Truncate(time.Second)
	makeTask := func(template service.VideoRelayTask, state videoListFixtureState) service.VideoRelayTask {
		template.TaskID = videoRelayFixtureID()
		insertVideoListFixture(t, template, state)
		return template
	}
	pending := func(at time.Time) videoListFixtureState {
		return videoListFixtureState{status: "submitting", billing: "held", amount: "0", created: at, pending: true}
	}
	other.SiteFingerprint = base.SiteFingerprint
	other.CredentialFingerprint = base.CredentialFingerprint
	claimed := makeTask(other, pending(now.Add(-5*time.Minute)))
	_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET next_check_at=now()+interval '2 minutes' WHERE task_id=$1", claimed.TaskID)
	require.NoError(t, err)
	makeTask(other, pending(now.Add(-4*time.Minute)))
	makeTask(other, pending(now.Add(-11*time.Minute)))
	other.CredentialFingerprint = strings.Repeat("d", 64)
	makeTask(other, pending(now.Add(-6*time.Minute)))
	queued := makeTask(base, pending(now.Add(-3*time.Minute)))
	timedOut := makeTask(base, pending(now.Add(-11*time.Minute)))
	legacy := makeTask(base, videoListFixtureState{status: "submitting", billing: "held", amount: "0", created: now.Add(-time.Minute)})
	confirming := makeTask(base, videoListFixtureState{status: "unconfirmed", billing: "held", amount: "0", created: now.Add(-time.Minute), sent: true})
	accepted := makeTask(base, videoListFixtureState{status: "queued", billing: "held", amount: "0", created: now.Add(-time.Minute), sent: true, upstreamID: "accepted-" + base.TaskID})
	generating := makeTask(base, videoListFixtureState{status: "in_progress", billing: "held", amount: "0", created: now.Add(-time.Minute), sent: true, upstreamID: "generating-" + base.TaskID})
	finished := makeTask(base, videoListFixtureState{status: "completed", billing: "charged", amount: "999999999999.12345678", created: now.Add(-time.Hour), settled: &now, sent: true, upstreamID: "completed-" + base.TaskID})
	refund := makeTask(base, videoListFixtureState{status: "failed", billing: "refunded", amount: "0", created: now.Add(-time.Hour), settled: &now, failure: "not_sent"})
	missingKey := base
	missingKey.APIKeyID = 9223372036854775806
	missing := makeTask(missingKey, videoListFixtureState{status: "failed", billing: "refunded", amount: "0", created: now.Add(-time.Hour), settled: &now})
	foreignKey := base
	foreignKey.APIKeyID = other.APIKeyID
	inconsistent := makeTask(foreignKey, videoListFixtureState{status: "failed", billing: "refunded", amount: "0", created: now.Add(-time.Hour), settled: &now})
	f := service.VideoRelayListFilter{UserID: base.UserID, Web: true, Limit: 20}
	var before string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT to_jsonb(t)::text FROM video_relay_tasks t WHERE task_id=$1", queued.TaskID).Scan(&before))
	collector := servertiming.New(time.Now())
	page, err := repo.ListVideoRelay(servertiming.WithCollector(ctx, collector), f)
	require.NoError(t, err)
	require.Regexp(t, `\bqueries=1\b`, collector.HeaderValue(time.Now(), ""))
	require.Len(t, page.Rows, 10)
	rows := map[string]service.VideoRelayListRow{}
	for _, row := range page.Rows {
		rows[row.Task.TaskID] = row
	}
	want := map[string]string{queued.TaskID: "local_queued", timedOut.TaskID: "local_timeout", legacy.TaskID: "not_sent_processing", confirming.TaskID: "confirming", accepted.TaskID: "accepted", generating.TaskID: "generating", finished.TaskID: "completed", refund.TaskID: "refunded"}
	for id, stage := range want {
		require.Equal(t, stage, rows[id].DisplayStage())
		if id != queued.TaskID {
			require.Nil(t, rows[id].QueuePosition)
		}
	}
	require.NotNil(t, rows[queued.TaskID].QueuePosition)
	require.EqualValues(t, 3, *rows[queued.TaskID].QueuePosition)
	require.Equal(t, "999999999999.12345678", rows[finished.TaskID].Amount)
	require.Equal(t, "0.00000000", rows[refund.TaskID].Amount)
	completed := rows[finished.TaskID].Task
	require.True(t, completed.CanDownload())
	require.Equal(t, now.Unix(), rows[finished.TaskID].Task.SettledAt.Unix())
	for _, id := range []string{missing.TaskID, inconsistent.TaskID} {
		require.Empty(t, rows[id].KeyName)
		require.True(t, rows[id].KeyDeleted)
	}
	var afterRead string
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT to_jsonb(t)::text FROM video_relay_tasks t WHERE task_id=$1", queued.TaskID).Scan(&afterRead))
	require.Equal(t, before, afterRead)
	assertVideoRelayFunds(t, integrationDB, base, 20, 0, 0)
	apiCollector := servertiming.New(time.Now())
	apiPage, err := repo.ListVideoRelay(servertiming.WithCollector(ctx, apiCollector), service.VideoRelayListFilter{UserID: base.UserID, APIKeyID: base.APIKeyID, Limit: 20})
	require.NoError(t, err)
	require.Len(t, apiPage.Rows, 8)
	require.Regexp(t, `\bqueries=1\b`, apiCollector.HeaderValue(time.Now(), ""))
	active := f
	active.Active = true
	active.Limit = 1
	first, err := repo.ListVideoRelay(ctx, active)
	require.NoError(t, err)
	require.True(t, first.HasMore)
	anchor := first.Rows[0].Task.TaskID
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET status='failed',billing_state='refunded',queued_payload=NULL,settled_at=now() WHERE task_id=$1", anchor)
	require.NoError(t, err)
	active.After = anchor
	makeTask(base, pending(now))
	next, err := repo.ListVideoRelay(ctx, active)
	require.NoError(t, err)
	require.NotEmpty(t, next.Rows)
	require.NotEqual(t, anchor, next.Rows[0].Task.TaskID)
	require.ErrorIs(t, func() error { active.After = other.TaskID; _, e := repo.ListVideoRelay(ctx, active); return e }(), service.ErrVideoRelayListCursor)

	// Use actual long history and ANALYZE instead of forcing an index scan.
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO video_relay_tasks(task_id,user_id,api_key_id,group_id,account_id,model,upstream_model,seconds,resolution,total_cost,hold_amount,rate_multiplier,
	upstream_site_fingerprint,upstream_credential_fingerprint,upstream_route_fingerprint,status,billing_state,created_at,settled_at)
	SELECT 'video_'||md5($1::text||':'||s::text),$2,$3,$4,$5,'history','history',5,'480p',0,0,1,$1,$6,$7,'completed','charged',now()-interval '1 day',now()-interval '1 day'
	FROM generate_series(1,6000) s`, base.SiteFingerprint, base.UserID, base.APIKeyID, base.GroupID, base.AccountID, base.CredentialFingerprint, base.RouteFingerprint)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := integrationDB.ExecContext(ctx, "DELETE FROM video_relay_tasks WHERE user_id=$1 AND model='history'", base.UserID)
		require.NoError(t, e)
	})
	rare := base
	rare.APIKeyID = rareKey.ID
	makeTask(rare, videoListFixtureState{status: "failed", billing: "refunded", amount: "0", created: now, settled: &now})
	_, err = integrationDB.ExecContext(ctx, "ANALYZE video_relay_tasks")
	require.NoError(t, err)
	for _, tc := range []struct {
		filter service.VideoRelayListFilter
		index  string
	}{
		{f, "video_relay_tasks_user_list_idx"},
		{service.VideoRelayListFilter{UserID: base.UserID, APIKeyID: rareKey.ID, Limit: 20}, "video_relay_tasks_key_list_idx"},
		{service.VideoRelayListFilter{UserID: base.UserID, Web: true, Active: true, Limit: 20}, "video_relay_tasks_user_held_list_idx"},
	} {
		q, args := videoRelayListSQL(tc.filter)
		var plan string
		require.NoError(t, integrationDB.QueryRowContext(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+q, args...).Scan(&plan))
		t.Logf("video user list actual plan (%s): %s", tc.index, plan)
		require.Contains(t, plan, tc.index)
	}
}

func TestVideoRelayUserListStoredFileSize(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 0, 0)
	now := time.Now().Truncate(time.Second)
	insertVideoListFixture(t, task, videoListFixtureState{status: "completed", billing: "charged", amount: "0", created: now.Add(-time.Minute), settled: &now, sent: true, upstreamID: "fixture-completed"})
	_, err := integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET storage_state='stored',storage_key=$2,storage_target=$3,storage_size=987654 WHERE task_id=$1`, task.TaskID, "videos/"+strings.Repeat("a", 32)+".mp4", strings.Repeat("a", 64))
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	token, _, _ := registerVideoListJWT(t, router, repo)
	request := func() map[string]any {
		response := videoRelayAuditRequest(router, token(task.UserID), http.MethodGet, "/api/v1/user/video-tasks?view=all&task_id="+task.TaskID, "")
		rows := decodeVideoListJSON(t, response, true)["items"].([]any)
		require.Len(t, rows, 1)
		return rows[0].(map[string]any)
	}
	require.Equal(t, float64(987654), request()["file_size_bytes"])
	_, err = integrationDB.ExecContext(ctx, `UPDATE video_relay_tasks SET settled_at=$2 WHERE task_id=$1`, task.TaskID, now.Add(-8*24*time.Hour))
	require.NoError(t, err)
	require.NotContains(t, request(), "file_size_bytes")
}

func TestVideoRelayExactBillingOnCustomerRoutes(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("settled task must not call upstream")
		w.WriteHeader(500)
	}))
	defer provider.Close()
	setupVideoRelayAuditRoute(t, task, provider.URL, "fixture-only")
	now := time.Now()
	insertVideoListFixture(t, task, videoListFixtureState{status: "completed", billing: "charged", amount: "999999999999.12345678", created: now.Add(-time.Minute), settled: &now, sent: true, upstreamID: "completed-fixture"})
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	token, _, _ := registerVideoListJWT(t, router, repo)
	key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	for _, test := range []struct {
		charged               any
		state, actual, refund string
	}{
		{nil, "charged", "999999999999.12345678", "0.00000000"},
		{"999999999999.12345677", "charged", "999999999999.12345677", "0.00000001"},
		{"0", "charged", "0.00000000", "999999999999.12345678"},
		{nil, "refunded", "0.00000000", "999999999999.12345678"},
	} {
		status := "completed"
		if test.state == "refunded" {
			status = "failed"
		}
		_, err := integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_state=$2,status=$3,charged_amount=$4::numeric WHERE task_id=$1", task.TaskID, test.state, status, test.charged)
		require.NoError(t, err)
		single := decodeVideoListJSON(t, videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos/"+task.TaskID, ""), false)
		list := decodeVideoListJSON(t, videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos", ""), false)
		web := decodeVideoListJSON(t, videoRelayAuditRequest(router, token(task.UserID), http.MethodGet, "/api/v1/user/video-tasks?view=all&task_id="+task.TaskID, ""), true)
		b := single["billing"].(map[string]any)
		require.Equal(t, "999999999999.12345678", b["maximum_amount"])
		require.Equal(t, test.actual, b["charged_amount"])
		require.Equal(t, test.refund, b["refunded_amount"])
		require.Equal(t, b, list["data"].([]any)[0].(map[string]any)["billing"])
		require.Equal(t, b, web["items"].([]any)[0].(map[string]any)["billing"])
	}
	for _, invalid := range []string{"-1", "999999999999.12345679"} {
		_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_state='charged',charged_amount=$2::numeric WHERE task_id=$1", task.TaskID, invalid)
		require.Error(t, err)
	}
	_, err = integrationDB.ExecContext(ctx, "UPDATE video_relay_tasks SET billing_state='held',charged_amount=0 WHERE task_id=$1", task.TaskID)
	require.Error(t, err)
}
