//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestVideoRelayRulesFullSubmitAndCostSnapshot(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 20, 1)
	var posts atomic.Int32
	var submitted map[string]any
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			posts.Add(1)
			if err := json.NewDecoder(r.Body).Decode(&submitted); err != nil {
				http.Error(w, "fixture invalid body", 400)
				return
			}
			_, _ = io.WriteString(w, `{"id":"fixture-rule","status":"queued"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/fixture-rule":
			_, _ = io.WriteString(w, `{"id":"fixture-rule","status":"completed","delivery_status":"ready"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	setupVideoRelayAuditRoute(t, task, provider.URL, "fixture-rule-key")
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials["openai_videos"] = map[string]any{
		"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 15, "default_seconds": 5,
		"model_overrides": map[string]any{task.UpstreamModel: map[string]any{
			"resolutions": []string{"2k"}, "allowed_seconds": []int{5, 10}, "default_seconds": 10,
			"models_by_seconds": map[string]string{"10": "fixture-10s"},
			"cost_rules":        []map[string]any{{"resolution": "1440p", "min_seconds": 5, "max_seconds": 10, "unit": "per_item", "price": 0.6}},
		}},
	}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accounts.Update(ctx, account))
	groups := NewGroupRepository(client, integrationDB)
	group, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	itemPrice := 7.2
	group.ModelPricing[0].PerRequestPrice = nil
	group.ModelPricing[0].VideoRules = []service.VideoRelayPriceRule{{Resolution: "1440p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &itemPrice}}
	group.VideoRateMultiplier = 1
	require.NoError(t, groups.Update(ctx, group))
	key, err := NewAPIKeyRepository(client, integrationDB).GetByID(ctx, task.APIKeyID)
	require.NoError(t, err)
	require.Len(t, key.Group.ModelPricing[0].VideoRules, 1)
	repo := NewVideoRelayRepository(integrationDB)
	router := newVideoRelayAuditRouter(t, integrationDB, repo)
	for _, body := range []string{
		`{"model":"video-public","prompt":"fixture","seconds":7,"resolution":"1440p"}`,
		`{"model":"video-public","prompt":"fixture","seconds":5,"resolution":"2160p"}`,
	} {
		response := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", body)
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	}
	require.Zero(t, posts.Load())
	var before int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks WHERE user_id=$1", task.UserID).Scan(&before))
	require.Zero(t, before)
	response := videoRelayAuditRequest(router, key.Key, http.MethodPost, "/v1/videos", `{"model":"video-public","prompt":"fixture","resolution":"2k"}`)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var output struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &output))
	task.TaskID = output.ID
	require.Zero(t, posts.Load())
	// A pure price-card removal while waiting must not revoke the fixed
	// accepted model/seconds or recalculate its already frozen amount.
	originalPricing := group.ModelPricing
	group.ModelPricing = nil
	require.NoError(t, groups.Update(ctx, group))
	router.sendAccepted(t, response)
	require.Equal(t, "fixture-10s", submitted["model"])
	require.Equal(t, "1440p", submitted["resolution"])
	require.Equal(t, "10", submitted["seconds"])
	stored, err := repo.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	require.NoError(t, err)
	require.Equal(t, "fixture-10s", stored.UpstreamModel)
	require.Equal(t, 7.2, stored.HoldAmount)
	require.Equal(t, 0.6, *stored.UpstreamCost)
	assertVideoRelayFunds(t, integrationDB, task, 12.8, 7.2, 0)
	// Both sides of the configuration change before completion. The accepted
	// task still carries the original frozen sale and estimated cost.
	group.ModelPricing = originalPricing
	group.ModelPricing[0].VideoRules = nil
	newPrice := 0.1
	group.ModelPricing[0].PerRequestPrice = &newPrice
	require.NoError(t, groups.Update(ctx, group))
	raw := account.Credentials["openai_videos"].(map[string]any)
	delete(raw, "model_overrides")
	require.NoError(t, accounts.Update(ctx, account))
	freshDB := videoRelayIndependentDB(t)
	router = newVideoRelayAuditRouter(t, freshDB, NewVideoRelayRepository(freshDB))
	completed := videoRelayAuditRequest(router, key.Key, http.MethodGet, "/v1/videos/"+task.TaskID, "")
	require.Equal(t, http.StatusOK, completed.Code, completed.Body.String())
	require.Contains(t, completed.Body.String(), service.VideoRelayStatusCompleted)
	var cost, actual float64
	require.NoError(t, freshDB.QueryRowContext(ctx, "SELECT account_stats_cost,actual_cost FROM usage_logs WHERE request_id=$1", task.UsageRequestID()).Scan(&cost, &actual))
	require.Equal(t, 0.6, cost)
	require.Equal(t, 7.2, actual)
	assertVideoRelayFunds(t, freshDB, task, 12.8, 0, 1)
	rows, _, err := repo.ListAdmin(ctx, service.VideoRelayAdminFilter{TaskID: task.TaskID}, 0, 20)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, 0.6, *rows[0].UpstreamCost)
	require.Equal(t, 6.6, *rows[0].Profit)
	require.EqualValues(t, 1, posts.Load())
}
