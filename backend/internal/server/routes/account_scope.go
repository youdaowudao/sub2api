package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/admin"
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type accountRouteGroup struct {
	group   *gin.RouterGroup
	common  []gin.HandlerFunc
	account *admin.AccountHandler
}

func (g accountRouteGroup) Group(path string) accountRouteGroup {
	g.group = g.group.Group(path)
	return g
}

// mount accepts ordinary Gin routes without selecting the scoped account
// contract. That contract is available only through a separate executable
// endpoint that resolves and validates its actual resources.
func (g accountRouteGroup) mount(method, path string, ordinary, resolveAndExecute gin.HandlerFunc) {
	chain := make([]gin.HandlerFunc, 0, len(g.common)+2)
	if resolveAndExecute != nil {
		chain = append(chain, func(c *gin.Context) {
			c.Request = c.Request.WithContext(adminaccess.WithAccountDomain(c.Request.Context()))
			c.Next()
		})
	}
	chain = append(chain, g.common...)
	chain = append(chain, func(c *gin.Context) {
		// Granular keys retain the legacy single-plan contract; the ordinary
		// account contract inherits account-owned test operations.
		if c.GetString("auth_method") != service.AuditAuthMethodJWT && adminaccess.StandardAccountPrincipal(c.Request.Context()) == nil {
			c.Request = c.Request.WithContext(service.WithSingleScheduledPlans(c.Request.Context()))
		}
		if resolveAndExecute != nil && adminaccess.StandardAccountPrincipal(c.Request.Context()) != nil {
			resolveAndExecute(c)
			return
		}
		ordinary(c)
	})
	g.group.Handle(method, path, chain...)
}

// mountByAccountID binds an actual scope check before any operation. Use it
// when the ordinary handler has no independent pre-action read of this ID.
func (g accountRouteGroup) mountByAccountID(method, path string, execute gin.HandlerFunc) {
	g.mount(method, path, execute, func(c *gin.Context) {
		g.account.AuthorizeStandardAccountID(c)
		if !c.IsAborted() {
			execute(c)
		}
	})
}

// These existing endpoints resolve and check their own account targets before
// executing. Bind their concrete implementations here to reuse those reads and
// parsed inputs. New explicit-ID operations use mountByAccountID so registration
// includes the resource check rather than making it the handler's responsibility.
func registerExistingScopedAccountRoutes(g accountRouteGroup, h *handler.Handlers) {
	// Batch handlers resolve all supplied account IDs or creation groups before dispatch.
	batches := g
	batches.group = operations(g.group, adminaccess.AccountBatch)
	type accountOperation struct {
		method, path      string
		resolveAndExecute gin.HandlerFunc
	}
	for _, route := range []accountOperation{
		{http.MethodPost, "/accounts/batch", h.Admin.Account.BatchCreate},
		{http.MethodPost, "/accounts/batch-update-credentials", h.Admin.Account.BatchUpdateCredentials},
		{http.MethodPost, "/accounts/batch-refresh-tier", h.Admin.Account.BatchRefreshTier},
		{http.MethodPost, "/accounts/batch-delete", h.Admin.Account.BatchDelete},
		{http.MethodPost, "/accounts/batch-clear-error", h.Admin.Account.BatchClearError},
		{http.MethodPost, "/accounts/batch-refresh", h.Admin.Account.BatchRefresh},
	} {
		batches.mount(route.method, route.path, route.resolveAndExecute, route.resolveAndExecute)
	}
	routes := [...]accountOperation{
		{http.MethodGet, "/usage/running", h.Admin.Ops.ListRunningRequests},
		{http.MethodGet, "/usage/cache-hit-rate", h.Admin.Usage.CacheHitRate},
		{http.MethodGet, "/accounts", h.Admin.Account.List},
		{http.MethodGet, "/accounts/upstream-billing-rates", h.Admin.Account.GetUpstreamBillingRates},
		{http.MethodPost, "/accounts/upstream-billing-probe/batch", h.Admin.Account.ProbeUpstreamBillingBatch},
		{http.MethodPost, "/accounts/upstream-billing-probe/group-preview", h.Admin.Account.PreviewUpstreamGroup},
		{http.MethodGet, "/accounts/:id", h.Admin.Account.GetByID},
		{http.MethodGet, "/accounts/:id/claude/reset-credits", h.Admin.Account.ClaudeResetCredits},
		{http.MethodPost, "/accounts/:id/claude/reset-credits/redeem", h.Admin.Account.RedeemClaudeResetCredit},
		{http.MethodPost, "/accounts", h.Admin.Account.Create},
		{http.MethodPost, "/accounts/:id/duplicate", h.Admin.Account.Duplicate},
		{http.MethodPost, "/accounts/check-mixed-channel", h.Admin.Account.CheckMixedChannel},
		{http.MethodPost, "/accounts/import/codex-session", h.Admin.Account.ImportCodexSession},
		{http.MethodPost, "/accounts/sync/crs", h.Admin.Account.SyncFromCRS},
		{http.MethodPost, "/accounts/sync/crs/preview", h.Admin.Account.PreviewFromCRS},
		{http.MethodPut, "/accounts/:id", h.Admin.Account.Update},
		{http.MethodGet, "/accounts/:id/grok-media-eligibility", h.Admin.Account.GetGrokMediaEligibility},
		{http.MethodPut, "/accounts/:id/grok-media-eligibility", h.Admin.Account.UpdateGrokMediaEligibility},
		{http.MethodPut, "/accounts/:id/upstream-billing-probe", h.Admin.Account.SetUpstreamBillingProbeEnabled},
		{http.MethodGet, "/accounts/:id/ollama-cloud-usage", h.Admin.Account.GetOllamaCloudUsage},
		{http.MethodPut, "/accounts/:id/ollama-cloud-usage/session", h.Admin.Account.SaveOllamaCloudUsageSession},
		{http.MethodDelete, "/accounts/:id/ollama-cloud-usage/session", h.Admin.Account.DeleteOllamaCloudUsageSession},
		{http.MethodPut, "/accounts/:id/ollama-cloud-usage/auto-refresh", h.Admin.Account.SetOllamaCloudUsageAutoRefresh},
		{http.MethodPost, "/accounts/:id/ollama-cloud-usage/refresh", h.Admin.Account.RefreshOllamaCloudUsage},
		{http.MethodGet, "/accounts/:id/opencode-go-usage", h.Admin.Account.GetOpenCodeGoUsage},
		{http.MethodPut, "/accounts/:id/opencode-go-usage/auto-refresh", h.Admin.Account.SetOpenCodeGoUsageAutoRefresh},
		{http.MethodPost, "/accounts/:id/opencode-go-usage/refresh", h.Admin.Account.RefreshOpenCodeGoUsage},
		{http.MethodPost, "/accounts/:id/test", h.Admin.Account.Test},
		{http.MethodPost, "/accounts/:id/test/model-preview", h.Admin.Account.TestModelPreview},
		{http.MethodPost, "/accounts/:id/recover-state", h.Admin.Account.RecoverState},
		{http.MethodPost, "/accounts/:id/refresh", h.Admin.Account.Refresh},
		{http.MethodPost, "/accounts/:id/apply-oauth-credentials", h.Admin.Account.ApplyOAuthCredentials},
		{http.MethodPost, "/accounts/:id/set-privacy", h.Admin.Account.SetPrivacy},
		{http.MethodPost, "/accounts/:id/refresh-tier", h.Admin.Account.RefreshTier},
		{http.MethodGet, "/accounts/:id/usage", h.Admin.Account.GetUsage},
		{http.MethodPost, "/accounts/usage/batch", h.Admin.Account.GetBatchUsage},
		{http.MethodPost, "/accounts/today-stats/batch", h.Admin.Account.GetBatchTodayStats},
		{http.MethodPost, "/accounts/:id/reset-quota", h.Admin.Account.ResetQuota},
		{http.MethodPost, "/accounts/models/sync-upstream-preview", h.Admin.Account.SyncUpstreamModelsPreview},
		{http.MethodPost, "/accounts/video-pricing-preview", h.Admin.Account.PreviewVideoPricing},
		{http.MethodGet, "/accounts/:id/models", h.Admin.Account.GetAvailableModels},
		{http.MethodPost, "/accounts/:id/models/sync-upstream", h.Admin.Account.SyncUpstreamModels},
		{http.MethodPost, "/accounts/bulk-update", h.Admin.Account.BulkUpdate},
		{http.MethodGet, "/accounts/antigravity/default-model-mapping", h.Admin.Account.GetAntigravityDefaultModelMapping},
		{http.MethodPost, "/accounts/:id/shadow", h.Admin.OpenAIOAuth.CreateShadow},
		{http.MethodPost, "/accounts/generate-auth-url", h.Admin.OAuth.GenerateAuthURL},
		{http.MethodPost, "/accounts/generate-setup-token-url", h.Admin.OAuth.GenerateSetupTokenURL},
		{http.MethodPost, "/accounts/exchange-code", h.Admin.OAuth.ExchangeCode},
		{http.MethodPost, "/accounts/exchange-setup-token-code", h.Admin.OAuth.ExchangeSetupTokenCode},
		{http.MethodPost, "/accounts/cookie-auth", h.Admin.OAuth.CookieAuth},
		{http.MethodPost, "/accounts/setup-token-cookie-auth", h.Admin.OAuth.SetupTokenCookieAuth},
		{http.MethodPost, "/openai/generate-auth-url", h.Admin.OpenAIOAuth.GenerateAuthURL},
		{http.MethodPost, "/openai/exchange-code", h.Admin.OpenAIOAuth.ExchangeCode},
		{http.MethodPost, "/openai/refresh-token", h.Admin.OpenAIOAuth.RefreshToken},
		{http.MethodPost, "/openai/accounts/:id/refresh", h.Admin.OpenAIOAuth.RefreshAccountToken},
		{http.MethodPost, "/openai/create-from-oauth", h.Admin.OpenAIOAuth.CreateAccountFromOAuth},
		{http.MethodPost, "/openai/create-from-codex-pat", h.Admin.OpenAIOAuth.CreateAccountFromCodexPAT},
		{http.MethodGet, "/openai/accounts/:id/quota", h.Admin.OpenAIOAuth.QueryQuota},
		{http.MethodPost, "/openai/accounts/:id/quota/refresh", h.Admin.OpenAIOAuth.RefreshQuota},
		{http.MethodPost, "/openai/accounts/:id/reset-quota", h.Admin.OpenAIOAuth.ResetQuota},
		{http.MethodPost, "/openai/accounts/:id/referrals/refresh", h.Admin.OpenAIOAuth.RefreshReferrals},
		{http.MethodPost, "/openai/accounts/:id/referrals/invite", h.Admin.OpenAIOAuth.SendReferralInvite},
		{http.MethodPost, "/gemini/oauth/auth-url", h.Admin.GeminiOAuth.GenerateAuthURL},
		{http.MethodPost, "/gemini/oauth/exchange-code", h.Admin.GeminiOAuth.ExchangeCode},
		{http.MethodGet, "/gemini/oauth/capabilities", h.Admin.GeminiOAuth.GetCapabilities},
		{http.MethodPost, "/antigravity/oauth/auth-url", h.Admin.AntigravityOAuth.GenerateAuthURL},
		{http.MethodPost, "/antigravity/oauth/exchange-code", h.Admin.AntigravityOAuth.ExchangeCode},
		{http.MethodPost, "/antigravity/oauth/refresh-token", h.Admin.AntigravityOAuth.RefreshToken},
		{http.MethodGet, "/grok/oauth/capabilities", h.Admin.GrokOAuth.GetCapabilities},
		{http.MethodPost, "/grok/oauth/auth-url", h.Admin.GrokOAuth.GenerateAuthURL},
		{http.MethodPost, "/grok/oauth/exchange-code", h.Admin.GrokOAuth.ExchangeCode},
		{http.MethodPost, "/grok/oauth/refresh-token", h.Admin.GrokOAuth.RefreshToken},
		{http.MethodPost, "/grok/oauth/sso-token", h.Admin.GrokOAuth.ValidateSSOToken},
		{http.MethodPost, "/grok/oauth/password", h.Admin.GrokOAuth.AuthorizePassword},
		{http.MethodPost, "/grok/oauth/create-from-oauth", h.Admin.GrokOAuth.CreateAccountFromOAuth},
		{http.MethodPost, "/grok/sso-to-oauth", h.Admin.GrokOAuth.CreateAccountsFromSSO},
		{http.MethodPost, "/grok/oauth/reconcile", h.Admin.GrokOAuth.ReconcileOAuthAccounts},
		{http.MethodPost, "/grok/accounts/:id/refresh", h.Admin.GrokOAuth.RefreshAccountToken},
		{http.MethodPost, "/grok/accounts/:id/reset-quota", h.Admin.GrokOAuth.ResetQuota},
		{http.MethodGet, "/cn-providers/accounts/:id/quota", h.Admin.CNProvider.QueryQuota},
		{http.MethodGet, "/cn-providers/accounts/:id/balance", h.Admin.CNProvider.QueryBalance},
		{http.MethodPost, "/scheduled-test-plans", h.Admin.ScheduledTest.Create},
		{http.MethodPut, "/scheduled-test-plans/:id", h.Admin.ScheduledTest.Update},
		{http.MethodDelete, "/scheduled-test-plans/:id", h.Admin.ScheduledTest.Delete},
		{http.MethodGet, "/scheduled-test-plans/:id/results", h.Admin.ScheduledTest.ListResults},
		{http.MethodGet, "/accounts/:id/scheduled-test-plans", h.Admin.ScheduledTest.ListByAccount},
	}
	for _, route := range routes {
		g.mount(route.method, route.path, route.resolveAndExecute, route.resolveAndExecute)
	}
}
