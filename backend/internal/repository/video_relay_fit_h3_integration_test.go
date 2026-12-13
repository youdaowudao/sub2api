//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// One account, two model formats. Change the configuration while an old
// order is waiting, then verify both the provider wire body and the ledger.
func TestVideoRelayFitH3SharesOrdinaryAccount(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 0)
	const base = "minimax H3-self"
	const link = "https://example.invalid/one.png"
	var posts atomic.Int32
	bodies := make(chan map[string]any, 4)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			seq := posts.Add(1)
			bodies <- body
			_, _ = fmt.Fprintf(w, `{"id":"fixture-h3-%d","status":"queued"}`, seq)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/fixture-h3-2/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 1, 'i', 's', 'o', 'm', 'm', 'p', '4', '2', 0, 0, 0, 12, 'm', 'd', 'a', 't', 1, 2, 3, 4})
		case r.Method == http.MethodGet && (r.URL.Path == "/v1/videos/fixture-h3-1" || r.URL.Path == "/v1/videos/fixture-h3-2"):
			_, _ = fmt.Fprintf(w, `{"id":"%s","status":"completed"}`, r.URL.Path[len("/v1/videos/"):])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "synthetic-format-fixture")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	groups := NewGroupRepository(client, integrationDB)
	group, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	price := 0.2
	group.ModelPricing = append(group.ModelPricing, service.ChannelModelPricing{Platform: service.PlatformOpenAI, Models: []string{"new-public"}, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{Resolution: "768p", MinSeconds: 5, MaxSeconds: 15, Price: &price, Unit: service.VideoRelayPricePerSecond}}})
	require.NoError(t, groups.Update(ctx, group))
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	before := newVideoRelayAuditRouter(t, integrationDB, repo)
	pending := videoRelayAuditRequest(before, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"legacy","seconds":5,"resolution":"480p"}`)
	legacyID := inlineAcceptedID(t, pending)
	a, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	a.Credentials["model_mapping"].(map[string]any)["new-public"] = base
	root := a.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	cost := 0.08
	root["model_overrides"] = map[string]any{base: map[string]any{
		"reference_format": "fit_h3", "resolutions": []string{"480p", "768p"}, "max_seconds": 15,
		"reference_limits": map[string]any{"max_images": 9, "max_total": 9, "reference_resolutions": []string{"480p", "768p"}},
		"cost_rules":       []service.VideoRelayPriceRule{{Resolution: "768p", MinSeconds: 5, MaxSeconds: 15, Price: &cost, Unit: service.VideoRelayPricePerSecond}},
	}}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(a.Platform, a.Type, a.Credentials))
	require.NoError(t, accounts.Update(ctx, a))
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	h.sendAccepted(t, pending)
	require.Len(t, bodies, 1)
	require.Equal(t, map[string]any{"model": task.UpstreamModel, "prompt": "legacy", "seconds": "5", "resolution": "480p"}, <-bodies)
	status := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+legacyID, "")
	require.Equal(t, http.StatusOK, status.Code, status.Body.String())
	old, err := repo.Get(ctx, legacyID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayCharged, old.BillingState)
	assertVideoRelayFunds(t, integrationDB, *old, 9.5, 0, 1)

	for _, fields := range []string{`"seconds":5`, `"seconds":5,"aspect_ratio":"1:1"`, `"seconds":16,"aspect_ratio":"16:9"`, `"seconds":4,"aspect_ratio":"16:9"`, `"seconds":5,"aspect_ratio":"9:16","videos":["https://example.invalid/a"]`} {
		bad := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", `{"model":"new-public","prompt":"invalid","resolution":"768p",`+fields+`}`)
		require.Equal(t, http.StatusBadRequest, bad.Code, bad.Body.String())
	}
	var count int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&count))
	require.Equal(t, 1, count)
	require.EqualValues(t, 1, posts.Load())

	const request = `{"model":"new-public","prompt":"scene","seconds":"5","resolution":"768p","aspect_ratio":"9:16","images":["` + link + `"]}`
	accepted := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request)
	id := inlineAcceptedID(t, accepted)
	current, err := repo.Get(ctx, id, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, a.ID, current.AccountID)
	require.False(t, current.HasDynamicBilling())
	require.Equal(t, "768p", current.Resolution)
	require.NotNil(t, current.UpstreamCost)
	require.InDelta(t, 0.4, *current.UpstreamCost, 1e-8)
	assertVideoRelayFunds(t, integrationDB, *current, 8.5, 1, 0)
	// Release the first lease without sending. The next claim must recover
	// the selected format from storage and submit exactly once.
	claim, err := h.queue.ClaimQueue(ctx)
	require.NoError(t, err)
	require.NotNil(t, claim)
	require.Equal(t, id, claim.TaskID)
	require.Contains(t, string(claim.QueuedPayload), `"fit_h3"`)
	require.NoError(t, h.queue.FinishQueue(ctx, claim, 0, false))
	require.EqualValues(t, 1, posts.Load())
	h.sendAccepted(t, accepted)
	require.Len(t, bodies, 1)
	require.Equal(t, map[string]any{"model": base, "prompt": "scene", "duration": float64(5), "resolution": "768p竖", "ref_image_0": link}, <-bodies)
	status = videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id, "")
	require.Equal(t, http.StatusOK, status.Code, status.Body.String())
	content := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id+"/content", "")
	require.Equal(t, http.StatusOK, content.Code, content.Body.String())
	assertVideoRelayFunds(t, integrationDB, *current, 8.5, 0, 1)

	// A pending H3 request must not be sent using a different format.
	pending = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request)
	id = inlineAcceptedID(t, pending)
	a, err = accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	root = a.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	delete(root["model_overrides"].(map[string]any)[base].(map[string]any), "reference_format")
	require.NoError(t, accounts.Update(ctx, a))
	h.sendAccepted(t, pending)
	current, err = repo.Get(ctx, id, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, current.BillingState)
	require.Nil(t, current.SentAt)
	assertVideoRelayFunds(t, integrationDB, *current, 8.5, 0, 0)
	require.EqualValues(t, 2, posts.Load())
}
