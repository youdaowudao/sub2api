package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountWhitelistResponseLoginOnly(t *testing.T) {
	account := &service.Account{ID: 4, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
		Credentials: map[string]any{"model_mapping": map[string]any{"text-model": "text-model"}},
		Extra:       map[string]any{service.ScheduledWhitelistExtraKey: map[string]any{"scope_revision": "hidden", "paused": map[string]any{"text-model": map[string]any{"run_id": "hidden"}}}, "other": "keep"}}
	h := &AccountHandler{}
	for _, method := range []string{service.AuditAuthMethodAdminAPIKey, service.AuditAuthMethodJWT} {
		t.Run(method, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/accounts/4", nil)
			c.Set("auth_method", method)
			ctx := accountWhitelistResponseContext(c)
			detail := h.buildAccountResponseWithRuntime(ctx, account)
			full := h.accountResponseFromService(account, ctx)
			lite := dto.AccountListItemFromAccount(h.accountListResponseFromService(account, ctx))
			if method == service.AuditAuthMethodJWT {
				require.Contains(t, detail.Extra, service.ScheduledWhitelistExtraKey)
				require.NotNil(t, detail.SavedWhitelistTestableCount)
				require.Equal(t, 1, *detail.SavedWhitelistTestableCount)
			} else {
				require.NotContains(t, detail.Extra, service.ScheduledWhitelistExtraKey)
				require.NotContains(t, full.Extra, service.ScheduledWhitelistExtraKey)
				require.NotContains(t, lite.Extra, service.ScheduledWhitelistExtraKey)
				require.Nil(t, detail.SavedWhitelistTestableCount)
			}
			require.Equal(t, "keep", detail.Extra["other"])
			require.Contains(t, account.Extra, service.ScheduledWhitelistExtraKey)
		})
	}
}
