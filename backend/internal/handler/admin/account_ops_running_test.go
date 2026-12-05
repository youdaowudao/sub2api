//go:build unit

package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type accountOpsRunningResources struct {
	service.AccountRepository
	reads int
}

func TestAccountFullTestPoolCapability(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("POST", "/accounts/45/test", strings.NewReader(`{"test_concurrency":null}`))
	c.Params = gin.Params{{Key: "id", Value: "45"}}
	c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
	ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, GroupIDs: []int64{12}, AccountTypes: []string{"apikey"}}}}})
	c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	h := &AccountHandler{}
	h.Test(c)
	require.Equal(t, 400, rec.Code, "the ordinary actor reaches the unchanged strict concurrency validation")
	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("GET", "/accounts/45/models", nil).WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
	h.respondAvailableModels(c, &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
	require.Equal(t, "1", rec.Header().Get("X-Admin-Test-Pool"))
}

func (r *accountOpsRunningResources) AccountAccessResources(context.Context, []int64) ([]adminaccess.Account, error) {
	r.reads++
	return []adminaccess.Account{{ID: 45, Type: "apikey", Platform: "openai", GroupIDs: []int64{12, 13}}}, nil
}

func TestAccountFullRunningDetails(t *testing.T) {
	concurrency := service.NewConcurrencyService(nil)
	for _, group := range []int64{12, 13} {
		ctx := service.WithRunningTracker(context.Background(), concurrency.RunningTracker())
		ctx = service.BindRunningRequest(ctx, &service.APIKey{ID: 23, Name: "PRIVATE_KEY_NAME", UserID: 34, User: &service.User{ID: 34, Username: "PRIVATE_CUSTOMER"}, GroupID: &group}, "public-model", service.RunningRequest)
		ctx = service.WithRunningAccount(ctx, &service.Account{ID: 45, Name: "Visible account", Platform: "openai"})
		slot, err := concurrency.AcquireAccountSlot(ctx, 45, 0)
		require.NoError(t, err)
		defer slot.ReleaseFunc()
	}
	repo := &accountOpsRunningResources{}
	ops := service.NewOpsService(nil, nil, &config.Config{}, repo, nil, concurrency, nil, nil, nil, nil, nil)
	h := NewOpsHandler(ops)
	call := func(query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("GET", "/api/v1/admin/usage/running"+query, nil)
		ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, GroupIDs: []int64{12}, AccountTypes: []string{"apikey"}, Platforms: []string{"openai"}}}}})
		c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
		c.Set("auth_method", service.AuditAuthMethodAdminAPIKey)
		h.ListRunningRequests(c)
		return rec
	}
	rec := call("")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Equal(t, 1, repo.reads)
	require.Contains(t, rec.Body.String(), `"total":1`)
	require.Contains(t, rec.Body.String(), `"group_id":12`)
	for _, hidden := range []string{"user_id", "user_name", "api_key_id", "api_key_name", "user_count", "PRIVATE_", `"group_id":13`} {
		require.NotContains(t, rec.Body.String(), hidden)
	}
	rec = call("?q=PRIVATE_KEY_NAME")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"total":0`)
	require.Equal(t, 1, repo.reads, "hidden names cannot become scope probes")
	require.Equal(t, 403, call("?user_id=34").Code)
}
