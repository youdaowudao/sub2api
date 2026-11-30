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
		Permissions: []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write"},
		AllGroups:   true, IncludeUngrouped: true, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"},
	}}}}
	admin := service.NewAdminService(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	r.GET("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.GetByID)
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
	before := readRaw()
	w := scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"defaults":{"resolutions":["4k"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}`)
	require.Equal(t, 400, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "视频规格无效")
	require.Equal(t, before, readRaw())
	for _, extra := range []string{`"allowed_seconds":[]`, `"models_by_seconds":null`,
		`"reference_format":"arrays"`,
		`"reference_limits":{"max_images":1,"max_total":1,"reference_resolutions":["720p"]}`,
		`"reference_upstream_limits":{"video_min_seconds":1}`,
	} {
		w := scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5,`+extra+`}}}`)
		require.Equal(t, 400, w.Code, w.Body.String())
		require.Equal(t, before, readRaw())
	}
	// Use the existing saved-configuration format, including an explicit empty
	// and null extension. No failed configuration read or update may rewrite it.
	for _, value := range []string{"[]", "null"} {
		_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_videos,allowed_seconds}',$2::jsonb) WHERE id=$1", a.ID, value)
		require.NoError(t, err)
		before := readRaw()
		w := scopedConfigHTTPRequest(r, "GET", path, "")
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Equal(t, before, readRaw())
		for _, body := range []string{
			`{"model_mapping_patch":{"upsert":{"fixture":"updated"}}}`,
			`{"compact_model_mapping_patch":{"upsert":{"fixture":"updated"}}}`,
			`{"video_settings_patch":{"enabled":false}}`,
			`{"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":3}}}`,
		} {
			w := scopedConfigHTTPRequest(r, "PUT", path, body)
			require.Equal(t, 409, w.Code, w.Body.String())
			require.Equal(t, before, readRaw())
		}
	}
	// Check each new extension independently, using a complete valid old row
	// as its base. Do not let an earlier unsupported extension prove a later
	// refusal. All ordinary restricted reads/edits remain unable to rewrite it.
	for _, extension := range []struct{ key, value string }{
		{"reference_format", `"arrays"`},
		{"reference_limits", `{"max_images":1,"max_total":1,"reference_resolutions":["720p"]}`},
		{"reference_upstream_limits", `{"video_min_seconds":1}`},
	} {
		row := map[string]json.RawMessage{}
		require.NoError(t, json.Unmarshal([]byte(expected), &row))
		row[extension.key] = json.RawMessage(extension.value)
		raw, err := json.Marshal(row)
		require.NoError(t, err)
		_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_videos}',$2::jsonb) WHERE id=$1", a.ID, string(raw))
		require.NoError(t, err)
		before := readRaw()
		w := scopedConfigHTTPRequest(r, "GET", path, "")
		require.Equal(t, 409, w.Code, w.Body.String())
		require.Equal(t, before, readRaw())
		for _, body := range []string{
			`{"model_mapping_patch":{"upsert":{"fixture":"updated"}}}`,
			`{"compact_model_mapping_patch":{"upsert":{"compact":"updated"}}}`,
			`{"video_settings_patch":{"enabled":false}}`,
			`{"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":3}}}`,
		} {
			w := scopedConfigHTTPRequest(r, "PUT", path, body)
			require.Equal(t, 409, w.Code, w.Body.String())
			require.Equal(t, before, readRaw(), extension.key)
		}
	}

	// The four-field row alone used to be safe; explicit coexistence must
	// not let the old scoped projection or patch replace its capability array.
	_, err = integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(jsonb_set(credentials,'{openai_videos}',$2::jsonb),'{openai_capabilities}','[\"videos\",\"chat_completions\",\"media_multi_endpoint\"]'::jsonb) WHERE id=$1", a.ID, expected)
	require.NoError(t, err)
	mixedBefore := readRaw()
	w = scopedConfigHTTPRequest(r, "GET", path, "")
	require.Equal(t, 409, w.Code, w.Body.String())
	w = scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"enabled":false}}`)
	require.Equal(t, 409, w.Code, w.Body.String())
	w = scopedConfigHTTPRequest(r, "PUT", path, `{"model_mapping_patch":{"upsert":{"fixture":"changed"}}}`)
	require.Equal(t, 409, w.Code, w.Body.String())
	require.Equal(t, mixedBefore, readRaw())

}
