//go:build integration && !red_old

package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/accountgroup"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	dbmigrations "github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestVideoPresentationAdditiveMigrationAndOldWrite(t *testing.T) {
	ctx := context.Background()
	tx := testTx(t)
	// A pre-migration relation with the old columns only. This transaction's
	// temporary table shadows the test database's current groups relation.
	_, err := tx.ExecContext(ctx, `CREATE TEMP TABLE groups(id bigint PRIMARY KEY, name text, model_pricing jsonb) ON COMMIT DROP;
	INSERT INTO groups VALUES(1,'original','[{"models":["video-a"],"billing_mode":"video","per_request_price":1}]')`)
	require.NoError(t, err)
	var before, after string
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT md5(model_pricing::text) FROM groups WHERE id=1").Scan(&before))
	migration, err := dbmigrations.FS.ReadFile("271_video_presentation.sql")
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	var nullable bool
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT video_presentation IS NULL,md5(model_pricing::text) FROM groups WHERE id=1").Scan(&nullable, &after))
	require.True(t, nullable)
	require.Equal(t, before, after)
	_, err = tx.ExecContext(ctx, `UPDATE groups SET video_presentation='{"video-a":{"note":"Recommended","rank":1}}' WHERE id=1`)
	require.NoError(t, err)
	// Old program's explicit column reads and writes do not know the new column.
	var oldPrice string
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT model_pricing::text FROM groups WHERE id=1").Scan(&oldPrice))
	_, err = tx.ExecContext(ctx, "UPDATE groups SET name='old-version-edit',model_pricing=$1::jsonb WHERE id=1", oldPrice)
	require.NoError(t, err)
	var presentation string
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT video_presentation::text FROM groups WHERE id=1").Scan(&presentation))
	require.JSONEq(t, `{"video-a":{"note":"Recommended","rank":1}}`, presentation)
	_, err = tx.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	require.NoError(t, tx.QueryRowContext(ctx, "SELECT video_presentation::text FROM groups WHERE id=1").Scan(&presentation))
	require.JSONEq(t, `{"video-a":{"note":"Recommended","rank":1}}`, presentation)
}

func TestVideoPresentationMigrationLockTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// This is an isolated schema/table in the integration test database.
	_, err := integrationDB.ExecContext(ctx, `CREATE SCHEMA video_presentation_271_test; CREATE TABLE video_presentation_271_test.groups(id bigint)`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DROP SCHEMA video_presentation_271_test CASCADE")
	})
	holder, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer holder.Rollback()
	_, err = holder.ExecContext(ctx, "LOCK TABLE video_presentation_271_test.groups IN ACCESS SHARE MODE")
	require.NoError(t, err)
	migrator, err := integrationDB.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer migrator.Rollback()
	_, err = migrator.ExecContext(ctx, "SET LOCAL search_path TO video_presentation_271_test")
	require.NoError(t, err)
	migration, err := dbmigrations.FS.ReadFile("271_video_presentation.sql")
	require.NoError(t, err)
	_, err = migrator.ExecContext(ctx, string(migration))
	var pgErr *pq.Error
	require.ErrorAs(t, err, &pgErr)
	require.Equal(t, "55P03", string(pgErr.Code))
	require.NoError(t, migrator.Rollback())
	require.NoError(t, holder.Rollback())
	var columns int
	require.NoError(t, integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='video_presentation_271_test' AND table_name='groups' AND column_name='video_presentation'`).Scan(&columns))
	require.Zero(t, columns)
}

func TestVideoSettingsLockedUpdatePreservesErrorStateAndBindings(t *testing.T) {
	tx := testEntTx(t)
	ctx := dbent.NewTxContext(context.Background(), tx)
	repo := newAccountRepositoryWithSQL(tx.Client(), tx, nil)
	group := mustCreateGroup(t, tx.Client(), &service.Group{Name: "video-settings-locked-group", Platform: service.PlatformOpenAI, RateMultiplier: 1})
	a := mustCreateAccount(t, tx.Client(), &service.Account{Name: "video-settings-locked-account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusError, Schedulable: true, Credentials: map[string]any{"api_key": "synthetic", "base_url": "https://example.com/v1"}})
	_, err := tx.Client().AccountGroup.Create().SetAccountID(a.ID).SetGroupID(group.ID).Save(ctx)
	require.NoError(t, err)
	locked, err := repo.GetVideoSettingsAccountForUpdate(ctx, a.ID)
	require.NoError(t, err)
	require.Contains(t, locked.GroupIDs, group.ID)
	require.True(t, locked.Schedulable)
	locked.Credentials[service.OpenAIVideoRelayCredentialsKey] = map[string]any{"resolutions": []string{"720p"}}
	require.NoError(t, repo.PatchVideoSettingsLocked(ctx, locked))
	after, err := repo.GetByID(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, service.StatusError, after.Status)
	require.True(t, after.Schedulable)
	require.Equal(t, a.Name, after.Name)
	require.Equal(t, []int64{group.ID}, after.GroupIDs)
	require.Equal(t, "synthetic", after.GetCredential("api_key"))
	var raw []byte
	// The lightweight projection reads the same account and setting, never the real key.
	choices, err := repo.ListVideoRepairAccounts(ctx, group.ID, 21, 0)
	require.NoError(t, err)
	require.Len(t, choices, 1)
	raw, err = json.Marshal(choices[0].Credentials)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "synthetic")
	require.Equal(t, "configured", choices[0].GetCredential("api_key"))
}

func TestVideoPresentationOrdinaryGroupUpdateDoesNotOverwrite(t *testing.T) {
	tx := testEntTx(t)
	ctx := context.Background()
	repo := newGroupRepositoryWithSQL(tx.Client(), tx)
	g := &service.Group{Name: "video-presentation-group", Platform: service.PlatformOpenAI, SubscriptionType: service.SubscriptionTypeStandard, Status: service.StatusActive, RateMultiplier: 1,
		VideoPresentation: map[string]service.VideoModelPresentation{"video-a": {Note: "recommended", Rank: 1}}}
	require.NoError(t, repo.Create(ctx, g))
	got, err := repo.GetByIDLite(ctx, g.ID)
	require.NoError(t, err)
	require.Equal(t, g.VideoPresentation, got.VideoPresentation)
	// An old-style full update with no new field is allowed to edit the name.
	got.VideoPresentation = nil
	got.Name = "video-presentation-renamed"
	require.NoError(t, repo.Update(ctx, got))
	after, err := repo.GetByIDLite(ctx, g.ID)
	require.NoError(t, err)
	require.Equal(t, g.VideoPresentation, after.VideoPresentation)
	require.Equal(t, "video-presentation-renamed", after.Name)
}

func TestVideoCatalogPanelWritesRealConfigurationAndInvalidatesCaches(t *testing.T) {
	ctx := context.Background()
	client, db := scopedConfigMeasuredClient(t)
	groups := newGroupRepositoryWithSQL(client, db)
	scheduler := NewSchedulerCache(testRedis(t))
	accounts := NewAdminAccountRepository(client, db, scheduler)
	keyRepo := NewAPIKeyRepository(client, db)
	keyCache := NewAPIKeyCache(testRedis(t))
	cfg := &config.Config{RunMode: config.RunModeStandard}
	cfg.APIKeyAuth.L2TTLSeconds = 60
	users := NewUserRepository(client, db)
	subs := NewUserSubscriptionRepository(client)
	rates := NewUserGroupRateRepository(db)
	keys := service.NewAPIKeyService(keyRepo, users, groups, subs, rates, keyCache, cfg)
	price := 0.5
	g := &service.Group{Name: "video-panel-real-group", Platform: service.PlatformOpenAI, Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, RateMultiplier: 1, AllowImageGeneration: true, ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"video-panel"}, BillingMode: service.BillingModeVideo, PerRequestPrice: &price}}}
	require.NoError(t, groups.Create(ctx, g))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", g.ID)
	})
	user := mustCreateUser(t, client, &service.User{Email: "video-panel-real@example.invalid"})
	t.Cleanup(func() { _, _ = integrationDB.ExecContext(ctx, "DELETE FROM users WHERE id=$1", user.ID) })
	key := &service.APIKey{UserID: user.ID, GroupID: &g.ID, Key: "synthetic-video-panel-key", Name: "fixture", Status: service.StatusActive}
	require.NoError(t, keyRepo.Create(ctx, key))
	digest := sha256.Sum256([]byte(key.Key))
	cacheKey := hex.EncodeToString(digest[:])
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM api_keys WHERE id=$1", key.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM auth_cache_invalidation_outbox WHERE cache_key=$1", cacheKey)
	})
	a := mustCreateAccount(t, client, &service.Account{Name: "video-panel-real-account", Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey, Status: service.StatusError, Schedulable: true, Credentials: map[string]any{"api_key": "synthetic-provider-value", "base_url": "https://example.com/v1", "openai_capabilities": []string{"videos"}, "model_mapping": map[string]any{"video-panel": "video-base"}, "openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5, "cost_rules": []any{map[string]any{"min_seconds": 5, "max_seconds": 10, "unit": "per_second", "price": 0.1, "has_reference_video": false}}}}})
	_, err := client.AccountGroup.Create().SetAccountID(a.ID).SetGroupID(g.ID).Save(ctx)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1", a.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", a.ID)
	})
	adminSvc := newAdminServiceForTest(cfg, nil, groups, accounts, nil, keyRepo, nil, nil, nil, nil, nil, nil, keys, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	ah := adminhandler.NewAccountHandler(adminSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, users, subs, rates, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	catalogService := service.ProvideModelPlazaService(nil, groups, nil, nil, nil, gateway)
	gh := adminhandler.NewGroupHandlerWithVideo(adminSvc, nil, nil, cfg, catalogService)
	plaza := handler.NewModelPlazaHandler(catalogService, keys, nil)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		if c.Query("restricted") == "1" {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full", "groups.pricing.write"}, AllGroups: true}}}}))
		}
		if c.Query("viewer") == "1" {
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID})
			c.Set("video_catalog_viewer", middleware.VideoCatalogViewer{})
		}
		c.Next()
	})
	r.PATCH("/api/v1/admin/groups/:id", gh.PatchScopedGroupPricing)
	writeOnly := gin.New()
	writeOnly.Use(func(c *gin.Context) {
		rule := adminaccess.Rule{Permissions: []string{adminaccess.VideoOfficialWrite}, GroupIDs: []int64{g.ID}, VideoOfficialModels: []string{"video-panel"}}
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{rule}}}))
	})
	writeOnly.GET("/api/v1/admin/groups/:id", gh.ScopedAdminKeyGroupModels, func(c *gin.Context) { c.Status(500) })
	writeOnly.PATCH("/api/v1/admin/groups/:id", gh.PatchScopedGroupPricing)
	ops := gin.New()
	ops.Use(func(c *gin.Context) {
		rule := adminaccess.Rule{Permissions: []string{adminaccess.VideoOfficialRead, adminaccess.VideoOfficialWrite, adminaccess.VideoSaleRead, adminaccess.VideoSaleWrite}, GroupIDs: []int64{g.ID}, Platforms: []string{"openai"}, VideoOfficialModels: []string{"video-panel"}, VideoSaleModels: []string{"video-panel"}}
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{rule}}}))
	})
	ops.PATCH("/api/v1/admin/groups/:id", gh.PatchScopedGroupPricing)
	ops.GET("/api/v1/admin/groups/:id", gh.ScopedAdminKeyGroupModels, func(c *gin.Context) { c.Status(500) })
	r.PATCH("/api/v1/admin/accounts/:id/video-settings", ah.PatchVideoSettings)
	r.GET("/api/v1/admin/video-models", plaza.GetAdminVideoCatalog)
	r.GET("/api/v1/admin/video-models/repair-accounts", plaza.GetVideoRepairAccounts)
	r.GET("/api/v1/user/video-models", plaza.GetUserVideoCatalog)
	groupPath := fmt.Sprintf("/api/v1/admin/groups/%d", g.ID)
	accountPath := fmt.Sprintf("/api/v1/admin/accounts/%d/video-settings", a.ID)
	catalogPath := fmt.Sprintf("/api/v1/admin/video-models?group_id=%d", g.ID)
	repairPath := fmt.Sprintf("/api/v1/admin/video-models/repair-accounts?group_id=%d", g.ID)

	first, err := keys.GetByKey(ctx, key.Key)
	require.NoError(t, err)
	require.Empty(t, first.Group.VideoPresentation)
	_, err = keyCache.GetAuthCache(ctx, cacheKey)
	require.NoError(t, err, "auth snapshot must be warm in real Redis")
	current, err := groups.GetByIDLite(ctx, g.ID)
	require.NoError(t, err)
	patch := fmt.Sprintf(`{"expected_updated_at":%q,"video_presentation_patch":{"notes":{"video-panel":"recommended"},"order":["video-panel"]}}`, current.UpdatedAt.Format(time.RFC3339Nano))
	w := scopedConfigHTTPRequest(r, "PATCH", groupPath, patch)
	data := scopedConfigData(t, w)
	require.Equal(t, 3, scopedConfigSQLCount(t, w), "one locked read, one returning update, one key-list read")
	require.Contains(t, string(data["video_presentation"]), "recommended")
	_, err = keyCache.GetAuthCache(ctx, cacheKey)
	require.Error(t, err, "saved presentation must invalidate cached snapshot")
	latest, err := keys.GetByKey(ctx, key.Key)
	require.NoError(t, err)
	require.Equal(t, "recommended", latest.Group.VideoPresentation["video-panel"].Note)
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "PATCH", groupPath, patch).Code)
	require.Equal(t, 403, scopedConfigHTTPRequest(r, "PATCH", groupPath+"?restricted=1", patch).Code)
	require.Equal(t, 403, scopedConfigHTTPRequest(r, "GET", catalogPath+"&restricted=1", "").Code)
	require.Equal(t, 403, scopedConfigHTTPRequest(r, "GET", repairPath+"&restricted=1", "").Code)
	// Actual price write stays on the existing locked group PATCH with the
	// same auth cache invalidation and preserves the separately stored note.
	current, err = groups.GetByIDLite(ctx, g.ID)
	require.NoError(t, err)
	pricePatch := fmt.Sprintf(`{"expected_updated_at":%q,"model_pricing_patch":{"upsert":[{"platform":"openai","models":["video-panel"],"billing_mode":"video","per_request_price":0.8}]}}`, current.UpdatedAt.Format(time.RFC3339Nano))
	w = scopedConfigHTTPRequest(r, "PATCH", groupPath, pricePatch)
	scopedConfigData(t, w)
	require.Equal(t, 3, scopedConfigSQLCount(t, w))
	latest, err = keys.GetByKey(ctx, key.Key)
	require.NoError(t, err)
	require.Equal(t, "recommended", latest.Group.VideoPresentation["video-panel"].Note)
	require.Equal(t, 0.8, *latest.Group.ModelPricing[0].PerRequestPrice)
	// Active account makes both directories return the real combination.
	_, err = client.Account.UpdateOneID(a.ID).SetStatus(service.StatusActive).Save(ctx)
	require.NoError(t, err)
	require.Equal(t, 401, scopedConfigHTTPRequest(r, "GET", "/api/v1/user/video-models", "").Code)
	w = scopedConfigHTTPRequest(r, "GET", "/api/v1/user/video-models?viewer=1", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "video-panel")
	require.Contains(t, w.Body.String(), "recommended")
	require.NotContains(t, w.Body.String(), "price_cards")
	require.NotContains(t, w.Body.String(), `"source":`)
	for _, field := range []string{`"cost":`, "model_costs", "cost_rules", "margin_percent", "reference_margin_percent", "reference_cost_per_second", "cost_reason", "cost_unavailable", "price_warning_margin_percent"} {
		require.NotContains(t, w.Body.String(), field)
	}

	require.NotContains(t, w.Body.String(), "synthetic-provider-value")
	w = scopedConfigHTTPRequest(r, "GET", catalogPath, "")
	adminCatalog := scopedConfigData(t, w)
	var selected service.AdminVideoCatalogGroup
	require.NoError(t, json.Unmarshal(adminCatalog["selected"], &selected))
	require.Len(t, selected.Models, 1)
	require.Equal(t, 0.8, selected.Models[0].Video.Combinations[0].Price.Amount)
	require.Equal(t, "video-base", selected.Models[0].Source.Accounts[0].BaseModel)
	require.NotContains(t, w.Body.String(), "synthetic-provider-value")
	require.Contains(t, w.Body.String(), "model_costs")
	require.Equal(t, 50, selected.PriceWarningMarginPercent)
	require.NotEmpty(t, selected.Models[0].OfficialSlots)
	officialPatch := fmt.Sprintf(`{"expected_updated_at":%q,"video_presentation_patch":{"official_comparisons":{"video-panel":{%q:{"amount":2,"discount":4}}}}}`,
		selected.UpdatedAt.Format(time.RFC3339Nano), selected.Models[0].OfficialSlots[0].Key)
	view := scopedConfigData(t, scopedConfigHTTPRequest(ops, "GET", groupPath+"?video_view=official", ""))
	require.Contains(t, string(view["video_models"]), "official_slots")
	require.Contains(t, string(view["video_models"]), "missing")
	require.NotContains(t, string(view["video_models"]), "account_id")
	require.NotContains(t, string(view["video_models"]), "recommended")
	require.Equal(t, 403, scopedConfigHTTPRequest(ops, "PATCH", groupPath, patch).Code)
	beforeOfficial, err := keyCache.GetAuthCache(ctx, cacheKey)
	require.NoError(t, err)
	w = scopedConfigHTTPRequest(r, "PATCH", groupPath, officialPatch)
	data = scopedConfigData(t, w)
	require.Contains(t, string(data["video_presentation"]), "official_comparisons")
	require.Equal(t, 2, scopedConfigSQLCount(t, w), "pure comparison save does not list or invalidate keys")
	afterOfficial, err := keyCache.GetAuthCache(ctx, cacheKey)
	require.NoError(t, err)
	require.Equal(t, beforeOfficial, afterOfficial)
	w = scopedConfigHTTPRequest(r, "GET", "/api/v1/user/video-models?viewer=1", "")
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"discount":4`)
	require.NotContains(t, w.Body.String(), `"official_slots"`)
	// A statistics-only change must invalidate a warm Key without changing
	// the existing note, price or official comparison.
	require.NotEmpty(t, selected.Models[0].Supply)
	now := time.Now().UTC().Truncate(time.Second)
	percent := 87.5
	manual := &service.VideoSuccessManual{Supply: selected.Models[0].Supply, Manual: []service.VideoSuccessRecord{{
		Scope: "720p", Kind: "output", RealOnly: true, Start: now.Add(-time.Hour), End: now,
		UpdatedAt: now, ExpiresAt: now.Add(time.Hour), Percent: &percent,
	}}}
	for _, value := range []*service.VideoSuccessManual{manual, nil} {
		raw, marshalErr := json.Marshal(value)
		require.NoError(t, marshalErr)
		body := fmt.Sprintf(`{"expected_updated_at":%s,"video_presentation_patch":{"success":{"video-panel":%s}}}`, data["updated_at"], raw)
		w = scopedConfigHTTPRequest(r, "PATCH", groupPath, body)
		data = scopedConfigData(t, w)
		require.Equal(t, 3, scopedConfigSQLCount(t, w))
		require.Contains(t, string(data["video_presentation"]), "official_comparisons")
		_, err = keyCache.GetAuthCache(ctx, cacheKey)
		require.Error(t, err)
		latest, err = keys.GetByKey(ctx, key.Key)
		require.NoError(t, err)
		require.Equal(t, "recommended", latest.Group.VideoPresentation["video-panel"].Note)
		require.Equal(t, value, latest.Group.VideoPresentation["video-panel"].Success)
		catalog, catalogErr := gateway.VideoCatalogForKey(ctx, latest)
		require.NoError(t, catalogErr)
		require.NotNil(t, catalog["video-panel"])
		row := catalog["video-panel"].Combinations[0]
		require.Equal(t, 0.8, row.Price.Amount)
		if value != nil {
			require.NotNil(t, row.UpstreamSuccess)
			require.Equal(t, percent, row.UpstreamSuccess.Percent)
		} else {
			require.Nil(t, row.UpstreamSuccess)
		}
		_, err = keyCache.GetAuthCache(ctx, cacheKey)
		require.NoError(t, err)
	}
	version := data["updated_at"]
	op := func(action string) string {
		return fmt.Sprintf(`{"expected_updated_at":%s,"video_sale_patch":{"model":"video-panel","action":%q}}`, version, action)
	}
	require.Equal(t, 403, scopedConfigHTTPRequest(ops, "PATCH", groupPath, op("delist")).Code)
	require.Equal(t, 409, scopedConfigHTTPRequest(ops, "PATCH", groupPath, officialPatch).Code)
	for _, action := range []string{"pause", "resume"} {
		saved := scopedConfigData(t, scopedConfigHTTPRequest(ops, "PATCH", groupPath, op(action)))
		version = saved["updated_at"]
		require.NotContains(t, saved, "video_presentation")
		refreshed, e := keys.GetByKey(ctx, key.Key)
		require.NoError(t, e)
		require.Equal(t, action == "pause", refreshed.Group.VideoPaused("video-panel"))
		forKey, e := gateway.VideoCatalogForKey(ctx, refreshed)
		require.NoError(t, e)
		require.Equal(t, action == "resume", forKey["video-panel"] != nil)
		status := scopedConfigData(t, scopedConfigHTTPRequest(ops, "GET", groupPath+"?video_view=sale", ""))
		require.Contains(t, string(status["video_models"]), map[string]string{"pause": "paused", "resume": "selling"}[action])
	}
	versionOnly := scopedConfigData(t, scopedConfigHTTPRequest(writeOnly, "GET", groupPath, ""))
	require.Len(t, versionOnly, 2)
	require.Contains(t, versionOnly, "id")
	version = versionOnly["updated_at"]
	require.Equal(t, 404, scopedConfigHTTPRequest(writeOnly, "GET", groupPath+"?video_view=official", "").Code)
	for i, v := range []string{`{"unavailable":true}`, `{"unavailable":true}`, "null"} {
		body := fmt.Sprintf(`{"expected_updated_at":%s,"video_presentation_patch":{"official_comparisons":{"video-panel":{%q:%s}}}}`, version, selected.Models[0].OfficialSlots[0].Key, v)
		saved := scopedConfigData(t, scopedConfigHTTPRequest(writeOnly, "PATCH", groupPath, body))
		require.Len(t, saved, 2)
		require.Contains(t, saved, "id")
		if i == 1 {
			require.Equal(t, version, saved["updated_at"], "same value must not advance the version")
		}
		version = saved["updated_at"]
		require.NotContains(t, saved, "video_presentation")
		projected := scopedConfigData(t, scopedConfigHTTPRequest(ops, "GET", groupPath+"?video_view=official", ""))
		require.Len(t, projected, 3)
		var models map[string]map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(projected["video_models"], &models))
		require.Len(t, models, 1)
		require.Len(t, models["video-panel"], 6)
		require.JSONEq(t, "[]", string(models["video-panel"]["paused_keys"]), "resumed model has no paused tiers")
		for _, name := range []string{"official_comparisons", "official_slots", "preview", "unmatched_keys", "price_basis"} {
			require.Contains(t, models["video-panel"], name)
		}
		for _, hidden := range []string{"recommended", "account_id", "sources", "model_pricing", "price_cards", "cost_rules", "supply", "rank"} {
			require.NotContains(t, string(projected["video_models"]), hidden)
		}
		var savedAt, readAt time.Time
		require.NoError(t, json.Unmarshal(version, &savedAt))
		require.NoError(t, json.Unmarshal(projected["updated_at"], &readAt))
		require.True(t, savedAt.Equal(readAt))
		require.Equal(t, v != "null", strings.Contains(string(projected["video_models"]), `"unavailable":true`))
	}
	// A stopped/erroneous account is editable through the repair read and
	// must remain erroneous and schedulable after the narrow write.
	_, err = client.Account.UpdateOneID(a.ID).SetStatus(service.StatusError).Save(ctx)
	require.NoError(t, err)
	w = scopedConfigHTTPRequest(r, "GET", repairPath, "")
	repair := scopedConfigData(t, w)
	require.Equal(t, 1, scopedConfigSQLCount(t, w), "repair selection is one SQL")
	var sources []service.VideoSettingsSource
	require.NoError(t, json.Unmarshal(repair["accounts"], &sources))
	require.Len(t, sources, 1)
	require.NotContains(t, w.Body.String(), "synthetic-provider-value")
	require.NotContains(t, w.Body.String(), "cost_rules")
	spec := fmt.Sprintf(`{"group_id":%d,"target":"override","base_model":"video-base","expected_revision":%q,"spec":{"resolutions":["1080p"]}}`, g.ID, sources[0].ExpectedRevision)
	require.Equal(t, 403, scopedConfigHTTPRequest(r, "PATCH", accountPath+"?restricted=1", spec).Code)
	w = scopedConfigHTTPRequest(r, "PATCH", accountPath, spec)
	scopedConfigData(t, w)
	require.Equal(t, 10, scopedConfigSQLCount(t, w), "locked existing account/relations and update/outbox plus committed snapshot refresh")
	got, err := accounts.GetByID(ctx, a.ID)
	require.NoError(t, err)
	specification, valid := got.VideoRelaySettingsForModel("video-base")
	require.True(t, valid)
	require.Equal(t, []string{"1080p"}, specification.Resolutions)
	require.Equal(t, service.StatusError, got.Status)
	require.True(t, got.Schedulable)
	cached, err := scheduler.GetAccount(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, cached)
	specification, valid = cached.VideoRelaySettingsForModel("video-base")
	require.True(t, valid)
	require.Equal(t, []string{"1080p"}, specification.Resolutions)
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "PATCH", accountPath, spec).Code)
	w = scopedConfigHTTPRequest(r, "GET", repairPath, "")
	repair = scopedConfigData(t, w)
	require.NoError(t, json.Unmarshal(repair["accounts"], &sources))
	_, err = client.AccountGroup.Delete().Where(accountgroup.AccountIDEQ(a.ID)).Exec(ctx)
	require.NoError(t, err)
	spec = fmt.Sprintf(`{"group_id":%d,"target":"defaults","expected_revision":%q,"spec":{"resolutions":["720p"],"min_seconds":5,"max_seconds":15,"default_seconds":5}}`, g.ID, sources[0].ExpectedRevision)
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "PATCH", accountPath, spec).Code)
}
