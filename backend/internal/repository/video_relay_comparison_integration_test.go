//go:build integration

package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Wei-Shaw/sub2api/ent/account"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type videoQuoteSQLProbe struct {
	sqlExecutor
	queries int
}

func (p *videoQuoteSQLProbe) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	p.queries++
	return p.sqlExecutor.QueryContext(ctx, q, args...)
}

func TestVideoRelayComparisonUsesExistingGroupAndMembershipReads(t *testing.T) {
	verifyVideoRelayComparisonGroupProjection(t, service.PlatformOpenAI)
}

func TestCompositeRelayComparisonUsesExistingGroupAndMembershipReads(t *testing.T) {
	verifyVideoRelayComparisonGroupProjection(t, service.PlatformComposite)
}

func verifyVideoRelayComparisonGroupProjection(t *testing.T, platform string) {
	t.Helper()
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	accountRepo := NewAccountRepository(client, integrationDB, nil)
	account, err := accountRepo.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials = map[string]any{
		"base_url": "https://fixture.example.invalid", "api_key": "fixture-only", "openai_capabilities": []string{"videos"},
		"model_mapping": map[string]any{"public-video": "provider-video"},
		"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5,
			"cost_rules": []map[string]any{{"resolution": "720p", "min_seconds": 5, "max_seconds": 10, "unit": "per_item", "price": 0.6}}},
	}
	require.NoError(t, service.NormalizeOpenAIVideoRelayCredentials(account.Platform, account.Type, account.Credentials))
	require.NoError(t, accountRepo.Update(ctx, account))
	require.NoError(t, accountRepo.BindGroups(ctx, account.ID, []int64{task.GroupID}))
	probe := &videoQuoteSQLProbe{sqlExecutor: integrationDB}
	groups := newGroupRepositoryWithSQL(client, probe)
	g, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	require.Equal(t, 1, probe.queries)
	price := 0.14
	g.Platform = platform
	g.RateMultiplier = 1
	g.VideoRateIndependent = false
	g.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"public-video"}, BillingMode: service.BillingModeVideo,
		VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerSecond, Price: &price}}}}
	require.NoError(t, groups.Update(ctx, g))
	channelRepo := NewChannelRepository(integrationDB)
	channel := &service.Channel{Name: "video-quote-" + task.TaskID, Status: service.StatusActive, GroupIDs: []int64{g.ID}, RestrictModels: true, BillingModelSource: service.BillingModelSourceUpstream,
		ModelMapping: map[string]map[string]string{service.PlatformOpenAI: {"public-video": "public-video"}},
		ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"provider-video"}, BillingMode: service.BillingModeToken}}}
	require.NoError(t, channelRepo.Create(ctx, channel))
	before := probe.queries
	compareCtx, state := service.WithVideoRelayComparison(ctx, true, false)
	loaded, err := groups.GetByID(compareCtx, g.ID)
	require.NoError(t, err)
	require.Equal(t, before+1, probe.queries, "same existing account-count read")
	quote, ok := state.Groups[g.ID]
	require.True(t, ok, "actual group projection decoded")
	require.Equal(t, g.ID, quote.ID)
	require.Equal(t, platform, quote.Platform)
	require.NotNil(t, quote.Channel)
	require.Equal(t, service.BillingModelSourceUpstream, quote.Channel.BillingModelSource)
	require.Equal(t, []string{"provider-video"}, quote.Channel.Pricing[0].Models)
	require.Len(t, quote.ModelPricing, 1)
	require.Equal(t, []int64{account.ID}, state.GroupAccounts[g.ID])
	projected := state.Accounts[account.ID]
	require.Equal(t, "configured", projected.Credentials["base_url"])
	require.NotContains(t, projected.Credentials, "api_key")
	warnings := service.CompareVideoRelayPrices(projected, service.VideoRelayQuoteFromGroup(loaded, quote.Channel))
	require.NotEmpty(t, warnings)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	require.Equal(t, 5, warnings[0].MinSeconds)
	require.Equal(t, 6, warnings[0].MaxSeconds)
	// Account detail captures the same associated group without an extra
	// query, and the single collection fallback returns only requested data.
	accountCtx, accountState := service.WithVideoRelayComparison(ctx, false, true)
	_, err = accountRepo.GetByID(accountCtx, account.ID)
	require.NoError(t, err)
	require.Contains(t, accountState.Groups, g.ID)
	before = probe.queries
	quotes, targets, err := groups.LoadVideoRelayComparison(ctx, nil, []int64{account.ID, account.ID})
	require.NoError(t, err)
	require.Equal(t, before+1, probe.queries)
	require.Len(t, quotes, 1)
	require.Len(t, targets, 1)
	require.Equal(t, []int64{g.ID}, targets[0].GroupIDs)
	encoded, err := json.Marshal(targets)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "fixture-only")
	require.NotContains(t, string(encoded), "https://fixture.example.invalid")

	catalogGroups, err := groups.ListVideoCatalogGroups(ctx, false)
	require.NoError(t, err)
	require.True(t, slices.ContainsFunc(catalogGroups, func(candidate service.Group) bool {
		return candidate.ID == g.ID && candidate.Platform == platform
	}))

	if platform == service.PlatformComposite {
		plain, err := groups.GetByID(ctx, newVideoRelayTask(t, 10, 1).GroupID)
		require.NoError(t, err)
		plain.Platform = service.PlatformComposite
		plain.ModelPricing = nil
		require.NoError(t, groups.Update(ctx, plain))

		cfg := &config.Config{RunMode: config.RunModeStandard}
		svc := newAdminServiceForTest(cfg, nil, groups, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
		handler := admin.NewGroupHandlerWithConfig(svc, nil, nil, cfg)
		router := gin.New()
		router.GET("/groups/all", handler.GetAll)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/groups/all?include_video_pricing_comparison=true", nil))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var payload struct {
			Data []struct {
				ID    int64                         `json:"id"`
				Quote *service.VideoRelayQuoteGroup `json:"video_pricing_comparison"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &payload))
		seen := make(map[int64]*service.VideoRelayQuoteGroup)
		for _, entry := range payload.Data {
			seen[entry.ID] = entry.Quote
		}
		require.NotNil(t, seen[g.ID])
		require.Equal(t, platform, seen[g.ID].Platform)
		require.Contains(t, seen, plain.ID)
		require.Nil(t, seen[plain.ID])
	}
}

func TestVideoRelayGroupComparisonReadsVideoAccountsOnlyForRelevantSave(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	accounts := NewAccountRepository(client, integrationDB, nil)
	account, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	account.Credentials = map[string]any{"base_url": "https://fixture.invalid", "openai_capabilities": []string{"videos"}, "openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "default_seconds": 5, "max_seconds": 10}}
	require.NoError(t, accounts.Update(ctx, account))
	require.NoError(t, accounts.BindGroups(ctx, account.ID, []int64{task.GroupID}))
	probe := &videoQuoteSQLProbe{sqlExecutor: integrationDB}
	groups := newGroupRepositoryWithSQL(client, probe)
	g, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	g.ModelPricing = nil
	require.NoError(t, groups.Update(ctx, g))
	ctx1, state1 := service.WithVideoRelayComparison(ctx, true, false)
	loaded, err := groups.GetByID(ctx1, g.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, loaded.AccountCount)
	require.Empty(t, state1.Accounts)
	require.Empty(t, state1.GroupAccounts)
	require.False(t, state1.CollectGroupAccounts)
	price := 1.0
	cards := []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"video-public"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price}}
	ctx2, state2 := service.WithVideoRelayComparison(ctx, true, false)
	state2.GroupPricingUpdate = &cards
	loaded, err = groups.GetByID(ctx2, g.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, loaded.AccountCount)
	require.Contains(t, state2.Accounts, account.ID)
	require.True(t, state2.CollectGroupAccounts)
	g.ModelPricing = cards
	require.NoError(t, groups.Update(ctx, g))
	ctx3, state3 := service.WithVideoRelayComparison(ctx, true, false)
	empty := []service.ChannelModelPricing{}
	state3.GroupPricingUpdate = &empty
	loaded, err = groups.GetByID(ctx3, g.ID)
	require.NoError(t, err)
	require.EqualValues(t, 1, loaded.AccountCount)
	require.Contains(t, state3.Accounts, account.ID, "removing last video card still compares")
	require.True(t, state3.PreviousGroupHadVideo)
	before := probe.queries
	baseIDs, err := groups.GetAccountIDsByGroupIDs(ctx, []int64{g.ID})
	require.NoError(t, err)
	quoteIDs, err := groups.GetAccountIDsByGroupIDs(ctx3, []int64{g.ID})
	require.NoError(t, err)
	require.Equal(t, baseIDs, quoteIDs)
	require.Equal(t, before+2, probe.queries)
}

func TestVideoRelayBackupImportPartialLimitsAndSimpleModeRoundTrip(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	repo := NewAdminAccountRepository(client, integrationDB, nil)
	fixture, err := repo.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	cfg := &config.Config{RunMode: config.RunModeSimple}
	svc := newAdminServiceForTest(cfg, nil, NewAdminGroupRepository(client, integrationDB), repo, NewProxyRepository(client, integrationDB), nil,
		nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.POST("/api/v1/admin/accounts/data", h.ImportData)
	router.GET("/api/v1/admin/accounts/data", h.ExportData)
	router.GET("/api/v1/admin/accounts/:id", h.GetByID)
	makeItem := func(name string, n int) admin.DataAccount {
		return admin.DataAccount{Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 1, Priority: 1, Credentials: map[string]any{
			"base_url": "https://fixture.invalid", "api_key": "fixture-only", "openai_capabilities": []string{"videos"},
			"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "timing_note": strings.Repeat("界", n),
				"cost_rules": []map[string]any{{"resolution": "720p", "min_seconds": 5, "max_seconds": 10, "unit": "per_item", "price": 0}},
			},
		}}
	}
	name := fixture.Name + "-restored"
	good := makeItem(name, 200)
	goodSettings := good.Credentials["openai_videos"].(map[string]any)
	seconds := make([]int, 32)
	switches := map[string]string{}
	for i := range seconds {
		seconds[i] = i + 1
		switches[strconv.Itoa(i+1)] = "fixture-model"
	}
	goodSettings["allowed_seconds"], goodSettings["models_by_seconds"] = seconds, switches
	rules := make([]map[string]any, 64)
	for i := range rules {
		rules[i] = map[string]any{"resolution": "720p", "min_seconds": i + 1, "max_seconds": i + 1, "unit": "per_item", "price": 0}
	}
	goodSettings["cost_rules"] = rules
	overrides := map[string]any{}
	for i := 0; i < 500; i++ {
		overrides[strconv.Itoa(i)] = map[string]any{}
	}
	goodSettings["model_overrides"] = overrides
	items := []admin.DataAccount{good}
	fields := []string{"timing_note", "allowed_seconds", "models_by_seconds", "cost_rules", "model_overrides"}
	for _, field := range fields {
		item := makeItem(name+"-"+field, 200)
		raw := item.Credentials["openai_videos"].(map[string]any)
		switch field {
		case "timing_note":
			raw[field] = strings.Repeat("界", 201)
		case "allowed_seconds":
			raw[field] = append(append([]int(nil), seconds...), 5)
		case "models_by_seconds":
			bad := map[string]string{}
			for k, v := range switches {
				bad[k] = v
			}
			bad["33"] = "fixture"
			raw[field] = bad
		case "cost_rules":
			raw[field] = append(append([]map[string]any(nil), rules...), map[string]any{})
		case "model_overrides":
			bad := map[string]any{}
			for k, v := range overrides {
				bad[k] = v
			}
			bad["501"] = map[string]any{}
			raw[field] = bad
		}
		items = append(items, item)
	}
	payload := admin.DataImportRequest{Data: admin.DataPayload{Proxies: []admin.DataProxy{}, Accounts: items}}
	body, err := json.Marshal(payload)
	require.NoError(t, err)
	response := videoRelayAuditRequest(router, "fixture", http.MethodPost, "/api/v1/admin/accounts/data", string(body))
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var result struct{ Data admin.DataImportResult }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	require.Equal(t, 1, result.Data.AccountCreated)
	require.Equal(t, len(fields), result.Data.AccountFailed)
	require.Len(t, result.Data.Errors, len(fields))
	for i, field := range fields {
		require.Contains(t, result.Data.Errors[i].Message, field)
	}
	id, err := client.Account.Query().Where(account.NameEQ(name)).OnlyID(ctx)
	require.NoError(t, err)
	path := "/api/v1/admin/accounts/" + strconv.FormatInt(id, 10)
	response = videoRelayAuditRequest(router, "fixture", http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NotContains(t, response.Body.String(), "cost_rules")
	response = videoRelayAuditRequest(router, "fixture", http.MethodGet, "/api/v1/admin/accounts/data?ids="+strconv.FormatInt(id, 10)+"&include_proxies=false", "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var exported struct{ Data admin.DataPayload }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &exported))
	require.Len(t, exported.Data.Accounts, 1)
	require.Contains(t, exported.Data.Accounts[0].Credentials["openai_videos"], "cost_rules")
	cfg.RunMode = config.RunModeStandard
	response = videoRelayAuditRequest(router, "fixture", http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "cost_rules")
}

type videoQuoteFailedIdempotencyStore struct{ service.IdempotencyRepository }

func (r videoQuoteFailedIdempotencyStore) MarkSucceeded(context.Context, int64, int, string, time.Time) error {
	return errors.New("fixture mark succeeded failed")
}

func TestVideoRelayAdminRealSaveBatchCapLargeReplayAndGroupCopy(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	probe := &videoQuoteSQLProbe{sqlExecutor: integrationDB}
	groups := newGroupRepositoryWithSQL(client, probe)
	accounts := NewAdminAccountRepository(client, integrationDB, nil)
	cfg := &config.Config{RunMode: config.RunModeStandard}
	svc := newAdminServiceForTest(cfg, nil, groups, accounts, NewProxyRepository(client, integrationDB), nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	g, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	names := make([]string, 101)
	mapping := map[string]any{}
	for i := range names {
		names[i] = fmt.Sprintf("public-%03d", i)
		mapping[names[i]] = "base"
	}
	price := 0.1
	g.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: names, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &price}}}}
	require.NoError(t, groups.Update(ctx, g))
	previous := service.DefaultIdempotencyCoordinator()
	idemRepo := NewIdempotencyRepository(client, integrationDB)
	coordinator := service.NewIdempotencyCoordinator(idemRepo, service.DefaultIdempotencyConfig())
	service.SetDefaultIdempotencyCoordinator(coordinator)
	t.Cleanup(func() { service.SetDefaultIdempotencyCoordinator(previous) })
	h := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	gh := admin.NewGroupHandlerWithConfig(svc, nil, nil, cfg)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(servermiddleware.ContextKeyUser), servermiddleware.AuthSubject{UserID: task.UserID})
		c.Next()
	})
	router.POST("/accounts", h.Create)
	router.POST("/accounts/batch", h.BatchCreate)
	router.POST("/accounts/:id/duplicate", h.Duplicate)
	router.POST("/accounts/bulk-update", h.BulkUpdate)
	router.GET("/accounts/:id", h.GetByID)
	router.POST("/groups/:id/duplicate", gh.Duplicate)
	router.PUT("/groups/:id", gh.Update)
	yes := true
	makeRequest := func(name string, modelMapping map[string]any) admin.CreateAccountRequest {
		return admin.CreateAccountRequest{Name: name, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Concurrency: 1, Priority: 1, GroupIDs: []int64{g.ID}, ConfirmMixedChannelRisk: &yes,
			Credentials: map[string]any{"base_url": "https://fixture.invalid", "api_key": "fixture-only", "openai_capabilities": []string{"videos"}, "model_mapping": modelMapping,
				"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": []map[string]any{{"resolution": "720p", "min_seconds": 5, "max_seconds": 5, "unit": "per_item", "price": 1}}},
			},
		}
	}
	call := func(method, path, key string, body any) *httptest.ResponseRecorder {
		var data []byte
		if body != nil {
			var e error
			data, e = json.Marshal(body)
			require.NoError(t, e)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Idempotency-Key", task.TaskID+"-"+key)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	read := func(rec *httptest.ResponseRecorder) map[string]json.RawMessage {
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var response struct{ Data map[string]json.RawMessage }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		return response.Data
	}
	large := makeRequest(g.Name+"-large", map[string]any{names[0]: "base"})
	settings := large.Credentials["openai_videos"].(map[string]any)
	overrides := map[string]any{}
	for i := 0; i < 400; i++ {
		overrides[fmt.Sprintf("base-%03d", i)] = map[string]any{"timing_note": strings.Repeat("界", 200)}
	}
	settings["model_overrides"] = overrides
	encoded, err := json.Marshal(large.Credentials)
	require.NoError(t, err)
	require.Greater(t, len(encoded), 64*1024)
	before := probe.queries
	first := call(http.MethodPost, "/accounts", "large", large)
	firstData := read(first)
	require.Contains(t, firstData, "video_price_warnings")
	require.NotContains(t, string(firstData["credentials"]), "model_overrides")
	require.Equal(t, before+1, probe.queries, "one shared collection read for an explicit group")
	var id int64
	require.NoError(t, json.Unmarshal(firstData["id"], &id))
	replay := call(http.MethodPost, "/accounts", "large", large)
	replayData := read(replay)
	require.Equal(t, "true", replay.Header().Get("X-Idempotency-Replayed"))
	require.Equal(t, firstData["id"], replayData["id"])
	require.NotContains(t, replayData, "video_price_warnings")
	require.Equal(t, before+1, probe.queries, "idempotent replay cannot compare again")
	detail := read(call(http.MethodGet, "/accounts/"+strconv.FormatInt(id, 10), "", nil))
	require.Contains(t, string(detail["credentials"]), "model_overrides")
	require.Greater(t, len(detail["credentials"]), 64*1024)
	// Actual copy, with an intentionally failed idempotency confirmation write,
	// must recover the committed row without re-sending a huge confirmation or
	// calculating warnings a second time.
	service.SetDefaultIdempotencyCoordinator(service.NewIdempotencyCoordinator(videoQuoteFailedIdempotencyStore{idemRepo}, service.DefaultIdempotencyConfig()))
	accountCopy := call(http.MethodPost, "/accounts/"+strconv.FormatInt(id, 10)+"/duplicate", "account-copy", nil)
	copiedAccount := read(accountCopy)
	require.Equal(t, "true", accountCopy.Header().Get("X-Idempotency-Recovered"))
	require.NotContains(t, copiedAccount, "video_price_warnings")
	require.NotContains(t, string(copiedAccount["credentials"]), "model_overrides")
	var copiedAccountID int64
	require.NoError(t, json.Unmarshal(copiedAccount["id"], &copiedAccountID))
	copiedDetail := read(call(http.MethodGet, "/accounts/"+strconv.FormatInt(copiedAccountID, 10), "", nil))
	require.Contains(t, string(copiedDetail["credentials"]), "model_overrides")
	service.SetDefaultIdempotencyCoordinator(coordinator)
	secondary := mustCreateGroup(t, client, &service.Group{Name: g.Name + "-secondary", Platform: service.PlatformOpenAI})
	require.NoError(t, accounts.BindGroups(ctx, id, []int64{g.ID, secondary.ID}))
	// The existing BindGroups prior-membership read identifies a no-op even
	// when explicit IDs did not require full-account prefetch.
	before = probe.queries
	updated := read(call(http.MethodPost, "/accounts/bulk-update", "", map[string]any{"account_ids": []int64{id}, "group_ids": []int64{secondary.ID, g.ID}, "confirm_mixed_channel_risk": true}))
	require.NotContains(t, updated, "video_price_warnings")
	require.Equal(t, before+1, probe.queries, "only existing group existence read, no comparison fallback")
	var preferredID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT group_id FROM account_groups WHERE account_id=$1 ORDER BY priority LIMIT 1", id).Scan(&preferredID))
	require.Equal(t, secondary.ID, preferredID, "reorder still writes original priorities")
	// Two successful items and one invalid item share the cap and collection query.
	a, b, bad := makeRequest(g.Name+"-a", mapping), makeRequest(g.Name+"-b", mapping), makeRequest(g.Name+"-bad", mapping)
	bad.Credentials["openai_videos"].(map[string]any)["timing_note"] = strings.Repeat("界", 201)
	batch := map[string]any{"accounts": []admin.CreateAccountRequest{a, b, bad}}
	before = probe.queries
	batchData := read(call(http.MethodPost, "/accounts/batch", "batch", batch))
	require.Equal(t, "2", string(batchData["success"]))
	require.Equal(t, "1", string(batchData["failed"]))
	require.Equal(t, "202", string(batchData["video_price_warning_total"]))
	require.Equal(t, "true", string(batchData["video_price_warning_truncated"]))
	var warnings []service.VideoRelayPriceWarning
	require.NoError(t, json.Unmarshal(batchData["video_price_warnings"], &warnings))
	require.Len(t, warnings, 200)
	for _, w := range warnings {
		require.Equal(t, "below_threshold", w.Reason)
		require.NotEqual(t, bad.Name, w.AccountName)
	}
	require.Equal(t, before+1, probe.queries)
	replayBatch := call(http.MethodPost, "/accounts/batch", "batch", batch)
	require.Equal(t, "true", replayBatch.Header().Get("X-Idempotency-Replayed"))
	require.NotContains(t, read(replayBatch), "video_price_warnings")
	require.Equal(t, before+1, probe.queries)
	// Real group copy preserves ordered cards and bindings without changing source.
	path := "/groups/" + strconv.FormatInt(g.ID, 10) + "/duplicate"
	copied := read(call(http.MethodPost, path, "group-copy", nil))
	require.Contains(t, copied, "video_price_warnings")
	require.NotContains(t, string(copied["model_pricing"]), "video_rules")
	var copyID int64
	require.NoError(t, json.Unmarshal(copied["id"], &copyID))
	copyGroup, err := groups.GetByID(ctx, copyID)
	require.NoError(t, err)
	require.Equal(t, g.ModelPricing, copyGroup.ModelPricing)
	require.EqualValues(t, 4, copyGroup.AccountCount)
	before = probe.queries
	copyReplay := call(http.MethodPost, path, "group-copy", nil)
	require.Equal(t, "true", copyReplay.Header().Get("X-Idempotency-Replayed"))
	require.NotContains(t, read(copyReplay), "video_price_warnings")
	require.Equal(t, before, probe.queries)
	// Bypass only the idempotency result cache, retaining the same operation
	// identity, to exercise the service's already-committed recovery path.
	service.SetDefaultIdempotencyCoordinator(nil)
	serviceRecovery := call(http.MethodPost, path, "group-copy", nil)
	recovered := read(serviceRecovery)
	require.Equal(t, "true", serviceRecovery.Header().Get("X-Idempotency-Recovered"))
	require.Equal(t, copied["id"], recovered["id"])
	require.NotContains(t, recovered, "video_price_warnings")
	service.SetDefaultIdempotencyCoordinator(coordinator)
	// The final rule group cannot be moved to a non-OpenAI platform by a partial update.
	invalidPlatform := call(http.MethodPut, "/groups/"+strconv.FormatInt(copyID, 10), "", map[string]any{"platform": "grok"})
	require.Equal(t, http.StatusBadRequest, invalidPlatform.Code, invalidPlatform.Body.String())
	groupLimit := append([]service.ChannelModelPricing(nil), copyGroup.ModelPricing...)
	groupLimit[0].VideoRules = make([]service.VideoRelayPriceRule, 65)
	for i := range groupLimit[0].VideoRules {
		groupLimit[0].VideoRules[i] = service.VideoRelayPriceRule{Resolution: "720p", MinSeconds: i + 1, MaxSeconds: i + 1, Unit: service.VideoRelayPricePerItem, Price: &price}
	}
	tooMany := call(http.MethodPut, "/groups/"+strconv.FormatInt(copyID, 10), "", map[string]any{"model_pricing": groupLimit})
	require.Equal(t, http.StatusBadRequest, tooMany.Code, tooMany.Body.String())
	require.Contains(t, tooMany.Body.String(), "video_rules")
	updatedCopy := read(call(http.MethodPut, "/groups/"+strconv.FormatInt(copyID, 10), "", map[string]any{"model_pricing": []service.ChannelModelPricing{}}))
	require.NotContains(t, updatedCopy, "video_price_warnings", "deleting the last card closes video sales; no bogus missing-price warning")
	source, err := groups.GetByID(ctx, g.ID)
	require.NoError(t, err)
	require.Equal(t, g.ModelPricing, source.ModelPricing)
}

func TestVideoRelayBulkQuoteUsesFinalMappingAndPassthrough(t *testing.T) {
	ctx := context.Background()
	task := newVideoRelayTask(t, 10, 1)
	client := testEntClient(t)
	probe := &videoQuoteSQLProbe{sqlExecutor: integrationDB}
	groups := newGroupRepositoryWithSQL(client, probe)
	accounts := NewAdminAccountRepository(client, integrationDB, nil)
	g, err := groups.GetByID(ctx, task.GroupID)
	require.NoError(t, err)
	g.RateMultiplier = 1
	price := 0.1
	g.ModelPricing = []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"public-a", "public-b"}, BillingMode: service.BillingModeVideo, VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 5, Unit: service.VideoRelayPricePerItem, Price: &price}}}}
	require.NoError(t, groups.Update(ctx, g))
	a, err := accounts.GetByID(ctx, task.AccountID)
	require.NoError(t, err)
	a.Credentials = map[string]any{"base_url": "https://fixture.invalid", "api_key": "fixture-only", "openai_capabilities": []string{"videos"}, "model_mapping": map[string]any{"public-a": "base"},
		"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 5, "default_seconds": 5, "cost_rules": []map[string]any{{"resolution": "720p", "min_seconds": 5, "max_seconds": 5, "unit": "per_item", "price": 1}}}}
	a.Extra = map[string]any{"openai_passthrough": true}
	require.NoError(t, accounts.Update(ctx, a))
	require.NoError(t, accounts.BindGroups(ctx, a.ID, []int64{g.ID}))
	cfg := &config.Config{RunMode: config.RunModeStandard}
	svc := newAdminServiceForTest(cfg, nil, groups, accounts, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := admin.ProvideAccountHandler(cfg, svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.POST("/accounts/bulk-update", h.BulkUpdate)
	save := func(changes map[string]any) []service.VideoRelayPriceWarning {
		changes["account_ids"] = []int64{a.ID}
		data, err := json.Marshal(changes)
		require.NoError(t, err)
		replay := videoRelayAuditRequest(router, "fixture", http.MethodPost, "/accounts/bulk-update", string(data))
		require.Equal(t, http.StatusOK, replay.Code, replay.Body.String())
		var result struct {
			Data struct {
				Success  int
				Warnings []service.VideoRelayPriceWarning `json:"video_price_warnings"`
			}
		}
		require.NoError(t, json.Unmarshal(replay.Body.Bytes(), &result))
		require.Equal(t, 1, result.Data.Success)
		return result.Data.Warnings
	}
	before := probe.queries
	warnings := save(map[string]any{"credentials": map[string]any{"model_mapping": map[string]any{"public-b": "base", "image-no-video-price": "image-base"}}, "extra": map[string]any{"openai_passthrough": false}})
	require.Len(t, warnings, 1)
	require.Equal(t, "public-b", warnings[0].Model)
	require.Equal(t, "below_threshold", warnings[0].Reason)
	require.Equal(t, before, probe.queries, "reuse existing full account/group prefetch, no collection fallback")
	saved, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, saved.IsOpenAIPassthroughEnabled())
	require.False(t, saved.IsModelSupported("public-a"))
	require.True(t, saved.IsModelSupported("public-b"))
	// The explicit admission switch is relevant without any credential edit.
	// This path lacks a preloaded account; compare final observed data in the
	// one already-authorized collection fallback, not another preliminary read.
	before = probe.queries
	warnings = save(map[string]any{"extra": map[string]any{"openai_passthrough": true}})
	require.Len(t, warnings, 2)
	require.Equal(t, "public-a", warnings[0].Model)
	require.Equal(t, "public-b", warnings[1].Model)
	require.Equal(t, before+1, probe.queries)
}
