//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func assertVideoRelayStatusIDs(t *testing.T, db *sql.DB, taskID, want string) {
	t.Helper()
	var raw []byte
	require.NoError(t, db.QueryRowContext(context.Background(), `SELECT upstream_status_ids FROM video_relay_tasks WHERE task_id=$1`, taskID).Scan(&raw))
	if want == "" {
		require.Nil(t, raw, "no effective extra identifier should create diagnostic data")
	} else {
		require.JSONEq(t, want, string(raw))
	}
}

func newStatusIDAcceptedTask(t *testing.T, repo service.VideoRelayRepository) (service.VideoRelayTask, *service.VideoRelayTask) {
	t.Helper()
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 5)
	require.NoError(t, repo.Reserve(ctx, &task))
	sent, err := repo.AcquireSend(ctx, &task)
	require.NoError(t, err)
	accepted, err := repo.RecordSubmission(ctx, sent, "submission-request", "original-query-id")
	require.NoError(t, err)
	return task, accepted
}

func TestVideoRelayRepoStatusIDHistoryAtomic(t *testing.T) {
	ctx := context.Background()
	db2 := videoRelayIndependentDB(t)
	repo1, repo2 := NewVideoRelayRepository(integrationDB), NewVideoRelayRepository(db2)
	task, accepted := newStatusIDAcceptedTask(t, repo1)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, "")

	// Two independent connections observing different fields of the same order
	// must merge both initial source objects, even with the same old task snapshot.
	start := make(chan struct{})
	done := make(chan error, 2)
	for i, observation := range []*service.VideoRelayStatusIDObservation{{ID: "first-id"}, {TaskID: "first-task"}} {
		repo := []service.VideoRelayRepository{repo1, repo2}[i]
		go func() {
			copy := *accepted
			copy.StatusIDObservation = observation
			<-start
			_, err := repo.UpdateProgress(ctx, &copy, service.VideoRelayStatusInProgress, 15)
			done <- err
		}()
	}
	close(start)
	require.NoError(t, <-done)
	require.NoError(t, <-done)
	const first = `{"id":{"first":"first-id","latest":"first-id"},"task_id":{"first":"first-task","latest":"first-task"}}`
	assertVideoRelayStatusIDs(t, db2, task.TaskID, first)
	assertVideoRelayFunds(t, db2, task, 5, 5, 0)

	// Subsequent observations replace only the latest value for the appropriate
	// field. No old transient value can be reintroduced by subsequent reads.
	read, err := repo2.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Nil(t, read.StatusIDObservation)
	observed := *read
	observed.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "middle-id", TaskID: accepted.UpstreamTaskID}
	updated, err := repo1.UpdateProgress(ctx, &observed, service.VideoRelayStatusInProgress, 20)
	require.NoError(t, err)
	require.Nil(t, updated.StatusIDObservation)
	observed.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "latest-id"}
	updated, err = repo1.UpdateProgress(ctx, &observed, service.VideoRelayStatusInProgress, 25)
	require.NoError(t, err)
	require.Nil(t, updated.StatusIDObservation)
	const latest = `{"id":{"first":"first-id","latest":"latest-id"},"task_id":{"first":"first-task","latest":"first-task"}}`
	assertVideoRelayStatusIDs(t, db2, task.TaskID, latest)
	// Pass an earlier readback without an observation: it must not overwrite a
	// newer history. The old UPDATE form also remains compatible after migration.
	_, err = repo2.UpdateProgress(ctx, read, service.VideoRelayStatusInProgress, 26)
	require.NoError(t, err)
	_, err = db2.ExecContext(ctx, `UPDATE video_relay_tasks SET status=$2,progress=$3,updated_at=clock_timestamp()
		WHERE task_id=$1 AND billing_state='held' AND upstream_task_id=$4 AND `+videoRelayTrustedTaskIDSQL,
		task.TaskID, service.VideoRelayStatusInProgress, 30, accepted.UpstreamTaskID)
	require.NoError(t, err)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, latest)

	invalid := *updated
	invalid.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: strings.Repeat("a", 129), TaskID: "bad/path"}
	_, err = repo2.UpdateProgress(ctx, &invalid, service.VideoRelayStatusInProgress, 35)
	require.NoError(t, err)
	invalid.UpstreamTaskID = "stale-query-id"
	invalid.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "invalid-observation"}
	unchanged, err := repo2.UpdateProgress(ctx, &invalid, service.VideoRelayStatusInProgress, 99)
	require.NoError(t, err)
	require.Equal(t, accepted.UpstreamTaskID, unchanged.UpstreamTaskID)
	require.Equal(t, 35, unchanged.Progress)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, latest)

	makeVideoRelayTaskDue(t, db2, task.TaskID)
	oldClaim, err := repo1.ClaimDue(ctx)
	require.NoError(t, err)
	require.NotNil(t, oldClaim)
	require.Equal(t, task.TaskID, oldClaim.TaskID)
	makeVideoRelayTaskDue(t, db2, task.TaskID)
	claim, err := repo2.ClaimDue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	staleObservation := &service.VideoRelayStatusIDObservation{ID: "stale-lease-id"}
	_, err = repo1.FinishClaim(ctx, oldClaim, service.VideoRelayTrackingFinish{Status: service.VideoRelayStatusInProgress, Progress: 90, StatusIDObservation: staleObservation})
	require.ErrorIs(t, err, service.ErrVideoRelayLeaseLost)
	_, result, err := repo1.Settle(ctx, oldClaim, service.VideoRelaySettlement{Completed: true, StatusIDObservation: staleObservation})
	require.ErrorIs(t, err, service.ErrVideoRelayLeaseLost)
	require.Nil(t, result)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, latest)

	updated, err = repo2.FinishClaim(ctx, claim, service.VideoRelayTrackingFinish{Status: service.VideoRelayStatusInProgress, Progress: 50,
		StatusIDObservation: &service.VideoRelayStatusIDObservation{TaskID: "tracking-task"}})
	require.NoError(t, err)
	require.Equal(t, 50, updated.Progress)
	require.Nil(t, updated.StatusIDObservation)
	const tracked = `{"id":{"first":"first-id","latest":"latest-id"},"task_id":{"first":"first-task","latest":"tracking-task"}}`
	assertVideoRelayStatusIDs(t, db2, task.TaskID, tracked)
	assertVideoRelayFunds(t, db2, task, 5, 5, 0)

	// A terminal transaction which fails after writing the usage record must not
	// record the terminal identifiers or change any of the original frozen funds.
	_, err = db2.ExecContext(ctx, `ALTER TABLE video_relay_tasks ADD CONSTRAINT video_relay_status_ids_fixture_rollback
		CHECK (task_id <> `+pq.QuoteLiteral(task.TaskID)+` OR billing_state <> 'charged')`)
	require.NoError(t, err)
	change := service.VideoRelaySettlement{Completed: true, AccountType: service.AccountTypeAPIKey,
		StatusIDObservation: &service.VideoRelayStatusIDObservation{ID: "terminal-id", TaskID: "terminal-task"}}
	_, result, settleErr := repo1.Settle(ctx, updated, change)
	_, err = db2.ExecContext(ctx, `ALTER TABLE video_relay_tasks DROP CONSTRAINT video_relay_status_ids_fixture_rollback`)
	require.NoError(t, err)
	require.Error(t, settleErr)
	require.Nil(t, result)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, tracked)
	assertVideoRelayFunds(t, db2, task, 5, 5, 0)

	// A fresh foreground completion and the worker may both observe a terminal
	// result. Only the winner may commit its diagnostics and settle the hold.
	makeVideoRelayTaskDue(t, db2, task.TaskID)
	claim, err = repo2.ClaimDue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, task.TaskID, claim.TaskID)
	workerChange := change
	workerChange.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "worker-terminal-id", TaskID: "worker-terminal-task"}
	type settlement struct {
		change service.VideoRelaySettlement
		result *service.UsageBillingApplyResult
		err    error
	}
	settlements := make(chan settlement, 2)
	start = make(chan struct{})
	for i, tc := range []struct {
		task   *service.VideoRelayTask
		change service.VideoRelaySettlement
	}{{updated, change}, {claim, workerChange}} {
		repo := []service.VideoRelayRepository{repo1, repo2}[i]
		go func() {
			<-start
			_, result, err := repo.Settle(ctx, tc.task, tc.change)
			settlements <- settlement{tc.change, result, err}
		}()
	}
	close(start)
	var winner *service.VideoRelayStatusIDObservation
	for range 2 {
		outcome := <-settlements
		require.NoError(t, outcome.err)
		if outcome.result != nil && outcome.result.Applied {
			require.Nil(t, winner, "exactly one settlement is allowed")
			winner = outcome.change.StatusIDObservation
		}
	}
	require.NotNil(t, winner)
	terminal := fmt.Sprintf(`{"id":{"first":"first-id","latest":%q},"task_id":{"first":"first-task","latest":%q}}`, winner.ID, winner.TaskID)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, terminal)
	assertVideoRelayFunds(t, db2, task, 5, 0, 1)
	late := *accepted
	late.StatusIDObservation = &service.VideoRelayStatusIDObservation{ID: "late-id", TaskID: "late-task"}
	finished, err := repo1.UpdateProgress(ctx, &late, service.VideoRelayStatusInProgress, 20)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayCharged, finished.BillingState)
	require.Equal(t, 100, finished.Progress)
	require.Equal(t, accepted.UpstreamTaskID, finished.UpstreamTaskID)
	require.Equal(t, accepted.UpstreamRequestID, finished.UpstreamRequestID)
	_, result, err = repo1.Settle(ctx, &late, service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed, StatusIDObservation: late.StatusIDObservation})
	require.NoError(t, err)
	require.Nil(t, result)
	assertVideoRelayStatusIDs(t, db2, task.TaskID, terminal)
	assertVideoRelayFunds(t, db2, task, 5, 0, 1)
}

func TestVideoRelayRepoStatusIDsDeletionAndRefund(t *testing.T) {
	ctx := context.Background()
	repo := NewVideoRelayRepository(integrationDB)
	for _, reason := range []string{"upstream_failure", "owner_deleted"} {
		t.Run(reason, func(t *testing.T) {
			task, accepted := newStatusIDAcceptedTask(t, repo)
			observation := &service.VideoRelayStatusIDObservation{ID: "failure-record", TaskID: "failure-provider-task"}
			change := service.VideoRelaySettlement{FailureReason: service.VideoRelayUpstreamFailed, StatusIDObservation: observation}
			want := `{"id":{"first":"failure-record","latest":"failure-record"},"task_id":{"first":"failure-provider-task","latest":"failure-provider-task"}}`
			if reason == "owner_deleted" {
				_, err := integrationDB.ExecContext(ctx, "UPDATE users SET deleted_at=clock_timestamp() WHERE id=$1", task.UserID)
				require.NoError(t, err)
				change.Completed = true
				change.FailureReason = ""
				want = ""
			}
			finished, result, err := repo.Settle(ctx, accepted, change)
			require.NoError(t, err)
			require.NotNil(t, result)
			require.True(t, result.Applied)
			require.Equal(t, service.VideoRelayRefunded, finished.BillingState)
			require.Equal(t, accepted.UpstreamTaskID, finished.UpstreamTaskID)
			require.Nil(t, finished.StatusIDObservation)
			if reason == "owner_deleted" {
				require.Equal(t, service.VideoRelayUserDeleted, finished.FailureReason)
			} else {
				require.Equal(t, service.VideoRelayUpstreamFailed, finished.FailureReason)
			}
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, want)
			assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			_, result, err = repo.Settle(ctx, accepted, service.VideoRelaySettlement{Completed: true, StatusIDObservation: &service.VideoRelayStatusIDObservation{ID: "late-complete"}})
			require.NoError(t, err)
			require.Nil(t, result)
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, want)
			assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
		})
	}
}

func setFixtureVideoStatusProtocol(t *testing.T, task service.VideoRelayTask, value string) {
	t.Helper()
	ctx := context.Background()
	accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	settings, ok := account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	if !ok {
		settings = map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "default_seconds": 5, "max_seconds": 30}
	}
	if value == "" {
		delete(settings, "status_identity")
	} else {
		settings["status_identity"] = value
	}
	account.Credentials[service.OpenAIVideoRelayCredentialsKey] = settings
	require.NoError(t, accounts.Update(ctx, account))
}

func TestVideoRelayRepoStatusIDProtocolRealGateway(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		background bool
		completed  bool
	}{
		{"foreground_charge", false, true}, {"foreground_refund", false, false},
		{"tracker_charge", true, true}, {"tracker_refund", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := newVideoRelayTask(t, 10, 0.5)
			var reply atomic.Value
			reply.Store(`{"id":"stage-id","status":"in_progress","progress":30}`)
			var statuses, downloads, unexpected atomic.Int32
			media := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 8, 8, 8, 8}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Header.Get("Authorization") != "Bearer video-status-id-fixture" {
					unexpected.Add(1)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch {
				case req.Method == http.MethodPost && req.URL.Path == "/v1/videos":
					_, _ = io.WriteString(w, `{"id":"original-query-id","task_id":"original-query-id","status":"queued"}`)
				case req.Method == http.MethodGet && req.URL.Path == "/v1/videos/original-query-id":
					statuses.Add(1)
					_, _ = io.WriteString(w, reply.Load().(string))
				case req.Method == http.MethodGet && req.URL.Path == "/v1/videos/original-query-id/content":
					downloads.Add(1)
					w.Header().Set("Content-Type", "video/mp4")
					_, _ = w.Write(media)
				default:
					unexpected.Add(1)
					http.NotFound(w, req)
				}
			}))
			t.Cleanup(provider.Close)
			setupVideoRelayAuditRoute(t, task, provider.URL, "video-status-id-fixture")
			key, err := NewAPIKeyRepository(testEntClient(t), integrationDB).GetByID(ctx, task.APIKeyID)
			require.NoError(t, err)
			repo := NewVideoRelayRepository(integrationDB)
			router := newVideoRelayAuditRouter(t, integrationDB, repo)
			submit := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"video status protocol","seconds":5,"resolution":"480p"}`)
			require.Equal(t, http.StatusOK, submit.Code, submit.Body.String())
			var accepted struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(submit.Body.Bytes(), &accepted))
			require.True(t, service.ValidVideoRelayTaskID(accepted.ID))
			task.TaskID = accepted.ID
			router.sendAccepted(t, submit)
			path := "/v1/videos/" + task.TaskID
			read := func() *service.VideoRelayTask {
				t.Helper()
				current, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
				require.NoError(t, err)
				require.Equal(t, "original-query-id", current.UpstreamTaskID)
				require.Nil(t, current.StatusIDObservation)
				return current
			}
			getStatus := func(want string) {
				t.Helper()
				rec := videoRelayAuditRequest(router, key.Key, http.MethodGet, path, "")
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var body map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
				require.Equal(t, want, body["status"])
				require.Len(t, body, 11, "customer status contract is unchanged")
				for _, field := range []string{"id", "object", "model", "status", "progress", "created_at", "completed_at", "seconds", "resolution", "error", "billing"} {
					require.Contains(t, body, field)
				}
				for _, forbidden := range []string{"stage-id", "terminal-record", "tracker-stage-task", "original-query-id", "upstream_status_ids"} {
					require.NotContains(t, rec.Body.String(), forbidden)
				}
			}
			track := func() {
				t.Helper()
				makeVideoRelayTaskDue(t, integrationDB, task.TaskID)
				claim, err := repo.ClaimDue(ctx)
				require.NoError(t, err)
				require.NotNil(t, claim)
				require.Equal(t, task.TaskID, claim.TaskID)
				router.tracker.ProcessClaim(ctx, claim)
			}
			original := read()
			getStatus(service.VideoRelayStatusQueued)
			require.Zero(t, read().Progress)
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, "")

			// Enabling the explicit protocol on the already-bound account applies
			// to this in-flight task without changing its original route fingerprints.
			setFixtureVideoStatusProtocol(t, task, service.VideoRelayStatusIdentityPathBound)
			getStatus(service.VideoRelayStatusInProgress)
			require.Equal(t, 30, read().Progress)
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, `{"id":{"first":"stage-id","latest":"stage-id"}}`)
			reply.Store(`{"id":"original-query-id","task_id":"tracker-stage-task","status":"in_progress","progress":75}`)
			track()
			require.Equal(t, 75, read().Progress)
			const stageHistory = `{"id":{"first":"stage-id","latest":"stage-id"},"task_id":{"first":"tracker-stage-task","latest":"tracker-stage-task"}}`
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, stageHistory)
			assertVideoRelayFunds(t, integrationDB, task, 9.5, 0.5, 0)

			// Turning it off restores the original strict response contract, and
			// neither front nor background can add observations for the mismatch.
			setFixtureVideoStatusProtocol(t, task, service.VideoRelayStatusIdentityStrict)
			reply.Store(`{"id":"changed-stage","task_id":"changed-stage-task","status":"in_progress","progress":95}`)
			getStatus(service.VideoRelayStatusInProgress)
			track()
			require.Equal(t, 75, read().Progress)
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, stageHistory)
			setFixtureVideoStatusProtocol(t, task, service.VideoRelayStatusIdentityPathBound)

			// A different owner/Key still cannot read the local task or cause a
			// provider request on its original route. The record IDs are not public IDs.
			foreign := newVideoRelayTask(t, 10, 0.5)
			foreignKey := mustCreateApiKey(t, testEntClient(t), &service.APIKey{
				UserID: foreign.UserID, GroupID: &task.GroupID, Key: "status-foreign-" + task.TaskID,
			})
			before := statuses.Load()
			foreignResp := videoRelayAuditRequest(router, foreignKey.Key, http.MethodGet, path, "")
			require.Equal(t, http.StatusNotFound, foreignResp.Code)
			require.Equal(t, before, statuses.Load())
			if tc.name == "foreground_charge" {
				sameUserOtherKey := mustCreateApiKey(t, testEntClient(t), &service.APIKey{
					UserID: task.UserID, GroupID: &task.GroupID, Key: "status-other-key-" + task.TaskID,
				})
				otherResp := videoRelayAuditRequest(router, sameUserOtherKey.Key, http.MethodGet, path, "")
				require.Equal(t, http.StatusNotFound, otherResp.Code)
				require.Equal(t, before, statuses.Load())
				// The selected protocol must not permit another route or credential.
				accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
				account, err := accounts.GetByID(ctx, task.AccountID)
				require.NoError(t, err)
				originalURL := account.Credentials["base_url"]
				account.Credentials["base_url"] = provider.URL + "/changed-path"
				require.NoError(t, accounts.Update(ctx, account))
				getStatus(service.VideoRelayStatusInProgress)
				track()
				require.Equal(t, before, statuses.Load())
				require.Zero(t, unexpected.Load())
				assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, stageHistory)
				account.Credentials["base_url"] = originalURL
				require.NoError(t, accounts.Update(ctx, account))
			}

			terminalStatus := service.VideoRelayStatusFailed
			terminalState := service.VideoRelayRefunded
			if tc.completed {
				terminalStatus = service.VideoRelayStatusCompleted
				terminalState = service.VideoRelayCharged
			}
			reply.Store(fmt.Sprintf(`{"id":"terminal-record-id","task_id":"terminal-record-task","status":%q}`, terminalStatus))
			if tc.background {
				track()
			} else {
				getStatus(terminalStatus)
			}
			current := read()
			require.Equal(t, terminalState, current.BillingState)
			require.Equal(t, terminalStatus, current.Status)
			require.Equal(t, original.UpstreamRequestID, current.UpstreamRequestID)
			require.Equal(t, original.SiteFingerprint, current.SiteFingerprint)
			require.Equal(t, original.CredentialFingerprint, current.CredentialFingerprint)
			require.Equal(t, original.RouteFingerprint, current.RouteFingerprint)
			const terminalHistory = `{"id":{"first":"stage-id","latest":"terminal-record-id"},"task_id":{"first":"tracker-stage-task","latest":"terminal-record-task"}}`
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, terminalHistory)
			before = statuses.Load()
			getStatus(terminalStatus)
			require.Equal(t, before, statuses.Load(), "settled tasks do not make another status request")
			if tc.completed {
				content := videoRelayAuditRequest(router, key.Key, http.MethodGet, path+"/content", "")
				require.Equal(t, http.StatusOK, content.Code, content.Body.String())
				require.Equal(t, media, content.Body.Bytes())
				require.EqualValues(t, 1, downloads.Load())
				assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)
			} else {
				require.Zero(t, downloads.Load())
				require.Equal(t, service.VideoRelayUpstreamFailed, current.FailureReason)
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			}
			list := videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos", "")
			require.Equal(t, http.StatusOK, list.Code, list.Body.String())
			require.Contains(t, list.Body.String(), task.TaskID)
			for _, forbidden := range []string{"stage-id", "terminal-record", "tracker-stage-task", "original-query-id", "upstream_status_ids"} {
				require.NotContains(t, list.Body.String(), forbidden)
			}
			if tc.name == "foreground_charge" {
				// Also verify the existing owner's web history projection.
				token, _, _ := registerVideoListJWT(t, router, repo)
				web := videoRelayAuditRequest(router, token(task.UserID), http.MethodGet, "/api/v1/user/video-tasks?view=all", "")
				require.Equal(t, http.StatusOK, web.Code, web.Body.String())
				require.Contains(t, web.Body.String(), task.TaskID)
				for _, forbidden := range []string{"stage-id", "terminal-record", "tracker-stage-task", "original-query-id", "upstream_status_ids"} {
					require.NotContains(t, web.Body.String(), forbidden)
				}
			}
			items, total, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID}, 0, 1)
			require.NoError(t, err)
			require.EqualValues(t, 1, total)
			require.Len(t, items, 1)
			require.Equal(t, "original-query-id", items[0].UpstreamTaskID)
			projected, err := json.Marshal(items[0].UpstreamStatusIDs)
			require.NoError(t, err)
			require.JSONEq(t, terminalHistory, string(projected))
			require.Zero(t, unexpected.Load(), "only the original authorized submission number may form an upstream path")
		})
	}
}

type statusIDLateUpstream struct {
	service.HTTPUpstream
	started chan struct{}
	calls   atomic.Int32
}

func (f *statusIDLateUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.Path != "/v1/videos/tracking-fixture-video" {
		return nil, fmt.Errorf("unexpected status fixture path")
	}
	f.calls.Add(1)
	close(f.started)
	<-req.Context().Done()
	// Simulate a dependency which returns a valid response only after its
	// request's deadline. The tracker must use the existing deadline guard.
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"late-record","task_id":"late-task","status":"completed"}`))}, nil
}

func TestVideoRelayRepoStatusIDsTrackingDeadline(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		late    bool
		cancel  bool
		timeout bool
		held    bool
		wantIDs string
	}{
		{name: "valid_nonterminal_final_check", body: `{"id":"final-progress-id","task_id":"final-progress-task","status":"in_progress","progress":95}`,
			wantIDs: `{"id":{"first":"final-progress-id","latest":"final-progress-id"},"task_id":{"first":"final-progress-task","latest":"final-progress-task"}}`},
		{name: "unknown_status_final_check", body: `{"id":"unknown-id","status":"not-a-status"}`},
		{name: "invalid_identifier_final_check", body: `{"id":"bad/path","task_id":"unused-final-task","status":"completed"}`},
		{name: "late_child_read", late: true},
		{name: "parent_cancellation", late: true, cancel: true, held: true},
		{name: "parent_work_deadline", late: true, timeout: true, held: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads, logs atomic.Int32
			var chargeLog atomic.Value
			chargeLog.Store(`{"success":true,"data":[]}`)
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method == http.MethodGet && req.URL.Path == "/api/log/token" {
					logs.Add(1)
					_, _ = io.WriteString(w, chargeLog.Load().(string))
					return
				}
				if req.Method != http.MethodGet || req.URL.Path != "/v1/videos/tracking-fixture-video" {
					http.NotFound(w, req)
					return
				}
				reads.Add(1)
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(provider.Close)
			late := &statusIDLateUpstream{started: make(chan struct{})}
			options := trackingVideoRelayFixtureOptions{}
			if tc.late {
				options.upstream = late
			}
			task, repo, tracker := newTrackingVideoRelayFixture(t, provider.URL, 5*time.Hour+time.Minute, options)
			setFixtureVideoStatusProtocol(t, task, service.VideoRelayStatusIdentityPathBound)
			claim, err := repo.ClaimDue(context.Background())
			require.NoError(t, err)
			require.NotNil(t, claim)
			require.Equal(t, task.TaskID, claim.TaskID)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.timeout {
				// Parent's shorter deadline also bounds the work context.
				bounded, stop := context.WithTimeout(ctx, 5*time.Second)
				defer stop()
				ctx = bounded
			}
			if tc.cancel {
				go func() {
					select {
					case <-late.started:
					case <-ctx.Done():
					}
					cancel()
				}()
			}
			tracker.ProcessClaim(ctx, claim)
			if tc.late {
				require.EqualValues(t, 1, late.calls.Load())
				require.Zero(t, reads.Load())
			} else {
				require.EqualValues(t, 1, reads.Load())
			}
			current, err := repo.Get(context.Background(), task.TaskID, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, claim.UpstreamTaskID, current.UpstreamTaskID)
			require.Nil(t, current.StatusIDObservation)
			if tc.held {
				require.Equal(t, service.VideoRelayHeld, current.BillingState)
				require.NotNil(t, current.NextCheckAt)
				require.Equal(t, claim.NextCheckAt, current.NextCheckAt)
				assertVideoRelayFunds(t, integrationDB, task, 5, 5, 0)
			} else {
				require.Equal(t, service.VideoRelayRefunded, current.BillingState)
				require.Equal(t, service.VideoRelayTrackingExpired, current.FailureReason)
				require.Nil(t, current.NextCheckAt)
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			}
			assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, tc.wantIDs)
			if tc.name == "valid_nonterminal_final_check" {
				// The original manual charge check must not match consumption on
				// a status-only identifier. These observations are diagnostic only.
				accounts := NewAccountRepository(testEntClient(t), integrationDB, nil)
				gateway := newTrackingVideoRelayFixtureGateway(t, accounts, trackingVideoRelayFixtureOptions{})
				relay := service.NewVideoRelayService(repo, gateway, nil)
				chargeLog.Store(fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":0,"model_name":%q,"other":{"task_id":"final-progress-task","request_path":"/v1/videos"}}]}`, task.UpstreamModel))
				unmatched, err := relay.CheckUpstreamCharge(context.Background(), task.TaskID)
				require.NoError(t, err)
				require.Equal(t, "no_record", unmatched.Outcome)
				require.True(t, unmatched.Risk)
				chargeLog.Store(fmt.Sprintf(`{"success":true,"data":[{"type":2,"quota":0,"request_id":%q,"model_name":%q,"other":{"task_id":%q,"request_path":"/v1/videos"}}]}`, current.UpstreamRequestID, task.UpstreamModel, current.UpstreamTaskID))
				matched, err := relay.CheckUpstreamCharge(context.Background(), task.TaskID)
				require.NoError(t, err)
				require.Equal(t, "confirmed", matched.Outcome)
				require.False(t, matched.Risk)
				snapshot, err := repo.GetAdminChargeCheck(context.Background(), task.TaskID)
				require.NoError(t, err)
				require.NotNil(t, snapshot.Evidence)
				require.Equal(t, current.UpstreamTaskID, snapshot.Evidence.TaskID)
				require.Equal(t, current.UpstreamRequestID, snapshot.Evidence.RequestID)
				require.EqualValues(t, 2, logs.Load())
				assertVideoRelayStatusIDs(t, integrationDB, task.TaskID, tc.wantIDs)
				assertVideoRelayFunds(t, integrationDB, task, 10, 0, 0)
			}
		})
	}
}
