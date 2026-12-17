//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"fmt"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/servertiming"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/server/routes"
	"github.com/gin-gonic/gin"
	"github.com/lib/pq"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Exercise the registered handlers over stable old-baseline types. The new
// capability assertions deliberately fail if these new tests are run on old
// code, while unrelated prior-batch RED targets still compile and run.
type scopedPricingCacheSpy struct {
	service.APIKeyAuthCacheInvalidator
	calls atomic.Int64
}

func (s *scopedPricingCacheSpy) InvalidateAuthCacheByGroupID(context.Context, int64) { s.calls.Add(1) }

func scopedConfigHTTPRequest(r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	collector := servertiming.New(time.Now())
	req = req.WithContext(servertiming.WithCollector(req.Context(), collector))
	r.ServeHTTP(w, req)
	w.Header().Set("X-Test-SQL-Timing", collector.HeaderValue(time.Now(), ""))
	return w
}
func scopedConfigData(t *testing.T, w *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	require.Equal(t, 200, w.Code, w.Body.String())
	t.Logf("fixture HTTP response bytes=%d; %s", w.Body.Len(), w.Header().Get("X-Test-SQL-Timing"))
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
	return envelope.Data
}

// Reuse the production connector/collector on an isolated real test database
// connection. The count excludes transaction control spans as documented.
func scopedConfigMeasuredClient(t *testing.T) (*dbent.Client, *sql.DB) {
	t.Helper()
	connector, err := pq.NewConnector(integrationDSN)
	require.NoError(t, err)
	db := sql.OpenDB(newServerTimingConnector(connector))
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close() })
	return client, db
}
func scopedConfigSQLCount(t *testing.T, w *httptest.ResponseRecorder) int {
	t.Helper()
	header := w.Header().Get("X-Test-SQL-Timing")
	match := regexp.MustCompile(`queries=([0-9]+)`).FindStringSubmatch(header)
	require.Len(t, match, 2, header)
	n, err := strconv.Atoi(match[1])
	require.NoError(t, err)
	t.Logf("actual SQL statements=%d; response bytes=%d", n, w.Body.Len())
	require.Contains(t, header, "calls=0")
	return n
}

func TestScopedGroupPricingIntegrationConcurrentPatch(t *testing.T) {
	ctx := context.Background()
	client, measuredDB := scopedConfigMeasuredClient(t)
	repo := newGroupRepositoryWithSQL(client, measuredDB)
	g := &service.Group{Name: fmt.Sprintf("scoped-pricing-%d", time.Now().UnixNano()), Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, SubscriptionType: service.SubscriptionTypeStandard}
	require.NoError(t, repo.Create(ctx, g))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM groups WHERE id=$1", g.ID)
	})
	_, err := integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
	require.NoError(t, err)
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"groups.pricing.read", "groups.pricing.write", "groups.status.write"}, GroupIDs: []int64{g.ID}, Platforms: []string{"openai"}}}}}
	cache := &scopedPricingCacheSpy{}
	admin := newAdminServiceForTest(nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, cache, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewGroupHandlerWithConfig(admin, nil, nil, nil)
	patch, ok := any(h).(interface{ PatchScopedGroupPricing(*gin.Context) })
	require.True(t, ok, "new group partial pricing route is missing")
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	r.GET("/api/v1/admin/groups/:id", h.ScopedAdminKeyGroupModels, h.GetByID)
	r.PATCH("/api/v1/admin/groups/:id", h.ScopedAdminKeyGroupModels, patch.PatchScopedGroupPricing)
	path := fmt.Sprintf("/api/v1/admin/groups/%d", g.ID)
	countEvents := func() int {
		var n int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM scheduler_outbox WHERE group_id=$1 AND event_type='group_changed'", g.ID).Scan(&n))
		return n
	}
	results := make(chan *httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i, name := range []string{"example-a", "example-b"} {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			results <- scopedConfigHTTPRequest(r, "PATCH", path, fmt.Sprintf(`{"model_pricing_patch":{"upsert":[{"models":[%q],"billing_mode":"per_request","per_request_price":%d}]}}`, name, i+1))
		}(i, name)
	}
	wg.Wait()
	close(results)
	for w := range results {
		scopedConfigData(t, w)
		require.Equal(t, 2, scopedConfigSQLCount(t, w), "one locked read and one write; cache invalidator is checked separately")
	}
	require.Zero(t, countEvents(), "pure price changes do not enqueue group lifecycle")
	require.EqualValues(t, 2, cache.calls.Load())
	wRead := scopedConfigHTTPRequest(r, "GET", path+"?include_channel_mapping=true", "")
	row := scopedConfigData(t, wRead)
	require.Equal(t, 1, scopedConfigSQLCount(t, wRead))
	var cards []service.ChannelModelPricing
	require.NoError(t, json.Unmarshal(row["model_pricing"], &cards))
	require.Len(t, cards, 2)
	require.JSONEq(t, "null", string(row["channel_mapping"]))
	var channelID int64
	require.NoError(t, integrationDB.QueryRowContext(ctx, `INSERT INTO channels(name,model_mapping,restrict_models,model_mapping_order) VALUES($1,$2,true,$3) RETURNING id`, g.Name, `{"openai":{"example-a":"example-upstream"},"anthropic":{"hidden":"other-platform"},"composite":{"never":"not-effective"}}`, `{"openai":["example-a"],"anthropic":["hidden"],"composite":["never"]}`).Scan(&channelID))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM channels WHERE id=$1", channelID)
	})
	_, err = integrationDB.ExecContext(ctx, "INSERT INTO channel_groups(channel_id,group_id) VALUES($1,$2)", channelID, g.ID)
	require.NoError(t, err)
	mapping := scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path+"?include_channel_mapping=true", ""))
	require.JSONEq(t, `{"mapping":{"openai":{"example-a":"example-upstream"}},"restrict_models":true,"order":{"openai":["example-a"]}}`, string(mapping["channel_mapping"]))
	composite := &service.Group{Name: g.Name + "-composite", Platform: "composite", Status: service.StatusActive, RateMultiplier: 1, SubscriptionType: service.SubscriptionTypeStandard}
	require.NoError(t, repo.Create(ctx, composite))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM channel_groups WHERE group_id=$1", composite.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", composite.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", composite.ID)
	})
	_, err = integrationDB.ExecContext(ctx, "INSERT INTO channel_groups(channel_id,group_id) VALUES($1,$2)", channelID, composite.ID)
	require.NoError(t, err)
	p.Policy.Rules = append(p.Policy.Rules, adminaccess.Rule{Permissions: []string{"groups.pricing.read"}, GroupIDs: []int64{composite.ID}, Platforms: []string{"composite"}})
	combined := scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", fmt.Sprintf("/api/v1/admin/groups/%d?include_channel_mapping=true", composite.ID), ""))
	require.JSONEq(t, `{"mapping":{"openai":{"example-a":"example-upstream"},"anthropic":{"hidden":"other-platform"}},"restrict_models":true,"order":{"openai":["example-a"],"anthropic":["hidden"]}}`, string(combined["channel_mapping"]))
	p.Policy.Rules = p.Policy.Rules[:1]
	require.Equal(t, 404, scopedConfigHTTPRequest(r, "GET", fmt.Sprintf("/api/v1/admin/groups/%d?include_channel_mapping=true", composite.ID), "").Code)

	p.Policy.GlobalPermissions = []string{"groups.read"}
	fullRequest := scopedConfigHTTPRequest(r, "GET", path+"?include_channel_mapping=true", "")
	full := scopedConfigData(t, fullRequest)
	require.Equal(t, 2, scopedConfigSQLCount(t, fullRequest))
	require.JSONEq(t, string(mapping["channel_mapping"]), string(full["channel_mapping"]))
	require.Contains(t, full, "subscription_type")
	p.Policy.GlobalPermissions = nil
	w := scopedConfigHTTPRequest(r, "PATCH", path, `{"status":"inactive","rate_multiplier":-1}`)
	require.Equal(t, 400, w.Code)
	after := scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	require.JSONEq(t, `"active"`, string(after["status"]))
	require.JSONEq(t, string(row["model_pricing"]), string(after["model_pricing"]))
	require.Zero(t, countEvents())
	require.EqualValues(t, 2, cache.calls.Load())
	noop := scopedConfigHTTPRequest(r, "PATCH", path, `{"status":"active"}`)
	scopedConfigData(t, noop)
	require.Equal(t, 1, scopedConfigSQLCount(t, noop))
	require.Zero(t, countEvents())
	require.EqualValues(t, 2, cache.calls.Load())
	state := scopedConfigHTTPRequest(r, "PATCH", path, `{"status":"inactive"}`)
	scopedConfigData(t, state)
	require.Equal(t, 3, scopedConfigSQLCount(t, state))
	require.Equal(t, 1, countEvents())
	require.EqualValues(t, 3, cache.calls.Load())
	after = scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	require.JSONEq(t, `"inactive"`, string(after["status"]))
	// An old full read remains compatible, but an explicit newly-authorized
	// price backup must never silently discard a future price field.
	_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET model_pricing=$2 WHERE id=$1`, g.ID, `[{"platform":"openai","models":["example-a"],"video_rules":[]}]`)
	require.NoError(t, err)
	p.Policy.GlobalPermissions = []string{"groups.read"}
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "GET", path+"?include_channel_mapping=true", "").Code)
	legacy := scopedConfigData(t, scopedConfigHTTPRequest(r, "GET", path, ""))
	require.NotContains(t, legacy, "channel_mapping")
	p.Policy.GlobalPermissions = nil
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "GET", path, "").Code)
	p.Policy.Rules[0].Platforms = []string{"anthropic"}
	require.Equal(t, 404, scopedConfigHTTPRequest(r, "GET", path+"?include_channel_mapping=true", "").Code)
	require.Equal(t, 404, scopedConfigHTTPRequest(r, "PATCH", path, `{"status":"active"}`).Code)
}

func TestScopedAdminKeyWindowIntegrationVersionAndCAS(t *testing.T) {
	ctx := context.Background()
	user := &service.User{Email: fmt.Sprintf("scoped-window-%d@example.invalid", time.Now().UnixNano()), PasswordHash: "example-test-hash", Role: service.RoleAdmin, Status: service.StatusActive, Concurrency: 1}
	require.NoError(t, NewUserRepository(testEntClient(t), integrationDB).Create(ctx, user))
	repo := NewScopedAdminKeyRepository(integrationDB)
	s := service.NewSettingService(nil, nil)
	s.SetScopedAdminKeyRepository(repo)
	expiry := time.Now().UTC().Add(6 * time.Hour).Truncate(time.Microsecond)
	raw, item, err := s.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "window test", Enabled: true, ExpiresAt: &expiry, AllowedIPs: []string{"192.0.2.1"}}, user.ID)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scoped_admin_api_keys WHERE id=$1", item.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", user.ID)
	})
	var initial map[string]json.RawMessage
	b, _ := json.Marshal(item)
	require.NoError(t, json.Unmarshal(b, &initial))
	require.JSONEq(t, "null", string(initial["enabled_until"]))
	h := adminhandler.NewSettingHandler(s, nil, nil, nil, nil, nil, nil)
	handler, ok := any(h).(interface{ UpdateScopedAdminKeyStatus(*gin.Context) })
	require.True(t, ok)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("auth_method", service.AuditAuthMethodJWT)
		c.Set(string(middleware.ContextKeyUserRole), service.RoleAdmin)
		c.Next()
	})
	r.PATCH("/api/v1/admin/settings/admin-api-keys/:id/status", handler.UpdateScopedAdminKeyStatus)
	path := "/api/v1/admin/settings/admin-api-keys/" + item.ID + "/status"
	status := func(enabled bool, hours int, version time.Time) *httptest.ResponseRecorder {
		input := map[string]any{"enabled": enabled, "expected_updated_at": version}
		if hours > 0 {
			input["hours"] = hours
		}
		raw, _ := json.Marshal(input)
		return scopedConfigHTTPRequest(r, "PATCH", path, string(raw))
	}
	pausedData := scopedConfigData(t, status(false, 0, item.UpdatedAt))
	var pausedVersion time.Time
	require.NoError(t, json.Unmarshal(pausedData["updated_at"], &pausedVersion))
	require.True(t, pausedVersion.After(item.UpdatedAt))
	_, err = s.AuthenticateScopedAdminKey(ctx, raw, "192.0.2.1")
	require.ErrorIs(t, err, service.ErrScopedAdminKeyInvalid)
	require.Equal(t, 409, status(true, 4, item.UpdatedAt).Code)
	activeData := scopedConfigData(t, status(true, 4, pausedVersion))
	var until time.Time
	require.NoError(t, json.Unmarshal(activeData["enabled_until"], &until))
	require.True(t, until.After(time.Now()))
	active, err := repo.GetScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	require.True(t, expiry.Equal(*active.ExpiresAt))
	require.Equal(t, item.AllowedIPs, active.AllowedIPs)
	_, err = s.AuthenticateScopedAdminKey(ctx, raw, "192.0.2.1")
	require.NoError(t, err)
	_, err = s.AuthenticateScopedAdminKey(ctx, raw, "198.51.100.1")
	require.ErrorIs(t, err, service.ErrScopedAdminKeyInvalid)
	require.ErrorIs(t, repo.TouchScopedAdminKey(ctx, active.ID, active.Hash, active.UpdatedAt, "192.0.2.1", until), service.ErrScopedAdminKeyNotFound)
	rotated, newItem, err := s.RotateScopedAdminKey(ctx, item.ID)
	require.NoError(t, err)
	b, _ = json.Marshal(newItem)
	var rotatedData map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(b, &rotatedData))
	require.JSONEq(t, string(activeData["enabled_until"]), string(rotatedData["enabled_until"]))
	scopedConfigData(t, status(false, 0, newItem.UpdatedAt))
	_, err = s.AuthenticateScopedAdminKey(ctx, rotated, "192.0.2.1")
	require.ErrorIs(t, err, service.ErrScopedAdminKeyInvalid)
}

func TestScopedConfigListIntegrationEmailScope(t *testing.T) {
	ctx := context.Background()
	repo := newAccountRepositoryWithSQL(testEntClient(t), integrationDB, nil)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	legacy := &service.Account{Name: "legacy-" + suffix, Platform: "openai", Type: "oauth", Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"email": "legacy-" + suffix + "@example.invalid", "model_mapping": map[string]any{"a": "b"}}}
	configOnly := &service.Account{Name: "config-" + suffix, Platform: "openai", Type: "apikey", Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"email": "hidden-" + suffix + "@example.invalid", "api_key": "FAKE_ONLY", "model_mapping": map[string]any{"c": "d"}}}
	for _, a := range []*service.Account{legacy, configOnly} {
		require.NoError(t, repo.Create(ctx, a))
		id := a.ID
		t.Cleanup(func() { _, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", id) })
	}
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{
		{Permissions: []string{"accounts.read"}, IncludeUngrouped: true, AccountTypes: []string{"oauth"}, Platforms: []string{"openai"}},
		{Permissions: []string{"accounts.config.read"}, IncludeUngrouped: true, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}},
		{Permissions: []string{"accounts.identity.read"}, IncludeUngrouped: true, AccountTypes: []string{"oauth", "apikey"}, Platforms: []string{"openai"}},
	}}}
	ctx = adminaccess.WithPrincipal(ctx, p)
	list := func(search string) ([]service.Account, int64) {
		items, n, err := repo.ScopedAdminList(ctx, pagination.PaginationParams{Page: 1, PageSize: 20}, "", "", "", search, 0)
		require.NoError(t, err)
		return items, n
	}
	items, n := list("hidden-" + suffix + "@example.invalid")
	require.Empty(t, items)
	require.Zero(t, n)
	items, n = list(configOnly.Name)
	require.EqualValues(t, 1, n)
	require.Len(t, items, 1)
	require.Equal(t, configOnly.ID, items[0].ID)
	require.NotContains(t, items[0].Credentials, "email")
	require.NotContains(t, items[0].Credentials, "api_key")
	items, n = list("legacy-" + suffix + "@example.invalid")
	require.EqualValues(t, 1, n)
	require.Len(t, items, 1)
	require.Equal(t, legacy.ID, items[0].ID)
	require.Contains(t, items[0].Credentials, "email")
}

type scopedConfigAuditCapture struct {
	service.AuditLogRepository
	mu    sync.Mutex
	items []*service.AuditLog
}

func TestGroupFullMultiEndpointConfigWrite(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)
	group := mustCreateGroup(t, client, &service.Group{Name: "multi-first-" + suffix, Platform: service.PlatformOpenAI})
	other := mustCreateGroup(t, client, &service.Group{Name: "multi-shared-" + suffix, Platform: service.PlatformOpenAI})
	users := NewUserRepository(client, integrationDB)
	user := mustCreateUser(t, client, &service.User{Email: "multi-config-" + suffix + "@example.invalid", Role: service.RoleAdmin})
	cache := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(client, integrationDB, cache)
	account := &service.Account{Name: "multi-config-" + suffix, Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI, Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{
		"api_key": "synthetic-group-key", "base_url": "https://synthetic-group.example.invalid",
		"openai_capabilities": []string{"media_multi_endpoint", "chat_completions", "videos", "images", "audio_speech"},
		"model_mapping":       map[string]any{"first": "before", "retained": "base"},
		"openai_videos": map[string]any{
			"resolutions": []string{"720p"}, "min_seconds": 2, "max_seconds": 8, "default_seconds": 5,
			"model_overrides": map[string]any{"retained": map[string]any{"default_seconds": 6}},
		},
	}}
	require.NoError(t, repo.Create(ctx, account))
	t.Cleanup(func() {
		for _, row := range []struct {
			query string
			id    int64
		}{
			{"DELETE FROM scoped_admin_api_keys WHERE created_by=$1", user.ID},
			{"DELETE FROM account_groups WHERE account_id=$1", account.ID},
			{"DELETE FROM scheduler_outbox WHERE account_id=$1", account.ID},
			{"DELETE FROM accounts WHERE id=$1", account.ID},
			{"DELETE FROM groups WHERE id=$1", group.ID},
			{"DELETE FROM groups WHERE id=$1", other.ID},
			{"DELETE FROM users WHERE id=$1", user.ID},
		} {
			_, err := integrationDB.ExecContext(ctx, row.query, row.id)
			require.NoError(t, err)
		}
	})
	mustBindAccountToGroup(t, client, account.ID, group.ID, 1)
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(NewScopedAdminKeyRepository(integrationDB))
	makeKey := func(groups ...int64) string {
		t.Helper()
		rules := make([]adminaccess.Rule, 0, len(groups))
		for _, groupID := range groups {
			rules = append(rules, adminaccess.Rule{Permissions: []string{"groups.full"}, GroupIDs: []int64{groupID}})
		}
		key, _, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "group config", Enabled: true, Policy: adminaccess.Policy{Rules: rules}}, user.ID)
		require.NoError(t, err)
		return key
	}
	localKey := makeKey(group.ID)
	sharedKey := makeKey(group.ID, other.ID)
	admin := newAdminServiceForTest(nil, nil, NewAdminGroupRepository(client, integrationDB), repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	capture := &scopedConfigAuditCapture{}
	audit := service.NewAuditLogService(capture, nil)
	audit.Start()
	t.Cleanup(audit.Stop)
	r := gin.New()
	auth := middleware.NewAdminAuthMiddleware(nil, service.NewUserService(users, nil, nil, nil), settings, audit)
	routes.RegisterAdminRoutes(r.Group("/api/v1"), &handler.Handlers{Admin: &handler.AdminHandlers{Account: h}}, auth,
		middleware.NewAuditLogMiddleware(audit), middleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() }), nil, nil)
	path := fmt.Sprintf("/api/v1/admin/accounts/%d", account.ID)
	request := func(ctx context.Context, method, key, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", key)
		r.ServeHTTP(w, req)
		return w
	}
	call := func(method, key, body string, status int) string {
		t.Helper()
		w := request(ctx, method, key, body)
		require.Equal(t, status, w.Code, w.Body.String())
		for _, secret := range []string{"synthetic-group-key", "https://synthetic-group.example.invalid", "synthetic-nested-value"} {
			require.NotContains(t, w.Body.String(), secret)
		}
		return w.Body.String()
	}
	stored := func() *service.Account {
		t.Helper()
		a, err := repo.GetByID(ctx, account.ID)
		require.NoError(t, err)
		return a
	}

	// Exercise the old failing PUT before depending on the separate detail fix.
	before := stored()
	call("PUT", localKey, `{"model_mapping_patch":{"upsert":{"first":"patched"}},"compact_model_mapping_patch":{"upsert":{"first":"compact-patched"}}}`, 200)
	current := stored()
	require.Equal(t, "patched", current.GetModelMapping()["first"])
	require.Equal(t, before.Credentials["openai_capabilities"], current.Credentials["openai_capabilities"])
	require.Equal(t, before.Credentials["openai_videos"], current.Credentials["openai_videos"])
	require.Equal(t, before.Credentials["api_key"], current.Credentials["api_key"])
	require.Contains(t, call("GET", localKey, "", 200), `"compact_model_mapping":{"first":"compact-patched"}`)
	// Extra selects the ordinary form using the same key.
	call("PUT", localKey, `{"extra":{"base_rpm":45}}`, 200)
	require.Contains(t, call("GET", localKey, "", 200), `"base_rpm":45`)

	before = stored()
	notifications := len(cache.setAccounts)
	t.Run("binding committed while the write waits", func(t *testing.T) {
		raceCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		tx, err := integrationDB.BeginTx(raceCtx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		var blocker int
		require.NoError(t, tx.QueryRowContext(raceCtx, "SELECT pg_backend_pid() FROM accounts WHERE id=$1 FOR UPDATE", account.ID).Scan(&blocker))
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- request(raceCtx, "PUT", localKey, `{"video_settings_patch":{"enabled":false}}`) }()
		require.Eventually(t, func() bool {
			var waiting bool
			err := integrationDB.QueryRowContext(raceCtx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)))`, blocker).Scan(&waiting)
			return err == nil && waiting
		}, 5*time.Second, 10*time.Millisecond)
		_, err = tx.ExecContext(raceCtx, "INSERT INTO account_groups (account_id,group_id,priority,created_at) VALUES ($1,$2,2,NOW())", account.ID, other.ID)
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		response := <-done
		require.Equal(t, 403, response.Code, response.Body.String())
	})
	require.Equal(t, before.Credentials, stored().Credentials)
	require.Len(t, cache.setAccounts, notifications)
	call("PUT", sharedKey, `{"video_settings_patch":{"enabled":false,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":4}}}`, 200)
	disabled := stored()
	require.False(t, disabled.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	for _, endpoint := range []service.OpenAIEndpointCapability{service.OpenAIEndpointCapabilityChatCompletions, service.OpenAIEndpointCapabilityImages, service.OpenAIEndpointCapabilityAudioSpeech} {
		require.True(t, disabled.SupportsOpenAIEndpointCapability(endpoint), endpoint)
	}
	require.Equal(t, before.Credentials["api_key"], disabled.Credentials["api_key"])
	require.Equal(t, before.Credentials["openai_videos"].(map[string]any)["model_overrides"], disabled.Credentials["openai_videos"].(map[string]any)["model_overrides"])
	require.Equal(t, disabled.Credentials, cache.accounts[account.ID].Credentials)
	call("PUT", sharedKey, `{"video_settings_patch":{"enabled":true}}`, 200)
	require.True(t, stored().SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	detail := call("GET", localKey, "", 200)
	require.Contains(t, detail, fmt.Sprintf(`"group_ids":[%d]`, group.ID))
	require.Contains(t, detail, `"default_seconds":4`)

	// A projected default row omits unknown data. Sending it back must not
	// silently replace a stored row that still has an unprojectable field.
	unsafe := stored()
	unsafe.Credentials["openai_videos"].(map[string]any)["hidden"] = "synthetic-nested-value"
	require.NoError(t, client.Account.UpdateOneID(account.ID).SetCredentials(unsafe.Credentials).Exec(ctx))
	partial := call("GET", sharedKey, "", 200)
	require.Contains(t, partial, `"video_settings_valid":false`)
	require.Contains(t, partial, `"default_seconds":4`)
	notifications = len(cache.setAccounts)
	conflict := call("PUT", sharedKey, `{"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":4}}}`, 409)
	require.Contains(t, conflict, "本次未保存")
	require.Equal(t, unsafe.Credentials, stored().Credentials)
	require.Len(t, cache.setAccounts, notifications)
	call("PUT", sharedKey, `{"model_mapping_patch":{"upsert":{"first":"after-partial"}}}`, 200)
	require.Equal(t, unsafe.Credentials["openai_videos"], stored().Credentials["openai_videos"])
	call("PUT", sharedKey, `{"video_settings_patch":{"enabled":false}}`, 200)
	disabled = stored()
	require.Equal(t, unsafe.Credentials["openai_videos"], disabled.Credentials["openai_videos"])
	require.False(t, disabled.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	call("PUT", sharedKey, `{"video_settings_patch":{"enabled":true}}`, 400)
	require.Equal(t, disabled.Credentials, stored().Credentials)

	call("PUT", localKey, `{"group_ids":[]}`, 200)
	require.Equal(t, []int64{other.ID}, stored().GroupIDs)
	call("GET", localKey, "", 404)
	audit.Stop()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	encoded, err := json.Marshal(capture.items)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "synthetic-nested-value")
	require.NotContains(t, string(encoded), "synthetic-group-key")
	require.Contains(t, string(encoded), `"field":"openai_videos"`)
	require.Contains(t, string(encoded), `"field":"videos_enabled"`)
}

func (a *scopedConfigAuditCapture) BatchInsert(_ context.Context, logs []*service.AuditLog) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.items = append(a.items, logs...)
	return int64(len(logs)), nil
}

func TestScopedConfigAccountIntegrationWriteAuditAndRollback(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	snapshot := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(client, integrationDB, snapshot)
	users := NewUserRepository(client, integrationDB)
	user := &service.User{Email: fmt.Sprintf("scoped-config-audit-%d@example.invalid", time.Now().UnixNano()), PasswordHash: "fake-test-hash", Role: service.RoleAdmin, Status: service.StatusActive, Concurrency: 1}
	require.NoError(t, users.Create(ctx, user))
	a := &service.Account{Name: fmt.Sprintf("scoped-config-account-%d", time.Now().UnixNano()), Type: "apikey", Platform: "openai", Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{
		"api_key": "FAKE_UPSTREAM_VALUE", "base_url": "https://private.example.invalid", "openai_capabilities": []string{"responses"},
		"model_mapping":         map[string]any{"old": "original", "other": "unchanged"},
		"compact_model_mapping": map[string]any{"compact-old": "compact-original", "other-compact": "unchanged-compact"},
	}, Extra: map[string]any{"private": "FAKE_EXTRA_VALUE", "actual_cost": 123.45}}
	require.NoError(t, repo.Create(ctx, a))
	keys := NewScopedAdminKeyRepository(integrationDB)
	settings := service.NewSettingService(nil, nil)
	settings.SetScopedAdminKeyRepository(keys)
	raw, keyItem, err := settings.CreateScopedAdminKey(ctx, service.ScopedAdminKeyInput{Name: "config audit test", Enabled: true, Policy: adminaccess.Policy{GlobalPermissions: []string{"models.pricing.defaults.read"}, Rules: []adminaccess.Rule{{Permissions: []string{"accounts.config.read", "accounts.model_config.write", "accounts.videos.write", "groups.pricing.read", "groups.pricing.write", "groups.status.write", "groups.list.read", "groups.models.read", "groups.models.write", "accounts.models.write", "accounts.status", "accounts.rate.write"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}}, user.ID)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scoped_admin_api_keys WHERE id=$1", keyItem.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", user.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
	})
	_, err = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
	require.NoError(t, err)
	admin := newAdminServiceForTest(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	capture := &scopedConfigAuditCapture{}
	audit := service.NewAuditLogService(capture, nil)
	audit.Start()
	t.Cleanup(audit.Stop)
	r := gin.New()
	r.Use(gin.HandlerFunc(middleware.NewAdminAuthMiddleware(nil, service.NewUserService(users, nil, nil, nil), settings, audit)))
	r.Use(gin.HandlerFunc(middleware.NewAuditLogMiddleware(audit)))
	r.GET("/api/v1/admin/accounts", h.ScopedAdminKeyAccounts, h.List)
	r.GET("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.GetByID)
	for _, route := range []string{"/api/v1/admin/accounts/data", "/api/v1/admin/accounts/:id/models", "/api/v1/admin/groups/:id/api-keys", "/api/v1/admin/payment/orders", "/api/v1/admin/usage", "/api/v1/admin/channels"} {
		r.GET(route, func(c *gin.Context) { t.Fatal("ungranted route reached handler") })
	}
	r.PUT("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.Update)
	path := fmt.Sprintf("/api/v1/admin/accounts/%d", a.ID)
	requests := 0
	changes := map[int]bool{}
	request := func(method, target, body string) *httptest.ResponseRecorder {
		requests++
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-api-key", raw)
		r.ServeHTTP(w, req)
		require.NotContains(t, w.Body.String(), "FAKE_UPSTREAM_VALUE")
		require.NotContains(t, w.Body.String(), "private.example.invalid")
		require.NotContains(t, w.Body.String(), "FAKE_EXTRA_VALUE")
		require.NotContains(t, w.Body.String(), "actual_cost")
		require.NotContains(t, w.Body.String(), "FAKE_NESTED_VALUE")
		return w
	}
	call := func(method, body string) *httptest.ResponseRecorder { return request(method, path, body) }
	read := func() *service.Account {
		row, err := repo.GetByID(ctx, a.ID)
		require.NoError(t, err)
		return row
	}
	countEvents := func() int {
		var n int
		require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT count(*) FROM scheduler_outbox WHERE account_id=$1 AND event_type='account_changed'", a.ID).Scan(&n))
		return n
	}
	list := scopedConfigData(t, request("GET", "/api/v1/admin/accounts?search="+a.Name, ""))
	require.Contains(t, list, "items")
	scopedConfigData(t, call("GET", ""))
	for _, route := range []string{"/api/v1/admin/accounts/data", path + "/models", "/api/v1/admin/groups/1/api-keys", "/api/v1/admin/payment/orders", "/api/v1/admin/usage", "/api/v1/admin/channels"} {
		require.Equal(t, 403, request("GET", route, "").Code)
	}
	scopedConfigData(t, call("PUT", `{"model_mapping_patch":{"upsert":{"old":"new-fake-model"}},"compact_model_mapping_patch":{"upsert":{"compact-old":"new-fake-compact"}},"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":8,"default_seconds":5}}}`))
	firstChange := requests - 1
	changes[firstChange] = true
	stored := read()
	require.Equal(t, "FAKE_UPSTREAM_VALUE", stored.Credentials["api_key"])
	require.Equal(t, "https://private.example.invalid", stored.Credentials["base_url"])
	require.Equal(t, map[string]any{"old": "new-fake-model", "other": "unchanged"}, stored.Credentials["model_mapping"])
	require.Equal(t, map[string]any{"compact-old": "new-fake-compact", "other-compact": "unchanged-compact"}, stored.Credentials["compact_model_mapping"])
	require.True(t, stored.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	require.Equal(t, 1, countEvents())
	require.Len(t, snapshot.setAccounts, 1)
	require.True(t, snapshot.setAccounts[0].SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	before, _ := json.Marshal(stored.Credentials)
	require.Equal(t, 403, call("PUT", `{"model_mapping_patch":{"remove":["other"]},"name":"not-authorized"}`).Code)
	invalid := call("PUT", `{"model_mapping_patch":{"remove":["other"]},"video_settings_patch":{"defaults":{"resolutions":["720p"],"min_seconds":8,"max_seconds":2,"default_seconds":5}}}`)
	require.Equal(t, 400, invalid.Code)
	require.Contains(t, invalid.Body.String(), "视频规格无效")
	future := call("PUT", `{"video_settings_patch":{"overrides":{"example":{"cost_rules":[{"secret":"FAKE_NESTED_VALUE"}]}}}}`)
	require.Equal(t, 400, future.Code)
	require.Contains(t, future.Body.String(), "配置无效")
	require.Equal(t, 400, call("PUT", `{"model_mapping_patch":{"upsert":{"old":{"api_key":"FAKE_NESTED_VALUE"}}}}`).Code)
	after, _ := json.Marshal(read().Credentials)
	require.JSONEq(t, string(before), string(after))
	require.Len(t, snapshot.setAccounts, 1)
	require.Equal(t, 1, countEvents())
	scopedConfigData(t, call("PUT", `{"video_settings_patch":{"enabled":false}}`))
	changes[requests-1] = true
	stored = read()
	require.True(t, stored.IsOpenAIVideoRelayDedicated())
	require.False(t, stored.SupportsOpenAIEndpointCapability(service.OpenAIEndpointCapabilityVideos))
	require.NotContains(t, stored.Credentials, "openai_capabilities")
	require.Len(t, snapshot.setAccounts, 2)
	// Future schema is deliberately unrecognised by this baseline. New writes
	// must not run the four-field normalizer over it.
	_, err = integrationDB.ExecContext(ctx, `UPDATE accounts SET credentials=jsonb_set(credentials,'{openai_videos,unknown_future}', 'true'::jsonb) WHERE id=$1`, a.ID)
	require.NoError(t, err)
	before, _ = json.Marshal(read().Credentials)
	require.Equal(t, 409, call("PUT", `{"model_mapping_patch":{"remove":["other"]}}`).Code)
	after, _ = json.Marshal(read().Credentials)
	require.JSONEq(t, string(before), string(after))
	require.Len(t, snapshot.setAccounts, 2)
	input := keyItem.ScopedAdminKeyInput
	input.Enabled = false
	_, err = settings.UpdateScopedAdminKey(ctx, keyItem.ID, input)
	require.NoError(t, err)
	require.Equal(t, 401, call("GET", "").Code)
	audit.Stop()
	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.items, requests, "one asynchronous audit item per request")
	for i, entry := range capture.items {
		b, err := json.Marshal(entry)
		require.NoError(t, err)
		require.NotContains(t, string(b), "FAKE_UPSTREAM_VALUE")
		require.NotContains(t, string(b), "private.example.invalid")
		require.NotContains(t, string(b), "new-fake-model")
		require.NotContains(t, string(b), "new-fake-compact")
		require.NotContains(t, string(b), "FAKE_EXTRA_VALUE")
		require.NotContains(t, string(b), "FAKE_NESTED_VALUE")
		if changes[i] {
			require.Contains(t, entry.Extra, "configuration_changes")
			if i == firstChange {
				require.Contains(t, string(b), "sha256")
			}
		} else {
			require.NotContains(t, entry.Extra, "configuration_changes")
		}
	}
	require.Equal(t, "paused", capture.items[len(capture.items)-1].Extra["denial_reason"])
}

func TestScopedAccountConfigIntegrationSQLCostMatchesLegacyMapping(t *testing.T) {
	ctx := context.Background()
	client, db := scopedConfigMeasuredClient(t)
	snapshot := &schedulerCacheRecorder{}
	repo := newAccountRepositoryWithSQL(client, db, snapshot)
	a := &service.Account{Name: "scoped-sql-cost", Type: "apikey", Platform: "openai", Status: service.StatusActive, Schedulable: true, Concurrency: 1, Credentials: map[string]any{"api_key": "FAKE_ONLY", "base_url": "https://example.invalid", "model_mapping": map[string]any{"old": "old-value"}}}
	require.NoError(t, repo.Create(ctx, a))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", a.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", a.ID)
	})
	admin := newAdminServiceForTest(nil, nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewAccountHandler(admin, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.models.write", "accounts.model_config.write", "accounts.videos.write", "accounts.config.read"}, IncludeUngrouped: true, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	r.PUT("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.Update)
	r.GET("/api/v1/admin/accounts/:id", h.ScopedAdminKeyAccounts, h.GetByID)
	path := fmt.Sprintf("/api/v1/admin/accounts/%d", a.ID)
	legacy := scopedConfigHTTPRequest(r, "PUT", path, `{"credentials":{"model_mapping":{"old":"legacy-value"}}}`)
	scopedConfigData(t, legacy)
	legacyCount := scopedConfigSQLCount(t, legacy)
	require.Positive(t, legacyCount)
	next := scopedConfigHTTPRequest(r, "PUT", path, `{"model_mapping_patch":{"upsert":{"old":"new-value"}},"compact_model_mapping_patch":{"upsert":{"compact":"target"}},"video_settings_patch":{"enabled":true,"defaults":{"resolutions":["720p"],"min_seconds":2,"max_seconds":5,"default_seconds":3}}}`)
	scopedConfigData(t, next)
	require.Equal(t, legacyCount, scopedConfigSQLCount(t, next), "same existing transaction and snapshot path")
	detail := scopedConfigHTTPRequest(r, "GET", path, "")
	out := scopedConfigData(t, detail)
	require.Equal(t, 2, scopedConfigSQLCount(t, detail), "ungrouped account with no proxy uses existing read path")
	require.Contains(t, out, "credentials")
	require.NotContains(t, detail.Body.String(), "FAKE_ONLY")
}

func TestScopedGroupVideoNotesIntegration(t *testing.T) {
	ctx := context.Background()
	client, measuredDB := scopedConfigMeasuredClient(t)
	repo := newGroupRepositoryWithSQL(client, measuredDB)
	g := &service.Group{Name: fmt.Sprintf("scoped-pricing-%d", time.Now().UnixNano()), Platform: service.PlatformOpenAI, Status: service.StatusActive, RateMultiplier: 1, SubscriptionType: service.SubscriptionTypeStandard}
	require.NoError(t, repo.Create(ctx, g))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
		_, _ = integrationDB.ExecContext(context.Background(), "DELETE FROM groups WHERE id=$1", g.ID)
	})
	_, err := integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
	require.NoError(t, err)
	p := &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"groups.video_notes.write"}, VideoNoteModels: []string{"a"}, GroupIDs: []int64{g.ID}, Platforms: []string{"openai"}}}}}
	cache := &scopedPricingCacheSpy{}
	admin := newAdminServiceForTest(nil, nil, repo, nil, nil, nil, nil, nil, nil, nil, nil, nil, cache, client, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := adminhandler.NewGroupHandlerWithConfig(admin, nil, nil, nil)
	patch, ok := any(h).(interface{ PatchScopedGroupPricing(*gin.Context) })
	require.True(t, ok, "new group partial pricing route is missing")
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), p))
		c.Next()
	})
	r.GET("/api/v1/admin/groups/:id", h.ScopedAdminKeyGroupModels, h.GetByID)
	r.PATCH("/api/v1/admin/groups/:id", h.ScopedAdminKeyGroupModels, patch.PatchScopedGroupPricing)
	path := fmt.Sprintf("/api/v1/admin/groups/%d", g.ID)

	_, err = integrationDB.ExecContext(ctx, `UPDATE groups SET model_pricing='[{"models":["a","b"],"billing_mode":"video","per_request_price":1}]', video_presentation='{"a":{"rank":2},"b":{"note":"private"}}' WHERE id=$1`, g.ID)
	require.NoError(t, err)
	read := func() map[string]json.RawMessage {
		w := scopedConfigHTTPRequest(r, "GET", path, "")
		data := scopedConfigData(t, w)
		require.Equal(t, 1, scopedConfigSQLCount(t, w))
		require.Len(t, data, 3)
		require.NotEmpty(t, data["updated_at"])
		return data
	}
	initial := read()
	body := fmt.Sprintf(`{"expected_updated_at":%s,"video_presentation_patch":{"notes":{"a":"new"}}}`, initial["updated_at"])
	saved := scopedConfigData(t, scopedConfigHTTPRequest(r, "PATCH", path, body))
	require.JSONEq(t, `{"a":{"note":"new"}}`, string(saved["video_presentation"]))
	require.Equal(t, 409, scopedConfigHTTPRequest(r, "PATCH", path, body).Code)
	current := read()
	require.JSONEq(t, `{"a":{"note":"new"}}`, string(current["video_presentation"]))
	require.Equal(t, 403, scopedConfigHTTPRequest(r, "PATCH", path, fmt.Sprintf(`{"expected_updated_at":%s,"video_presentation_patch":{"notes":{"b":""}}}`, current["updated_at"])).Code)
}

func TestScopedCompositeVideoOperationsUseLockedGroupPlatform(t *testing.T) {
	ctx := context.Background()
	client := testEntClient(t)
	repo := newGroupRepositoryWithSQL(client, integrationDB)
	price := 1.0
	g := &service.Group{Name: fmt.Sprintf("scoped-composite-video-%d", time.Now().UnixNano()), Platform: service.PlatformComposite,
		Status: service.StatusActive, SubscriptionType: service.SubscriptionTypeStandard, AllowImageGeneration: true, RateMultiplier: 1,
		ModelPricing: []service.ChannelModelPricing{{Platform: service.PlatformOpenAI, Models: []string{"video-a"}, BillingMode: service.BillingModeVideo,
			VideoRules: []service.VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 5, MaxSeconds: 10, Unit: service.VideoRelayPricePerItem, Price: &price}}}},
	}
	require.NoError(t, repo.Create(ctx, g))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE group_id=$1", g.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM groups WHERE id=$1", g.ID)
	})
	scoped := func(rule adminaccess.Rule) context.Context {
		rule.GroupIDs = []int64{g.ID}
		return adminaccess.WithPrincipal(ctx, &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{rule}}})
	}
	full := scoped(adminaccess.Rule{Permissions: []string{adminaccess.GroupFullPermission}})
	notes := scoped(adminaccess.Rule{Permissions: []string{adminaccess.VideoNotesPermission}, VideoNoteModels: []string{"video-a"}})
	official := scoped(adminaccess.Rule{Permissions: []string{adminaccess.VideoOfficialRead, adminaccess.VideoOfficialWrite}, VideoOfficialModels: []string{"video-a"}})
	sale := scoped(adminaccess.Rule{Permissions: []string{adminaccess.VideoSaleRead, adminaccess.VideoSaleWrite}, VideoSaleModels: []string{"video-a"}})
	read := func(principal context.Context) service.ScopedGroupPriceRow {
		t.Helper()
		row, _, err := repo.ScopedAdminReadGroupPricing(principal, g.ID, false, false)
		require.NoError(t, err)
		return row
	}
	patch := service.ScopedGroupPriceRow{"expected_updated_at": read(notes)["updated_at"],
		"video_presentation_patch": json.RawMessage(`{"notes":{"video-a":"fixture note"}}`)}
	_, changed, err := repo.ScopedAdminPatchGroupPricing(notes, g.ID, patch)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "fixture note", service.DecodeVideoPresentation(read(full)["video_presentation"])["video-a"].Note)
	for _, principal := range []context.Context{official, sale} {
		_, _, err := repo.ScopedAdminReadGroupPricing(principal, g.ID, false, false)
		require.ErrorIs(t, err, service.ErrGroupNotFound)
	}
	patch["expected_updated_at"] = read(full)["updated_at"]
	patch["video_presentation_patch"] = json.RawMessage(`{"official_comparisons":{"video-a":{"720p/5/10/false/per_item/":{"amount":2}}}}`)
	_, _, err = repo.ScopedAdminPatchGroupPricing(official, g.ID, patch)
	require.ErrorIs(t, err, service.ErrGroupNotFound)
	_, changed, err = repo.ScopedAdminPatchGroupPricing(full, g.ID, patch)
	require.NoError(t, err)
	require.True(t, changed)
	delete(patch, "video_presentation_patch")
	patch["video_sale_patch"] = json.RawMessage(`{"model":"video-a","action":"pause"}`)
	patch.Set("expected_updated_at", "2026-01-01T00:00:00Z")
	_, _, err = repo.ScopedAdminPatchGroupPricing(sale, g.ID, patch)
	require.ErrorContains(t, err, "销售操作未授权")
	patch["expected_updated_at"] = read(full)["updated_at"]
	_, changed, err = repo.ScopedAdminPatchGroupPricing(ctx, g.ID, patch)
	require.NoError(t, err)
	require.True(t, changed)
	require.True(t, service.DecodeVideoPresentation(read(full)["video_presentation"])["video-a"].Paused)

	accounts := NewAccountRepository(client, integrationDB, nil)
	account := mustCreateAccount(t, client, &service.Account{Name: g.Name, Platform: service.PlatformOpenAI,
		Type: service.AccountTypeAPIKey, Status: service.StatusActive, Schedulable: true,
		Credentials: map[string]any{
			"api_key": "synthetic", "base_url": "https://fixture.invalid/v1", "openai_capabilities": []string{"videos"},
			"model_mapping": map[string]any{"openai-alias": "provider-video"},
			"openai_videos": map[string]any{"resolutions": []string{"720p"}, "min_seconds": 5, "max_seconds": 10, "default_seconds": 5},
		},
	})
	require.NoError(t, accounts.BindGroups(ctx, account.ID, []int64{g.ID}))
	t.Cleanup(func() {
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM scheduler_outbox WHERE account_id=$1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM account_groups WHERE account_id=$1", account.ID)
		_, _ = integrationDB.ExecContext(ctx, "DELETE FROM accounts WHERE id=$1", account.ID)
	})
	channels := NewChannelRepository(integrationDB)
	channel := &service.Channel{Name: g.Name, Status: service.StatusActive, GroupIDs: []int64{g.ID}, ModelMapping: map[string]map[string]string{
		service.PlatformGemini: {"video-a": "gemini-alias"}, // Composite lookup would prefer this unusable alias.
		service.PlatformOpenAI: {"video-a": "openai-alias"},
	}}
	require.NoError(t, channels.Create(ctx, channel))
	t.Cleanup(func() { require.NoError(t, channels.Delete(ctx, channel.ID)) })
	channelService := service.NewChannelService(channels, repo, nil, nil, nil)
	gateway := service.NewOpenAIGatewayService(accounts, nil, nil, nil, nil, nil, nil, &config.Config{RunMode: config.RunModeStandard},
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, channelService, nil, nil, nil)
	catalog := service.ProvideModelPlazaService(channels, repo, nil, nil, nil, gateway)
	view, err := catalog.WithVideoView(full, "sale")
	require.NoError(t, err)
	before := read(view)
	require.Contains(t, string(before["video_models"]), `"paused"`)
	patch["expected_updated_at"] = before["updated_at"]
	patch["video_sale_patch"] = json.RawMessage(`{"model":"video-a","action":"resume"}`)
	prepared, err := catalog.PrepareVideoSale(full, g.ID, patch)
	require.NoError(t, err)
	_, changed, err = repo.ScopedAdminPatchGroupPricing(prepared, g.ID, patch)
	require.NoError(t, err)
	require.True(t, changed)
	require.Contains(t, string(read(view)["video_models"]), `"selling"`)
}
