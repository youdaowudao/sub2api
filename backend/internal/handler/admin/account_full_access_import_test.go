//go:build unit && !red_old

package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func accountFullAccessImportContext(c *gin.Context) {
	ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{
		Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}},
	})
	c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	c.Next()
}

func TestAccountFullAccessStandardCodexImportCreatesAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := newCodexImportMemoryAdminService(nil)
	h := &AccountHandler{adminService: svc}
	r := gin.New()
	r.Use(accountFullAccessImportContext)
	r.POST("/accounts/import/codex-session", h.ImportCodexSession)
	// This existing import-test fixture is purely synthetic; no upstream login.
	content, err := json.Marshal(buildCodexAccessOnlyImportValue(t, "fixture-account", "fixture-user"))
	require.NoError(t, err)
	body, err := json.Marshal(map[string]any{"content": string(content), "group_ids": []int64{7}})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/accounts/import/codex-session", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Account-Contract", "standard")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"created":1`)
	require.Contains(t, w.Body.String(), `"failed":0`)
	require.Len(t, svc.createdAccounts, 1)
	require.Equal(t, []int64{7}, svc.createdAccounts[0].GroupIDs)
	require.Equal(t, "fixture-account", svc.createdAccounts[0].Credentials["chatgpt_account_id"])
}

type accountFullAccessCRSAccountRepo struct {
	service.AccountRepository
	created          []*service.Account
	previewResources map[string]service.CRSAccountAccessResource
	previewReads     int
}

func (*accountFullAccessCRSAccountRepo) GetByCRSAccountID(context.Context, string) (*service.Account, error) {
	return nil, nil
}
func (r *accountFullAccessCRSAccountRepo) Create(_ context.Context, account *service.Account) error {
	account.ID = 558
	r.created = append(r.created, account)
	return nil
}

func (r *accountFullAccessCRSAccountRepo) ListCRSAccountAccessResources(context.Context) (map[string]service.CRSAccountAccessResource, error) {
	r.previewReads++
	return r.previewResources, nil
}

type accountFullAccessCRSProxyRepo struct {
	service.ProxyRepository
	lists, writes int
}

func (r *accountFullAccessCRSProxyRepo) ListActive(context.Context) ([]service.Proxy, error) {
	r.lists++
	return nil, nil
}
func (r *accountFullAccessCRSProxyRepo) Create(_ context.Context, proxy *service.Proxy) error {
	r.writes++
	proxy.ID = 1
	return nil
}

func TestAccountFullAccessCRSSyncOnlyAccountsSucceeds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		upstreamCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/web/auth/login":
			_, _ = w.Write([]byte(`{"success":true,"token":"fixture-token"}`))
		case "/admin/sync/export-accounts":
			_, _ = w.Write([]byte(`{"success":true,"data":{"openaiResponsesAccounts":[{"kind":"openai","id":"fixture-crs","name":"fixture","isActive":true,"schedulable":true,"credentials":{"api_key":"fixture-only","base_url":"https://fixture.test"},"proxy":{"protocol":"http","host":"proxy.fixture.test","port":8080}}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	accounts := &accountFullAccessCRSAccountRepo{}
	proxies := &accountFullAccessCRSProxyRepo{}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	h := &AccountHandler{crsSyncService: service.NewCRSSyncService(accounts, proxies, nil, nil, nil, cfg)}
	r := gin.New()
	r.Use(accountFullAccessImportContext)
	r.POST("/accounts/sync/crs", h.SyncFromCRS)
	body, err := json.Marshal(map[string]any{"base_url": upstream.URL, "username": "fixture", "password": "fixture-only", "sync_proxies": false})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/accounts/sync/crs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), `"created":1`)
	require.Contains(t, w.Body.String(), `"failed":0`)
	require.Equal(t, int32(2), upstreamCalls.Load())
	require.Len(t, accounts.created, 1)
	require.Equal(t, "fixture-crs", accounts.created[0].Extra["crs_account_id"])
	require.Nil(t, accounts.created[0].ProxyID)
	require.Zero(t, proxies.lists)
	require.Zero(t, proxies.writes)
}

type standardDuplicateReplayService struct {
	duplicateAccountAdminServiceStub
	resources map[int64]adminaccess.Account
	reads     [][]int64
}

func (s *standardDuplicateReplayService) StandardAccountReplayResources(ctx context.Context, ids []int64) (map[int64]adminaccess.Account, error) {
	s.reads = append(s.reads, append([]int64(nil), ids...))
	p := adminaccess.StandardAccountPrincipal(ctx)
	for _, id := range ids {
		if !p.Policy.AllowsAccount("accounts.full", s.resources[id]) {
			return nil, service.ErrAccountNotFound
		}
	}
	return s.resources, nil
}

func TestStandardDuplicateReplayChecksCurrentGroupBindings(t *testing.T) {
	const copiedID int64 = 9007199254740993
	previous := service.DefaultIdempotencyCoordinator()
	service.SetDefaultIdempotencyCoordinator(service.NewIdempotencyCoordinator(newMemoryIdempotencyRepoStub(), service.DefaultIdempotencyConfig()))
	t.Cleanup(func() { service.SetDefaultIdempotencyCoordinator(previous) })
	svc := &standardDuplicateReplayService{
		duplicateAccountAdminServiceStub: duplicateAccountAdminServiceStub{account: &service.Account{
			ID: copiedID, Name: "copied", Type: service.AccountTypeAPIKey, Platform: service.PlatformOpenAI, GroupIDs: []int64{7, 8},
		}},
		resources: map[int64]adminaccess.Account{
			42:       {ID: 42, Type: service.AccountTypeAPIKey, GroupIDs: []int64{7}},
			copiedID: {ID: copiedID, Type: service.AccountTypeAPIKey, GroupIDs: []int64{7, 8}},
		},
	}
	h := &AccountHandler{adminService: svc}
	r := gin.New()
	r.POST("/accounts/:id/duplicate", func(c *gin.Context) {
		ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{KeyID: "fixture", Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
			Permissions: []string{"accounts.full"}, AccountTypes: []string{service.AccountTypeAPIKey}, GroupIDs: []int64{7, 8},
		}}}})
		c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	}, h.Duplicate)
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/accounts/42/duplicate", nil)
		req.Header.Set("Idempotency-Key", "standard-copy-fixture")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	w := request()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Empty(t, svc.reads)

	svc.resources[copiedID] = adminaccess.Account{ID: copiedID, Type: service.AccountTypeAPIKey, GroupIDs: []int64{7, 9}}
	w = request()
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "true", w.Header().Get("X-Idempotency-Replayed"))
	require.Contains(t, w.Body.String(), `"group_ids":[7]`)
	require.Equal(t, [][]int64{{42, copiedID}}, svc.reads)

	svc.resources[42] = adminaccess.Account{ID: 42, Type: service.AccountTypeAPIKey, GroupIDs: []int64{9}}
	w = request()
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	require.Equal(t, 1, svc.calls)
}

func TestStandardCRSPreviewMatchesAuthorizationForExistingAccounts(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/web/auth/login":
			_, _ = w.Write([]byte(`{"success":true,"token":"fixture-token"}`))
		case "/admin/sync/export-accounts":
			_, _ = w.Write([]byte(`{"success":true,"data":{"openaiOAuthAccounts":[{"id":"same","name":"eligible"},{"id":"outside","name":"not eligible"},{"id":"linked","name":"not eligible"},{"id":"duplicate","name":"not eligible"}],"openaiResponsesAccounts":[{"id":"changed","name":"not eligible"}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	repo := &accountFullAccessCRSAccountRepo{previewResources: map[string]service.CRSAccountAccessResource{
		"same":      {Account: adminaccess.Account{ID: 1, GroupIDs: []int64{7}, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}},
		"outside":   {Account: adminaccess.Account{ID: 2, GroupIDs: []int64{9}, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}},
		"changed":   {Account: adminaccess.Account{ID: 3, GroupIDs: []int64{7}, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}},
		"linked":    {Account: adminaccess.Account{ID: 4, GroupIDs: []int64{7}, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}, HasUnscopedShadow: true},
		"duplicate": {},
	}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	svc := service.NewCRSSyncService(repo, nil, nil, nil, nil, cfg)
	ctx := adminaccess.WithPrincipal(context.Background(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{
		Permissions: []string{"accounts.full"}, AccountTypes: []string{service.AccountTypeOAuth},
		Platforms: []string{service.PlatformOpenAI}, GroupIDs: []int64{7},
	}}}})
	ctx = adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx))
	result, err := svc.PreviewFromCRS(ctx, service.SyncFromCRSInput{BaseURL: upstream.URL, Username: "fixture", Password: "fixture-only"})
	require.NoError(t, err)
	require.Empty(t, result.NewAccounts)
	require.Len(t, result.ExistingAccounts, 1)
	require.Equal(t, "same", result.ExistingAccounts[0].CRSAccountID)
	require.Equal(t, 1, repo.previewReads)
}
