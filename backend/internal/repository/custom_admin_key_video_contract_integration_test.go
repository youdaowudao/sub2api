//go:build integration

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestScopedVideoContractIntegrationPreservesStoredExtensions(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	snapshot := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(client, integrationDB, snapshot)
	a := &service.Account{
		Name: fmt.Sprintf("scoped-video-contract-%d", time.Now().UnixNano()), Type: service.AccountTypeAPIKey,
		Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{
			"api_key":       "fixture-only",
			"base_url":      "https://example.invalid",
			"model_mapping": map[string]any{"fixture": "original"},
		},
	}
	require.NoError(t, repo.Create(ctx, a))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
	})
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write", "accounts.create", "accounts.credentials", "accounts.network", "accounts.status", "accounts.schedule"},
		AllGroups:   true, IncludeUngrouped: true, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"},
	}}}}
	admin := newAdminServiceForTest(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	r.GET("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.GetByID)
	r.POST("/api/v1/admin/accounts", h.ScopedAdminKeyAccounts, h.Create)
	r.PUT("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.Update)
	path := fmt.Sprintf("/api/v1/admin/accounts/%d", a.ID)
	readRaw := func() string {
		t.Helper()
		var raw string
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT credentials::text FROM accounts WHERE id=$1", a.ID).Scan(&raw))
		return raw
	}
	scopedConfigData(t, scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["HD","sd"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}`))
	detail := scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	const expected = `{"resolutions":["480p","720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}`
	var credentials map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(detail["credentials"], &credentials))
	require.JSONEq(t, expected, string(credentials["openai_videos"]))
	require.NoError(t, json.Unmarshal([]byte(readRaw()), &credentials))
	require.JSONEq(t, expected, string(credentials["openai_videos"]))
	stored, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	cfg, ok := stored.VideoRelaySettingsForModel("fixture")
	require.True(t, ok)
	require.Equal(t, []string{"480p", "720p"}, cfg.Resolutions)
	require.Equal(t, 5, cfg.DefaultSeconds)
	// Advanced settings and an unrelated mapping round trip together.
	scopedConfigData(t, scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"defaults":{"resolutions":["4k","720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5,"allowed_seconds":[2,5,8],"status_identity":"path_bound","reference_format":"arrays"},"overrides":{"upsert":{"original":{"min_seconds":2,"cost_rules":[{"resolution":"720p","min_seconds":2,"max_seconds":8,"unit":"per_item","price":0.3,"has_reference_video":false}]}}}},"model_mapping_patch":{"upsert":{"extra":"base"},"order":["extra","fixture"]}}`))
	detail = scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	require.NoError(t, json.Unmarshal(detail["credentials"], &credentials))
	require.Contains(t, string(credentials["openai_videos"]), `"model_overrides"`)
	require.Contains(t, string(credentials["openai_videos"]), `"cost_rules"`)
	require.JSONEq(t, `["extra","fixture"]`, string(credentials["model_mapping_order"]))
	require.NotContains(t, string(detail["credentials"]), "fixture-only")
	advanced := string(credentials["openai_videos"])
	before := readRaw()
	for _, body := range []string{`{"video_settings_patch":{"overrides":{"upsert":{"original":{"cost_rules":[{"resolution":"720p","min_seconds":5,"max_seconds":8,"unit":"per_item","price":0.3,"secret":"fixture"}]}}}}}`, `{"video_settings_patch":{"overrides":{"upsert":{"original":{"status_identity":"path_bound"}}}}}`, `{"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":8,"max_seconds":2,"default_seconds":5}}}`} {
		w := scopedConfigHTTPRequest(r, "PUT", path, body)
		require.Equal(t, 400, w.Code, w.Body.String())
		require.Equal(t, before, readRaw())
	}
	// Unknown stored data must not be exposed or overwritten by a video edit.
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_videos,future_field}','true'::jsonb) WHERE id=$1", a.ID)
	require.NoError(t, err)
	before = readRaw()
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "GET", path, "").Code)
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"enabled":false}}`).Code)
	require.Equal(t, before, readRaw())
	created := scopedConfigData(t, scopedConfigHTTPRequest(r, "POST", "/api/v1/admin/accounts", `{"name":"video-create-paused-fixture","platform":"openai","type":"apikey","credentials":{"api_key":"fixture-create-secret","base_url":"https://fixture.invalid"},"group_ids":[],"concurrency":2,"priority":1,"schedulable":false,"model_mapping_patch":{"upsert":{"public":"base"}},"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}`))
	var createdID int64
	require.NoError(t, json.Unmarshal(created["id"], &createdID))
	require.Positive(t, createdID)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", createdID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", createdID)
	})
	createdAccount, err := repo.GetByID(ctx, createdID)
	require.NoError(t, err)
	require.False(t, createdAccount.Schedulable)
	require.Equal(t, 2, createdAccount.Concurrency)
	require.Equal(t, 1, createdAccount.Priority)
	require.True(t, createdAccount.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	createdDetail := scopedConfigHTTPRequest(r, "GET", fmt.Sprintf("/api/v1/admin/accounts/%d", createdID), "")
	require.Equal(t, 200, createdDetail.Code)
	require.Contains(t, createdDetail.Body.String(), `"schedulable":false`)
	require.Contains(t, createdDetail.Body.String(), `"concurrency":2`)
	require.NotContains(t, createdDetail.Body.String(), "fixture-create-secret")

	// Both previously accepted video contracts (basic and advanced) must
	// refuse mixed accounts, including the advanced mapping-only exception.
	// Explicit coexistence does not grant the restricted key permission to
	// project or overwrite the capability array.
	for _, raw := range []string{expected, advanced} {
		_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(jsonb_set(credentials,'{openai_videos}',$2::jsonb),'{openai_capabilities}','[\"videos\",\"chat_completions\",\"media_multi_endpoint\"]'::jsonb) WHERE id=$1", a.ID, raw)
		require.NoError(t, err)
		mixedBefore := readRaw()
		w := scopedConfigHTTPRequest(r, "GET", path, "")
		require.Equal(t, 409, w.Code, w.Body.String())
		w = scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"enabled":false}}`)
		require.Equal(t, 409, w.Code, w.Body.String())
		w = scopedConfigHTTPRequest(r, "PUT", path, `{"model_mapping_patch":{"upsert":{"fixture":"changed"}}}`)
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Equal(t, mixedBefore, readRaw())
	}

}
