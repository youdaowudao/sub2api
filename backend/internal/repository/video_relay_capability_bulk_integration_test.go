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
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type videoCapabilityRaceRepo struct {
	*accountRepository
	afterLoad func()
}

func (r *videoCapabilityRaceRepo) GetByIDs(ctx context.Context, ids []int64) ([]*service.Account, error) {
	accounts, err := r.accountRepository.GetByIDs(ctx, ids)
	if err == nil && r.afterLoad != nil {
		r.afterLoad()
		r.afterLoad = nil
	}
	return accounts, err
}

func TestVideoRelayBulkCapabilitiesAtomicIntegration(t *testing.T) {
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
		account := &service.Account{Name: fmt.Sprintf("media-bulk-%s-%d", label, time.Now().UnixNano()), Platform: service.PlatformOpenAI,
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
	active := create("active", true, []string{"videos", "chat_completions"}, true)
	disabledAbsent := create("disabled-absent", true, nil, false)
	disabledNull := create("disabled-null", true, nil, true)
	all := []int64{active.ID, disabledAbsent.ID, disabledNull.ID}
	before := map[int64]string{}
	for _, id := range all {
		before[id] = getRaw(id, "credentials - 'openai_capabilities'")
	}
	add := func(ids []int64, capabilities ...string) error {
		_, err := admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: ids, AddOpenAICapabilities: capabilities})
		return err
	}
	require.NoError(t, add(all, "embeddings"))
	require.NoError(t, add(all, "embeddings"))
	for _, id := range all {
		loaded, err := repo.GetByID(ctx, id)
		require.NoError(t, err)
		require.True(t, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityEmbeddings))
		require.True(t, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos) == (id == active.ID))
		require.False(t, loaded.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityChatCompletions))
		require.Equal(t, before[id], getRaw(id, "credentials - 'openai_capabilities'"))
	}
	var outbox int
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM scheduler_outbox WHERE event_type=$1 AND payload->'account_ids' @> jsonb_build_array($2::bigint)", service.SchedulerOutboxEventAccountBulkChanged, active.ID).Scan(&outbox))
	require.Positive(t, outbox)

	// Race after prefetch: a different editor changes the raw cap value.
	beforeActive := getRaw(active.ID, "credentials")
	wrapper.afterLoad = func() {
		_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_capabilities}','null'::jsonb) WHERE id=$1", disabledNull.ID)
		require.NoError(t, err)
	}
	require.Error(t, add(all, "images"))
	require.Equal(t, beforeActive, getRaw(active.ID, "credentials"))
	require.Equal(t, "null", getRaw(disabledNull.ID, "credentials -> 'openai_capabilities'"))
	require.Error(t, add(all, "videos"))
	require.Equal(t, beforeActive, getRaw(active.ID, "credentials"))

	// Legacy overwrite guard runs inside that same UPDATE, including a new
	// JSON-null video root which arrived since prefetch.
	plain1 := create("ordinary1", false, []string{"embeddings"}, true)
	plain2 := create("ordinary2", false, nil, false)
	beforePlain1 := getRaw(plain1.ID, "credentials")
	wrapper.afterLoad = func() {
		_, err := integrationDB.ExecContext(ctx, "UPDATE accounts SET credentials=credentials || '{\"openai_videos\":null}'::jsonb WHERE id=$1", plain2.ID)
		require.NoError(t, err)
	}
	overwrite := &service.BulkUpdateAccountsInput{AccountIDs: []int64{plain1.ID, plain2.ID}, Credentials: map[string]any{"openai_capabilities": []string{"chat_completions"}}}
	_, err := admin.BulkUpdateAccounts(ctx, overwrite)
	require.Error(t, err)
	require.Equal(t, beforePlain1, getRaw(plain1.ID, "credentials"))
	require.Equal(t, "null", getRaw(plain2.ID, "credentials -> 'openai_videos'"))
	_, err = admin.BulkUpdateAccounts(ctx, &service.BulkUpdateAccountsInput{AccountIDs: []int64{plain1.ID}, Credentials: map[string]any{"openai_capabilities": []string{"chat_completions"}}})
	require.NoError(t, err)
	var cap []string
	require.NoError(t, json.Unmarshal([]byte(getRaw(plain1.ID, "credentials -> 'openai_capabilities'")), &cap))
	require.Equal(t, []string{"chat_completions"}, cap)
}

func TestVideoRelayMixedCapabilitiesBackupRoundTripBothModes(t *testing.T) {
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
		name := fmt.Sprintf("mixed-backup-%s-%d", mode, time.Now().UnixNano())
		item := adminhandler.DataAccount{Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 1, Priority: 1,
			Credentials: map[string]any{"api_key": "fixture-key", "base_url": "https://fixture.invalid",
				"openai_capabilities": []string{"media_multi_endpoint", "chat_completions", "videos"},
				"openai_videos": map[string]any{"resolutions": []string{"480p"}, "min_seconds": 5, "max_seconds": 30, "default_seconds": 5,
					"cost_rules": []map[string]any{{"resolution": "480p", "min_seconds": 5, "max_seconds": 30, "unit": "per_item", "price": 0.01}}},
			},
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
		require.True(t, a.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
		require.False(t, a.SupportsOpenAIImageCapability(service.OpenAIImagesCapabilityBasic))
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
