//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayUserDownloadRealOwnedHistory(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0.5)
	const providerID = "completed-user-video-fixture"
	clip := []byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	var mode atomic.Value
	mode.Store("normal")
	var contentCalls, statusCalls, redirectCalls atomic.Int32
	received := make(chan http.Header, 30)
	cancelled := make(chan struct{}, 1)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/videos":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": providerID, "status": "queued"})
		case "/v1/videos/" + providerID:
			statusCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"id": providerID, "status": "completed", "delivery_status": "ready", "model": task.UpstreamModel})
		case "/v1/videos/" + providerID + "/content":
			contentCalls.Add(1)
			received <- r.Header.Clone()
			switch mode.Load().(string) {
			case "invalid":
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, "private fixture reply")
				return
			case "encoded":
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(clip)
				return
			case "redirect":
				http.Redirect(w, r, "/unavailable", http.StatusFound)
				return
			case "unauthorized":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(w, `{"error":{"message":"private provider failure"}}`)
				return
			case "stream":
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Content-Length", strconv.Itoa(128*1024))
				// Send enough bytes to exceed the downstream HTTP write buffer before
				// waiting for cancellation. A tiny prefix alone could remain buffered.
				prefix := make([]byte, 64*1024)
				copy(prefix, clip)
				_, _ = w.Write(prefix)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				cancelled <- struct{}{}
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			switch r.Header.Get("Range") {
			case "bytes=0-11":
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-11/%d", len(clip)))
				w.Header().Set("Content-Length", "12")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(clip[:12])
			case "bytes=1000-":
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(clip)))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			default:
				w.Header().Set("Content-Length", strconv.Itoa(len(clip)))
				_, _ = w.Write(clip)
			}
		case "/unavailable":
			redirectCalls.Add(1)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "fixture-provider-key")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Concurrency = 1 // A subsequent download must acquire the very same single slot.
	account.Credentials["header_override_enabled"] = true
	account.Credentials["header_overrides"] = map[string]any{"x-fixture-user": "{{user_id}}", "x-fixture-key": "{{api_key_id}}", "x-fixture-group": "{{group_id}}"}
	require.NoError(t, accounts.Update(ctx, account))
	keys := NewAPIKeyRepository(client, integrationDB)
	key, err := keys.GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	same := mustCreateApiKey(t, client, &service.APIKey{UserID: task.UserID, GroupID: &task.GroupID})
	other := newVideoRelayTask(t, 10, 0)
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	accepted := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"480p"}`)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(accepted.Body.Bytes(), &created))
	require.True(t, service.ValidVideoRelayTaskID(created.ID))
	task.TaskID = created.ID
	router.sendAccepted(t, accepted)
	apiPath := "/v1/videos/" + task.TaskID
	require.Equal(t, http.StatusOK, videoRelayAuditRequest(router, key.Key, http.MethodGet, apiPath, "").Code)
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)
	require.Equal(t, http.StatusNotFound, videoRelayAuditRequest(router, same.Key, http.MethodGet, apiPath+"/content", "").Code)
	require.Zero(t, contentCalls.Load())

	token, _, _ := registerVideoListJWT(t, router, repo)
	ownerToken := token(task.UserID)
	path := "/api/v1/user/video-tasks/" + task.TaskID + "/content"
	request := func(token, path, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	require.Equal(t, http.StatusNotFound, request(token(other.UserID), path, "").Code)
	require.Equal(t, http.StatusNotFound, request(ownerToken, "/api/v1/user/video-tasks/invalid/content", "").Code)
	require.Equal(t, http.StatusUnauthorized, request("invalid", path, "").Code)
	require.Zero(t, contentCalls.Load())
	for _, st := range []videoListFixtureState{
		{status: "submitting", billing: "held", amount: "0", created: time.Now()},
		{status: "failed", billing: "refunded", amount: "0", created: time.Now()},
		{status: "completed", billing: "charged", amount: "0", created: time.Now()},
	} {
		invalid := task
		invalid.TaskID = videoRelayFixtureID()
		insertVideoListFixture(t, invalid, st)
		require.Equal(t, http.StatusConflict, request(ownerToken, "/api/v1/user/video-tasks/"+invalid.TaskID+"/content", "").Code)
	}
	require.Zero(t, contentCalls.Load())
	require.NoError(t, keys.Delete(ctx, key.ID))
	full := request(ownerToken, path, "")
	require.Equal(t, http.StatusOK, full.Code, full.Body.String())
	require.Equal(t, clip, full.Body.Bytes())
	require.Equal(t, "video/mp4", full.Header().Get("Content-Type"))
	require.Equal(t, "private, no-store", full.Header().Get("Cache-Control"))
	require.Contains(t, full.Header().Get("Content-Disposition"), task.TaskID+".mp4")
	headers := <-received
	require.Equal(t, fmt.Sprint(task.UserID), headers.Get("x-fixture-user"))
	require.Equal(t, fmt.Sprint(task.APIKeyID), headers.Get("x-fixture-key"))
	require.Equal(t, fmt.Sprint(task.GroupID), headers.Get("x-fixture-group"))
	require.Equal(t, "Bearer fixture-provider-key", headers.Get("Authorization"))
	require.Equal(t, "identity", headers.Get("Accept-Encoding"))
	partial := request(ownerToken, path, "bytes=0-11")
	require.Equal(t, http.StatusPartialContent, partial.Code)
	require.Equal(t, clip[:12], partial.Body.Bytes())
	require.Equal(t, "bytes 0-11/24", partial.Header().Get("Content-Range"))
	badRange := request(ownerToken, path, "bytes=1000-")
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, badRange.Code)
	require.Equal(t, "bytes */24", badRange.Header().Get("Content-Range"))
	before := contentCalls.Load()
	require.Equal(t, http.StatusRequestedRangeNotSatisfiable, request(ownerToken, path, "bytes=0-1,3-5").Code)
	require.Equal(t, before, contentCalls.Load())

	mode.Store("stream")
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	cancelCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cancelCtx, http.MethodGet, server.URL+path, nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+ownerToken)
	resp, err := server.Client().Do(req)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	prefix := make([]byte, 12)
	_, err = io.ReadFull(resp.Body, prefix)
	require.NoError(t, err)
	cancel()
	require.NoError(t, resp.Body.Close())
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not observe cancellation")
	}
	mode.Store("normal")
	require.Eventually(t, func() bool { return request(ownerToken, path, "").Code == http.StatusOK }, 5*time.Second, 50*time.Millisecond, "original slot was not released")

	for _, bad := range []string{"invalid", "encoded", "redirect", "unauthorized"} {
		mode.Store(bad)
		result := request(ownerToken, path, "")
		require.Equal(t, http.StatusBadGateway, result.Code, result.Body.String())
		require.NotContains(t, result.Body.String(), "private")
		require.Empty(t, result.Header().Get("Content-Disposition"))
	}
	require.Zero(t, redirectCalls.Load())
	require.EqualValues(t, 1, statusCalls.Load())
	before = contentCalls.Load()
	// A changed original route is not replaced with another account or used to
	// fetch a file from a different provider.
	account, err = accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials["base_url"] = provider.URL + "/changed"
	require.NoError(t, accounts.Update(ctx, account))
	require.Equal(t, http.StatusBadGateway, request(ownerToken, path, "").Code)
	require.Equal(t, before, contentCalls.Load())
	assertVideoRelayFunds(t, integrationDB, task, 9.5, 0, 1)
}
