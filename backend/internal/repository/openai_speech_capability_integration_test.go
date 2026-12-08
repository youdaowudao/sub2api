//go:build integration && !red_old

package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOpenAISpeechBulkCapabilitiesAtomicIntegration(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newAccountRepositoryWithSQL(client, integrationDB, nil)
	create := func(label string, hasVideo bool, rawCap any, present bool) *service.Account {
		t.Helper()
		creds := map[string]any{"api_key": "fixture-key", "base_url": "https://fixture.invalid", "model_mapping": map[string]any{"base": "base"}, "other": []any{true, "preserve"}}
		if hasVideo {
			creds["openai_videos"] = map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5}
		}
		if present {
			creds["openai_capabilities"] = rawCap
		}
		account := &service.Account{Name: fmt.Sprintf("speech-bulk-%s-%d", label, time.Now().UnixNano()), Platform: service.PlatformOpenAI,
			Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: creds}
		require.NoError(t, repo.Create(ctx, account))
		t.Cleanup(func() {
			_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1 OR payload->'account_ids' @> jsonb_build_array($1::bigint)", account.ID)
			_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", account.ID)
		})
		return account
	}
	getRaw := func(id int64, expression string) string {
		t.Helper()
		var raw string
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT ("+expression+")::text FROM accounts WHERE id=$1", id).Scan(&raw))
		return raw
	}
	wrapper := &videoCapabilityRaceRepo{accountRepository: repo}
	admin := service.NewAdminService(nil, nil, nil, wrapper, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	add := func(ids []int64, capabilities ...string) error {
		_, err := admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: ids, AddOpenAICapabilities: capabilities})
		return err
	}
	// Speech uses the same append transaction for ordinary and mixed accounts.
	ordinaryAbsent := create("speech-absent", false, nil, false)
	ordinaryNull := create("speech-null", false, nil, true)
	ordinaryRestricted := create("speech-restricted", false, []string{"embeddings"}, true)
	mixedSpeech := create("speech-mixed", true, []string{"videos"}, true)
	speechIDs := []int64{ordinaryAbsent.ID, ordinaryNull.ID, ordinaryRestricted.ID, mixedSpeech.ID}
	beforeSpeech := make(map[int64]string)
	for _, id := range speechIDs {
		beforeSpeech[id] = getRaw(id, "credentials - 'openai_capabilities'")
	}
	require.NoError(t, add(speechIDs, "audio_speech"))
	require.NoError(t, add(speechIDs, "audio_speech"))
	for _, id := range speechIDs {
		loaded, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.True(t, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAudioSpeech))
		require.Equal(t, id == mixedSpeech.ID, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
		require.Equal(t, id != mixedSpeech.ID && id != ordinaryRestricted.ID, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
		require.Equal(t, id != mixedSpeech.ID, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityEmbeddings))
		require.Equal(t, id != mixedSpeech.ID, loaded.SupportsOpenAIImageCapability(service.OpenAIImagesCapabilityBasic))
		require.Equal(t, beforeSpeech[id], getRaw(id, "credentials - 'openai_capabilities'"))
	}
	// Old overwrite is rejected before a write even if the old replacement
	// would normalize to null. The same guard must catch a concurrent opt-in.
	_, err := admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{ordinaryAbsent.ID}, Credentials: map[string]any{"openai_capabilities": []string{"chat_completions", "embeddings"}}})
	require.Error(t, err)
	old1 := create("speech-race-absent", false, nil, false)
	old2 := create("speech-race-null", false, nil, true)
	oldBefore := getRaw(old1.ID, "credentials")
	wrapper.afterLoad = func() {
		_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_capabilities}','["chat_completions","embeddings","audio_speech"]'::jsonb) WHERE id=$1`, old2.ID)
		require.NoError(t, err)
	}
	_, err = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{old1.ID, old2.ID}, Credentials: map[string]any{"openai_capabilities": nil, "other": "should-not-write"}})
	require.Error(t, err)
	require.Equal(t, oldBefore, getRaw(old1.ID, "credentials"))
	require.JSONEq(t, `["chat_completions","embeddings","audio_speech"]`, getRaw(old2.ID, "credentials -> 'openai_capabilities'"))
	// SQL NULL (missing key) is not JSON null. A stable original ordinary
	// account is allowed; a concurrent absence-to-null replacement rolls back.
	wrapper.afterLoad = func() {
		_, err := integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=credentials || '{"openai_capabilities":null}'::jsonb WHERE id=$1`, old1.ID)
		require.NoError(t, err)
	}
	_, err = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{old1.ID}, Credentials: map[string]any{"openai_capabilities": []string{"embeddings"}}})
	require.Error(t, err)
	require.Equal(t, "null", getRaw(old1.ID, "credentials -> 'openai_capabilities'"))
	_, err = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{old1.ID}, Credentials: map[string]any{"openai_capabilities": []string{"embeddings"}}})
	require.NoError(t, err)
	require.JSONEq(t, `["embeddings"]`, getRaw(old1.ID, "credentials -> 'openai_capabilities'"))

}
func TestOpenAISpeechCapabilitiesBackupRoundTripBothModes(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := NewAdminAccountRepository(client, integrationDB, nil)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	svc := service.NewAdminService(cfg, nil, NewAdminGroupRepository(client, integrationDB), repo, NewProxyRepository(client, integrationDB), nil,
		nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/api/v1/admin/accounts/data", h.ImportData)
	r.GET("/api/v1/admin/accounts/data", h.ExportData)
	r.GET("/api/v1/admin/accounts/:id", h.GetByID)
	for _, mode := range []string{config.RunModeSimple, config.RunModeStandard} {
		cfg.RunMode = mode
		for _, mixed := range []bool{false, true} {
			name := fmt.Sprintf("speech-backup-%s-%t-%d", mode, mixed, time.Now().UnixNano())
			item := adminhandler.DataAccount{Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 1, Priority: 1,
				Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://fixture.invalid",
					"openai_capabilities": []string{"media_multi_endpoint", "chat_completions", "videos", "audio_speech"},
					"openai_videos": map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5,
						"cost_rules": []map[string]any{{"resolution": "480p", "min_seconds": 5, "max_seconds": 30, "unit": "per_item", "price": 0.01}}},
				},
			}
			if !mixed {
				delete(item.Credentials, "openai_videos")
				item.Credentials["openai_capabilities"] = []string{"chat_completions", "embeddings", "audio_speech"}
			}
			payload := adminhandler.DataImportRequest{Data: adminhandler.DataPayload{Proxies: []adminhandler.DataProxy{}, Accounts: []adminhandler.DataAccount{item}}}
			raw, err := json.Marshal(payload)
			require.NoError(t, err)
			response := videoRelayAuditRequest(r, "fixture", http.MethodPost, "/api/v1/admin/accounts/data", string(raw))
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var imported struct{ Data adminhandler.DataImportResult }
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &imported))
			require.Equal(t, 1, imported.Data.AccountCreated, imported.Data.Errors)
			var id int64
			require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT id FROM accounts WHERE name=$1", name).Scan(&id))
			t.Cleanup(func() {
				_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", id)
				_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", id)
			})
			a, err := repo.GetByID(ctx, id)
			require.NoError(t, err)
			require.True(t, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
			require.Equal(t, mixed, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
			require.True(t, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAudioSpeech))
			require.Equal(t, !mixed, a.SupportsOpenAIImageCapability(service.OpenAIImagesCapabilityBasic))
			response = videoRelayAuditRequest(r, "fixture", http.MethodGet, fmt.Sprintf("/api/v1/admin/accounts/data?ids=%d&include_proxies=false", id), "")
			require.Equal(t, http.StatusOK, response.Code, response.Body.String())
			var exported struct{ Data adminhandler.DataPayload }
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &exported))
			require.Len(t, exported.Data.Accounts, 1)
			want, err := json.Marshal(a.Credentials)
			require.NoError(t, err)
			got, err := json.Marshal(exported.Data.Accounts[0].Credentials)
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(got))
		}
	}
}

func TestOpenAISpeechScopedVideoContractProtectsOrdinaryCapability(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	snapshot := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(client, integrationDB, snapshot)
	a := &service.Account{
		Name: fmt.Sprintf("scoped-speech-contract-%d", time.Now().UnixNano()), Type: service.AccountTypeAPIKey,
		Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true, Concurrency: 1,
		Credentials: map[string]any{
			"api_key":             "fixture-only",
			"base_url":            "https://example.invalid",
			"model_mapping":       map[string]any{"fixture": "original"},
			"openai_capabilities": []string{"audio_speech", "embeddings"},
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
	admin := service.NewAdminService(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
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
	beforeSpeech := readRaw()
	scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	w := scopedConfigHTTPRequest(r, "PUT", path, `{"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}`)
	require.Equal(t, 409, w.Code, w.Body.String())
	require.Equal(t, beforeSpeech, readRaw())
	scopedConfigData(t, scopedConfigHTTPRequest(r, "PUT", path, `{"model_mapping_patch":{"upsert":{"fixture":"speech-route"}}}`))
	stored, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.True(t, stored.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityAudioSpeech))
	require.True(t, stored.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityEmbeddings))
	require.NotContains(t, stored.Credentials, service.OpenAIVideoRelayCredentialsKey)

}
