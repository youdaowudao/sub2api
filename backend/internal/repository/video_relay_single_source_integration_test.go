//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoRelaySingleSourceURLRealGateway(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 30, 0)
	const sourceURL = "https://example.invalid/source.mp4?X-Amz-Signature=synthetic%2Fvalue&part=1"
	const editOne = "video-public"
	const editTwo = "second-public"
	const normal = "normal-video"
	const muse = "legacy-muse"
	const unpriced = "unpriced-source"
	const hidden = "hidden-source"
	const mode = "single_video_url"
	models := map[string]any{editOne: task.UpstreamModel, editTwo: "fixture-by-item", normal: "fixture-normal", muse: "fixture-muse", unpriced: task.UpstreamModel, hidden: task.UpstreamModel}
	var posts, statusReads, downloads, unexpected atomic.Int32
	bodies := make(chan map[string]any, 8)
	getPaths := make(chan string, 16)
	// The entire fixture payload, not merely its ftyp prefix, must reach the client.
	media := append([]byte{0, 0, 0, 24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 0, 1, 'i', 's', 'o', 'm', 'm', 'p', '4', '2'}, []byte{0, 0, 0, 12, 'm', 'd', 'a', 't', 1, 2, 3, 4}...)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer single-source-fixture" {
			unexpected.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				unexpected.Add(1)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			n := posts.Add(1)
			bodies <- body
			if body["prompt"] == "cannot read source" {
				_, _ = fmt.Fprintf(w, `{"id":"single-source-%d","status":"failed","error":{"message":"The reference material could not be retrieved: %s"}}`, n, sourceURL)
			} else {
				_, _ = fmt.Fprintf(w, `{"id":"single-source-%d","status":"queued"}`, n)
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/videos/single-source-"):
			getPaths <- r.URL.Path
			if strings.HasSuffix(r.URL.Path, "/content") {
				downloads.Add(1)
				w.Header().Set("Content-Type", "video/mp4")
				_, _ = w.Write(media)
			} else {
				statusReads.Add(1)
				_, _ = w.Write([]byte(`{"id":"different-status-record","status":"completed"}`))
			}
		default:
			unexpected.Add(1)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "single-source-fixture")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials["model_mapping"] = models
	account.Credentials["openai_capabilities"] = []any{"videos", "chat_completions", "media_multi_endpoint"}
	limited := func() map[string]any {
		return map[string]any{"max_videos": 1, "max_total": 1, "require_image_or_video": true, "reference_resolutions": []string{"720p"}}
	}
	costRule := func(price float64, unit string, ref bool) []service.VideoRelayPriceRule {
		return []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 5, Unit: unit, Price: &price, HasReferenceVideo: ref}}
	}
	settings := map[string]any{
		"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5,
		"reference_format": service.VideoRelayReferenceFrames, "status_identity": service.VideoRelayStatusIdentityPathBound,
		"reference_limits": map[string]any{"max_images": 1, "max_total": 2, "allow_first_frame": true, "allow_last_frame": true, "reference_resolutions": []string{"720p"}},
		"model_overrides": map[string]any{
			task.UpstreamModel: map[string]any{"reference_format": mode, "reference_limits": limited(), "cost_rules": costRule(0.22, service.VideoRelayPricePerSecond, true)},
			"fixture-by-item":  map[string]any{"reference_format": mode, "reference_limits": limited(), "cost_rules": costRule(0.65, service.VideoRelayPricePerItem, true)},
			"fixture-normal":   map[string]any{"reference_limits": map[string]any{}, "cost_rules": costRule(0.19, service.VideoRelayPricePerSecond, false)},
			"fixture-muse":     map[string]any{"cost_rules": costRule(0.6, service.VideoRelayPricePerItem, false)},
		},
	}
	account.Credentials[service.OpenAIVideoRelayCredentialsKey] = settings
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	groups := NewGroupRepository(client, integrationDB)
	group, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	group.VideoRateMultiplier = 2
	group.ModelAllowlist = service.GroupModelAllowlist{Enabled: true, Models: []string{editOne, editTwo, normal, muse, unpriced}}
	priceCard := func(name string, price float64, unit string, ref bool) service.ChannelModelPricing {
		return service.ChannelModelPricing{Platform: service.PlatformOpenAI, Models: []string{name}, BillingMode: service.BillingModeVideo, VideoRules: costRule(price, unit, ref)}
	}
	group.ModelPricing = []service.ChannelModelPricing{
		priceCard(editOne, 0.66, service.VideoRelayPricePerSecond, true),
		priceCard(editTwo, 1.95, service.VideoRelayPricePerItem, true),
		priceCard(normal, 0.57, service.VideoRelayPricePerSecond, false),
		priceCard(muse, 1.2, service.VideoRelayPricePerItem, false),
		priceCard(unpriced, 0.1, service.VideoRelayPricePerItem, false),
		priceCard(hidden, 0.66, service.VideoRelayPricePerSecond, true),
	}
	require.NoError(t, groups.Update(ctx, group))
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	repo := NewVideoRelayRepository(integrationDB)
	h := newVideoRelayAuditRouter(t, integrationDB, repo)
	catalogue := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/models", "")
	require.Equal(t, http.StatusOK, catalogue.Code, catalogue.Body.String())
	var catalog struct {
		Data []struct {
			ID    string                  `json:"id"`
			Video *service.VideoModelSpec `json:"video"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(catalogue.Body.Bytes(), &catalog))
	sourceModels := 0
	for _, m := range catalog.Data {
		require.NotEqual(t, hidden, m.ID)
		if m.ID == unpriced && m.Video != nil {
			require.Empty(t, m.Video.Combinations)
		}
		if m.ID == editOne || m.ID == editTwo {
			sourceModels++
			require.NotNil(t, m.Video)
			require.NotEmpty(t, m.Video.Combinations)
			for _, c := range m.Video.Combinations {
				require.Equal(t, 1, c.References.MinVideos)
				require.NotNil(t, c.References.MaxVideos)
				require.Equal(t, 1, *c.References.MaxVideos)
			}
		}
	}
	require.Equal(t, 2, sourceModels)

	request := func(model, prompt string, refs map[string]any) string {
		t.Helper()
		b := map[string]any{"model": model, "prompt": prompt, "seconds": 5, "resolution": "720p", "aspect_ratio": "16:9"}
		for k, v := range refs {
			b[k] = v
		}
		raw, err := json.Marshal(b)
		require.NoError(t, err)
		return string(raw)
	}
	source := map[string]any{"videos": []string{sourceURL}}
	for _, invalid := range []map[string]any{
		nil, {"videos": []string{sourceURL, sourceURL}},
		{"videos": []string{sourceURL}, "images": []string{"https://example.invalid/image"}},
		{"videos": []string{"data:video/mp4;base64,YQ=="}},
		{"video_url": sourceURL},
	} {
		response := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(editOne, "bad", invalid))
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
		require.NotContains(t, response.Body.String(), "synthetic%2Fvalue")
	}
	unpricedResponse := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(unpriced, "bad price", source))
	require.Equal(t, http.StatusBadRequest, unpricedResponse.Code, unpricedResponse.Body.String())
	deniedModel := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(hidden, "not open", source))
	require.Equal(t, http.StatusNotFound, deniedModel.Code, deniedModel.Body.String())
	var orders int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&orders))
	require.Zero(t, orders)
	require.Zero(t, posts.Load())
	assertVideoRelayFunds(t, integrationDB, task, 30, 0, 0)

	type testCase struct {
		model       string
		refs        map[string]any
		total, cost float64
		format      string
	}
	cases := []testCase{
		{editOne, source, 3.3, 1.1, mode},
		{editTwo, source, 1.95, .65, mode},
		{normal, nil, 2.85, .95, service.VideoRelayReferenceFrames},
		{muse, map[string]any{"first_frame": "https://example.invalid/first.png", "last_frame": "https://example.invalid/last.png"}, 1.2, .6, service.VideoRelayReferenceFrames},
	}
	balance := 30.0
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			response := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(tc.model, "edit", tc.refs))
			id := inlineAcceptedID(t, response)
			current, err := repo.Get(ctx, id, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, service.VideoRelayHeld, current.BillingState)
			require.Equal(t, 5, current.Seconds)
			require.InDelta(t, tc.total, current.TotalCost, 1e-8)
			require.InDelta(t, tc.total*2, current.HoldAmount, 1e-8)
			require.NotNil(t, current.UpstreamCost)
			require.InDelta(t, tc.cost, *current.UpstreamCost, 1e-8)
			var manifest struct {
				Format string `json:"reference_format"`
			}
			claim, err := h.queue.ClaimQueue(ctx)
			require.NoError(t, err)
			require.NotNil(t, claim)
			require.Equal(t, id, claim.TaskID)
			require.NoError(t, json.Unmarshal(claim.QueuedPayload, &manifest))
			require.Equal(t, tc.format, manifest.Format)
			require.Zero(t, claim.QueuedInlineLength)
			assertVideoRelayFunds(t, integrationDB, *current, balance-tc.total*2, tc.total*2, 0)
			if tc.model == editOne {
				// Current config changes do not mutate the admitted price, cost,
				// or route. This mapping edit is unrelated to the queued model.
				// Cleanup executes only after this subtest has fully settled and
				// asserted the original amounts, before the next admission.
				t.Cleanup(func() {
					require.NoError(t, groups.Update(ctx, group))
					require.NoError(t, accounts.Update(ctx, account))
				})
				changedGroup, e := groups.GetByID(ctx, task.GroupID)
				require.NoError(t, e)
				changedGroup.VideoRateMultiplier = 3
				changedGroup.ModelPricing[0] = priceCard(editOne, 2, service.VideoRelayPricePerSecond, true)
				require.NoError(t, groups.Update(ctx, changedGroup))
				changedAccount, e := accounts.GetByID(ctx, task.AccountID)
				require.NoError(t, e)
				changedAccount.Credentials["model_mapping"].(map[string]any)["unrelated-model"] = "unrelated-fixture"
				changedSettings := changedAccount.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
				changedSettings["model_overrides"].(map[string]any)[task.UpstreamModel].(map[string]any)["cost_rules"] = costRule(0.9, service.VideoRelayPricePerSecond, true)
				require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(changedAccount.Platform, changedAccount.Type, changedAccount.Credentials))
				require.NoError(t, accounts.Update(ctx, changedAccount))
			}
			h.tracker.ProcessQueueClaim(ctx, claim)
			require.Len(t, bodies, 1)
			wire := <-bodies
			require.Equal(t, models[tc.model], wire["model"])
			require.Equal(t, "5", wire["seconds"])
			require.Equal(t, "720p", wire["resolution"])
			if tc.format == mode {
				require.Equal(t, sourceURL, wire["video_url"])
				for _, field := range []string{"videos", "images", "audios", "image", "last_frame", "reference_images"} {
					require.NotContains(t, wire, field)
				}
			} else {
				require.NotContains(t, wire, "video_url")
				if tc.model == muse {
					require.Equal(t, tc.refs["first_frame"], wire["image"])
					require.Equal(t, tc.refs["last_frame"], wire["last_frame"])
				}
			}
			expectedOriginal := fmt.Sprintf("single-source-%d", posts.Load())
			current, err = repo.Get(ctx, id, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, expectedOriginal, current.UpstreamTaskID)
			status := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id, "")
			require.Equal(t, http.StatusOK, status.Code, status.Body.String())
			require.NotContains(t, status.Body.String(), "different-status-record")
			require.Len(t, getPaths, 1)
			require.Equal(t, "/v1/videos/"+expectedOriginal, <-getPaths)
			current, err = repo.Get(ctx, id, task.UserID, task.APIKeyID)
			require.NoError(t, err)
			require.Equal(t, expectedOriginal, current.UpstreamTaskID)
			require.Equal(t, service.VideoRelayCharged, current.BillingState)
			require.InDelta(t, tc.total, current.TotalCost, 1e-8)
			require.InDelta(t, tc.total*2, current.HoldAmount, 1e-8)
			require.Equal(t, 2.0, current.RateMultiplier)
			require.NotNil(t, current.UpstreamCost)
			require.InDelta(t, tc.cost, *current.UpstreamCost, 1e-8)
			balance -= tc.total * 2
			assertVideoRelayFunds(t, integrationDB, *current, balance, 0, 1)
			var logSeconds, logVideos int
			var logCost, logTotal, logActual, logRate float64
			require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT video_duration_seconds, video_count, account_stats_cost, total_cost, actual_cost, rate_multiplier FROM usage_logs WHERE request_id=$1 AND api_key_id=$2`, current.UsageRequestID(), current.APIKeyID).Scan(&logSeconds, &logVideos, &logCost, &logTotal, &logActual, &logRate))
			require.Equal(t, 5, logSeconds)
			require.Equal(t, 1, logVideos)
			require.InDelta(t, tc.cost, logCost, 1e-8)
			require.InDelta(t, tc.total, logTotal, 1e-8)
			require.InDelta(t, tc.total*2, logActual, 1e-8)
			require.InDelta(t, 2, logRate, 1e-8)
			if tc.model != muse {
				content := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id+"/content", "")
				require.Equal(t, http.StatusOK, content.Code, content.Body.String())
				require.Equal(t, media, content.Body.Bytes())
				require.Equal(t, sha256.Sum256(media), sha256.Sum256(content.Body.Bytes()))
				require.Len(t, getPaths, 1)
				require.Equal(t, "/v1/videos/"+expectedOriginal+"/content", <-getPaths)
			}
			prior := statusReads.Load()
			repeatStatus := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id, "")
			require.Equal(t, http.StatusOK, repeatStatus.Code)
			require.Equal(t, prior, statusReads.Load())
			require.Empty(t, getPaths)
			assertVideoRelayFunds(t, integrationDB, *current, balance, 0, 1)
			if tc.model == editOne {
				foreign := newVideoRelayTask(t, 10, 0)
				foreignKey := mustCreateApiKey(t, client, &service.APIKey{UserID: foreign.UserID, GroupID: &task.GroupID, Key: "other-" + id})
				before := downloads.Load()
				denied := videoRelayAuditRequest(h, foreignKey.Key, http.MethodGet, "/v1/videos/"+id+"/content", "")
				require.Equal(t, http.StatusNotFound, denied.Code)
				require.Equal(t, before, downloads.Load())
			}
		})
	}
	require.EqualValues(t, len(cases), posts.Load())
	require.EqualValues(t, 3, downloads.Load())
	require.EqualValues(t, len(cases), statusReads.Load())
	require.Empty(t, getPaths)

	// Provider rejection remains a normal refund; no new transfer/retry mechanism.
	response := videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(editTwo, "cannot read source", source))
	id := inlineAcceptedID(t, response)
	h.sendAccepted(t, response)
	require.Len(t, bodies, 1)
	<-bodies
	refunded, err := repo.Get(ctx, id, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, refunded.BillingState)
	assertVideoRelayFunds(t, integrationDB, *refunded, balance, 0, 0)
	status := videoRelayAuditRequest(h, key.Key, http.MethodGet, "/v1/videos/"+id, "")
	require.NotContains(t, status.Body.String(), "synthetic%2Fvalue")
	require.EqualValues(t, len(cases)+1, posts.Load())

	// Change current model spec after durable admission so the existing worker
	// authorization cannot send the old single-source manifest.
	response = videoRelayAuditRequest(h, key.Key, http.MethodPost, "/v1/videos", request(editOne, "queued then changed", source))
	id = inlineAcceptedID(t, response)
	account, err = accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	stored := account.Credentials[service.OpenAIVideoRelayCredentialsKey].(map[string]any)
	delete(stored["model_overrides"].(map[string]any), task.UpstreamModel)
	require.NoError(t, accounts.Update(ctx, account))
	h.sendAccepted(t, response)
	refunded, err = repo.Get(ctx, id, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, service.VideoRelayRefunded, refunded.BillingState)
	require.Nil(t, refunded.SentAt)
	assertVideoRelayFunds(t, integrationDB, *refunded, balance, 0, 0)
	require.EqualValues(t, len(cases)+1, posts.Load())
	require.Zero(t, unexpected.Load())
}
