//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayStatusIdentifierProtocol(t *testing.T) {
	for _, tc := range []struct {
		name, body, status string
		progress           int
		observation        *VideoRelayStatusIDObservation
	}{
		{"single record", `{"id":"record-a","status":"queued"}`, VideoRelayStatusQueued, 0, &VideoRelayStatusIDObservation{ID: "record-a"}},
		{"two record sources", `{"id":"record-b","task_id":"provider-b","status":"completed","progress":100}`, VideoRelayStatusCompleted, 100, &VideoRelayStatusIDObservation{ID: "record-b", TaskID: "provider-b"}},
		{"original and record", `{"id":"original","task_id":"provider-a","status":"running","progress":42}`, VideoRelayStatusInProgress, 42, &VideoRelayStatusIDObservation{TaskID: "provider-a"}},
		{"same original", `{"id":"original","task_id":"original","status":"completed"}`, VideoRelayStatusCompleted, 0, nil},
		{"missing fields", `{"status":"completed"}`, VideoRelayStatusCompleted, 0, nil},
		{"failure", `{"task_id":"provider-c","status":"failed","error":{"message":"fixture failed"}}`, VideoRelayStatusFailed, 0, &VideoRelayStatusIDObservation{TaskID: "provider-c"}},
		{"not delivered", `{"id":"record-c","status":"completed","delivery_status":"archiving","progress":110}`, VideoRelayStatusInProgress, 100, &VideoRelayStatusIDObservation{ID: "record-c"}},
		{"unknown state", `{"id":"record-d","status":"unrecognized"}`, "", 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply, err := parseVideoRelayStatusReply([]byte(tc.body), "original", VideoRelayStatusIdentityPathBound)
			require.NoError(t, err)
			require.Equal(t, "original", reply.TaskID)
			require.Equal(t, tc.status, reply.Status)
			require.Equal(t, tc.progress, reply.Progress)
			require.Equal(t, tc.observation, reply.StatusIDObservation)
			strict, oldErr := parseVideoRelayReply([]byte(tc.body), "original")
			for _, mode := range []string{"", VideoRelayStatusIdentityStrict, "invalid"} {
				got, err := parseVideoRelayStatusReply([]byte(tc.body), "original", mode)
				require.Equal(t, oldErr != nil, err != nil)
				require.Equal(t, strict, got)
			}
		})
	}
	for _, body := range []string{
		`{"id":null,"status":"completed"}`, `{"task_id":4,"status":"completed"}`,
		`{"id":"","status":"queued"}`, `{"id":"a/b","status":"queued"}`,
		`{"id":"` + strings.Repeat("a", 129) + `","status":"queued"}`,
		`{"id":"record-a","id":"record-b","status":"completed"}`,
		`{"success":false,"id":"record-a","status":"completed"}`,
		`{"code":"denied","message":"fixture","data":null,"id":"record-a","status":"completed"}`,
		`{"error":{"message":"fixture"},"id":"record-a","status":"completed"}`,
		`{"id":"record-a","status":null}`, `{"id":"record-a","status":"completed","delivery_status":7}`,
		`[]`, `{`,
	} {
		reply, err := parseVideoRelayStatusReply([]byte(body), "original", VideoRelayStatusIdentityPathBound)
		require.Error(t, err, body)
		require.Nil(t, reply.StatusIDObservation, body)
	}
	_, err := parseVideoRelayStatusReply([]byte(`{"id":"record-a","status":"queued"}`), "", VideoRelayStatusIdentityPathBound)
	require.Error(t, err, "a status response cannot establish a submission identity")
	_, err = parseVideoRelayReply([]byte(`{"id":"original","task_id":"provider-a","status":"queued"}`), "")
	require.Error(t, err, "submission keeps its original strict identity contract")
}

func TestVideoRelayStatusIdentityAccountContract(t *testing.T) {
	newAccount := func() *Account {
		return &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{
			"base_url": "https://fixture.test", "openai_capabilities": []string{"videos"},
			OpenAIVideoRelayCredentialsKey: map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5},
		}}
	}
	for _, raw := range []any{nil, false, 1, "", "unexpected", "PATH_BOUND"} {
		a := newAccount()
		a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["status_identity"] = raw
		require.Equal(t, VideoRelayStatusIdentityStrict, a.VideoRelayStatusIdentity())
		require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	}
	a := newAccount()
	require.Equal(t, VideoRelayStatusIdentityStrict, a.VideoRelayStatusIdentity())
	settings := a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)
	settings["status_identity"] = VideoRelayStatusIdentityStrict
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.NotContains(t, a.Credentials[OpenAIVideoRelayCredentialsKey], "status_identity")
	a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["status_identity"] = VideoRelayStatusIdentityPathBound
	require.NoError(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.Equal(t, VideoRelayStatusIdentityPathBound, a.VideoRelayStatusIdentity())
	require.True(t, HasVideoRelayAdminExtensions(a.Credentials))
	stripped := StripVideoRelayAdminSettings(a.Credentials)
	require.False(t, HasVideoRelayAdminExtensions(stripped))
	PreserveVideoRelayExtensions(stripped, a.Credentials)
	require.Equal(t, VideoRelayStatusIdentityPathBound, stripped[OpenAIVideoRelayCredentialsKey].(map[string]any)["status_identity"])
	projection := VideoRelaySchedulerProjection(a.Credentials[OpenAIVideoRelayCredentialsKey])
	require.NotContains(t, projection, "status_identity")
	_, safe := ScopedVideoConfig(a)
	require.True(t, safe)
	merged, err := applyScopedAccountConfig(a, nil, map[string]json.RawMessage{"video_settings_patch": json.RawMessage(`{"enabled":false}`)})
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, merged[OpenAIVideoRelayCredentialsKey].(map[string]any)["status_identity"])
	a.Credentials[OpenAIVideoRelayCredentialsKey].(map[string]any)["model_overrides"] = map[string]any{"fixture": map[string]any{"status_identity": "path_bound"}}
	require.Error(t, NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
}

// This fixture captures which original state-write entry was used. The real
// PostgreSQL transaction and its failure conditions are covered separately.
type videoRelayStatusWriteStore struct {
	videoRelaySubmissionStore
	progress, finished, settlements int
	observation                     *VideoRelayStatusIDObservation
}

func (r *videoRelayStatusWriteStore) UpdateProgress(ctx context.Context, task *VideoRelayTask, status string, progress int) (*VideoRelayTask, error) {
	r.progress++
	r.observation = task.StatusIDObservation
	r.task.Status, r.task.Progress = status, progress
	return r.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
}
func (r *videoRelayStatusWriteStore) FinishClaim(ctx context.Context, task *VideoRelayTask, finish VideoRelayTrackingFinish) (*VideoRelayTask, error) {
	r.finished++
	r.observation = finish.StatusIDObservation
	if finish.Status != "" {
		r.task.Status, r.task.Progress = finish.Status, finish.Progress
	}
	return r.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
}
func (r *videoRelayStatusWriteStore) Settle(ctx context.Context, task *VideoRelayTask, change VideoRelaySettlement) (*VideoRelayTask, *UsageBillingApplyResult, error) {
	r.settlements++
	r.observation = change.StatusIDObservation
	if change.Completed {
		r.task.Status, r.task.BillingState = VideoRelayStatusCompleted, VideoRelayCharged
	} else {
		r.task.Status, r.task.BillingState = VideoRelayStatusFailed, VideoRelayRefunded
		r.task.FailureReason = change.FailureReason
	}
	result, err := r.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	return result, &UsageBillingApplyResult{Applied: true}, err
}

func TestVideoRelayStatusProtocolUsesOriginalRouteForCustomerAndTracker(t *testing.T) {
	var response atomic.Value
	response.Store(`{"id":"record-a","task_id":"record-b","status":"running","progress":32}`)
	paths := make(chan string, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		paths <- req.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response.Load().(string))
	}))
	defer server.Close()
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowPrivateHosts = true
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	settings := map[string]any{}
	account := &Account{ID: 21, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": server.URL, "api_key": "fixture-only", OpenAIVideoRelayCredentialsKey: settings}}
	gateway := &OpenAIGatewayService{cfg: cfg, accountRepo: &videoRelayIdentityAccounts{account: account}, httpUpstream: videoRelayTestTransport{client: server.Client()}}
	route, err := gateway.videoRelayRoute(account)
	require.NoError(t, err)
	now := time.Now()
	original := VideoRelayTask{TaskID: "video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", UserID: 7, APIKeyID: 31, GroupID: 9, AccountID: account.ID, BillingState: VideoRelayHeld, Status: VideoRelayStatusQueued, UpstreamTaskID: "original", UpstreamRequestID: "original-request", SentAt: &now, CreatedAt: now, TrackingStartedAt: now, SiteFingerprint: route.site, CredentialFingerprint: route.credential, RouteFingerprint: route.fingerprint}
	for _, tracking := range []bool{false, true} {
		t.Run(map[bool]string{false: "customer", true: "tracker"}[tracking], func(t *testing.T) {
			store := &videoRelayStatusWriteStore{videoRelaySubmissionStore: videoRelaySubmissionStore{task: original}}
			svc := NewVideoRelayService(store, gateway, nil)
			tracker := NewVideoRelayTracker(svc)
			key := &APIKey{ID: original.APIKeyID, UserID: original.UserID}
			lookup := func() {
				if tracking {
					claim := store.task
					tracker.ProcessClaim(context.Background(), &claim)
				} else {
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest("GET", "/v1/videos/"+original.TaskID, nil)
					got, failure := svc.Lookup(c, key, original.TaskID)
					require.Nil(t, failure)
					require.Equal(t, "original", got.UpstreamTaskID)
					require.Nil(t, got.StatusIDObservation)
				}
				select {
				case path := <-paths:
					require.Equal(t, "/v1/videos/original", path)
				default:
					t.Fatal("missing original status request")
				}
				require.Equal(t, "original", store.task.UpstreamTaskID)
				require.Equal(t, "original-request", store.task.UpstreamRequestID)
				require.Nil(t, store.task.StatusIDObservation)
			}
			delete(settings, "status_identity")
			response.Store(`{"id":"record-a","task_id":"record-b","status":"running","progress":32}`)
			lookup()
			require.Equal(t, VideoRelayStatusQueued, store.task.Status)
			require.Nil(t, store.observation)
			settings["status_identity"] = VideoRelayStatusIdentityPathBound
			same, err := gateway.videoRelayRoute(account)
			require.NoError(t, err)
			require.True(t, same.matches(&original))
			lookup()
			require.Equal(t, VideoRelayStatusInProgress, store.task.Status)
			require.Equal(t, 32, store.task.Progress)
			require.Equal(t, &VideoRelayStatusIDObservation{ID: "record-a", TaskID: "record-b"}, store.observation)
			delete(settings, "status_identity")
			response.Store(`{"id":"record-c","status":"completed"}`)
			lookup()
			require.Equal(t, VideoRelayHeld, store.task.BillingState)
			require.Zero(t, store.settlements)
			settings["status_identity"] = VideoRelayStatusIdentityPathBound
			lookup()
			require.Equal(t, VideoRelayCharged, store.task.BillingState)
			require.Equal(t, 1, store.settlements)
			require.Equal(t, &VideoRelayStatusIDObservation{ID: "record-c"}, store.observation)
			if tracking {
				require.Equal(t, 3, store.finished)
				require.Zero(t, store.progress)
			} else {
				require.Equal(t, 1, store.progress)
				require.Zero(t, store.finished)
			}
			// A terminal task does not issue another status request or settle again.
			if tracking {
				claim := store.task
				tracker.ProcessClaim(context.Background(), &claim)
			} else {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest("GET", "/v1/videos/"+original.TaskID, nil)
				got, failure := svc.Lookup(c, key, original.TaskID)
				require.Nil(t, failure)
				require.Equal(t, VideoRelayCharged, got.BillingState)
			}
			require.Equal(t, 1, store.settlements)
			require.Empty(t, paths)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("GET", "/v1/videos/"+original.TaskID, nil)
			_, failure := svc.Lookup(c, &APIKey{ID: key.ID + 1, UserID: key.UserID}, original.TaskID)
			require.NotNil(t, failure)
			require.Empty(t, paths)
			ids := videoRelayStoredChargeIDs(&store.task)
			require.Equal(t, "original", ids.task)
			require.Equal(t, "original-request", ids.request)
		})
	}
}

func TestVideoRelayStatusIdentityOrdinaryAccountSave(t *testing.T) {
	ctx := context.Background()
	makeCredentials := func(mode string) map[string]any {
		settings := map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "default_seconds": 5, "max_seconds": 10}
		if mode != "" {
			settings["status_identity"] = mode
		}
		return map[string]any{"base_url": "https://fixture.test", "api_key": "fixture-only", "openai_capabilities": []string{"videos"}, OpenAIVideoRelayCredentialsKey: settings}
	}
	repo := &videoRelayStatusAccountRepo{}
	cfg := &config.Config{RunMode: config.RunModeStandard}
	admin := &adminServiceImpl{accountRepo: repo, cfg: cfg}
	makeInput := func() *CreateAccountInput {
		return &CreateAccountInput{Name: "Fixture", Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: makeCredentials(VideoRelayStatusIdentityPathBound), SkipDefaultGroupBind: true, OrdinaryVideoForm: true}
	}
	created, err := admin.CreateAccount(ctx, makeInput())
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, created.VideoRelayStatusIdentity())
	saved, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, saved.VideoRelayStatusIdentity())
	// Trusted backup credentials round-trip through the same create entry,
	// and the existing duplicate account path retains the saved root option.
	raw, err := json.Marshal(saved.Credentials)
	require.NoError(t, err)
	var restored map[string]any
	require.NoError(t, json.Unmarshal(raw, &restored))
	restoreInput := makeInput()
	restoreInput.Credentials = restored
	restoreInput.OrdinaryVideoForm = false
	restoreRepo := &videoRelayStatusAccountRepo{}
	restoredAccount, err := (&adminServiceImpl{accountRepo: restoreRepo, cfg: cfg}).CreateAccount(ctx, restoreInput)
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, restoredAccount.VideoRelayStatusIdentity())
	duplicateRepo := newDuplicateAccountRepoStub()
	source := *saved
	source.ID = 0
	require.NoError(t, duplicateRepo.Create(ctx, &source))
	duplicate, err := (&adminServiceImpl{accountRepo: duplicateRepo, accountDuplicateRepo: duplicateRepo}).DuplicateAccount(ctx, source.ID, "admin:1", "")
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, duplicate.VideoRelayStatusIdentity())
	require.False(t, duplicate.Schedulable)
	cfg.RunMode = config.RunModeSimple
	_, err = admin.CreateAccount(ctx, makeInput())
	require.Error(t, err)
	writes := repo.writes
	_, err = admin.UpdateAccount(ctx, created.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: makeCredentials(VideoRelayStatusIdentityPathBound)})
	require.Error(t, err)
	require.Equal(t, writes, repo.writes)
	basic := makeCredentials("")
	basic[OpenAIVideoRelayCredentialsKey].(map[string]any)["default_seconds"] = 7
	edited, err := admin.UpdateAccount(ctx, created.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: basic})
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityPathBound, edited.VideoRelayStatusIdentity())
	settings, ok := edited.OpenAIVideoRelaySettings()
	require.True(t, ok)
	require.Equal(t, 7, settings.DefaultSeconds)
	cfg.RunMode = config.RunModeStandard
	edited, err = admin.UpdateAccount(ctx, created.ID, &UpdateAccountInput{OrdinaryVideoForm: true, Credentials: makeCredentials(VideoRelayStatusIdentityStrict)})
	require.NoError(t, err)
	require.Equal(t, VideoRelayStatusIdentityStrict, edited.VideoRelayStatusIdentity())
	require.NotContains(t, edited.Credentials[OpenAIVideoRelayCredentialsKey], "status_identity")
	req := videoPricingFixture("base")
	req.OpenAIVideos["status_identity"] = VideoRelayStatusIdentityPathBound
	_, err = PrepareVideoPricingPreview(req)
	require.Error(t, err)
}

type videoRelayStatusAccountRepo struct{ videoRelayAccountAdminRepo }

func (r *videoRelayStatusAccountRepo) Create(_ context.Context, a *Account) error {
	a.ID = 21
	r.saved = *a
	r.writes++
	return nil
}
