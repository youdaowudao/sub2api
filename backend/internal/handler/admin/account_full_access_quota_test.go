//go:build unit && !red_old

package admin

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountFullAccessQuotaAndReferralUseOrdinaryContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	count := 2
	quota := &openAIQuotaWorkflowStub{queryResult: &service.OpenAIQuotaUsage{
		Email:                 "fixture@example.test",
		RateLimitResetCredits: &service.OpenAIRateLimitResetCredits{AvailableCount: 3},
	}}
	referral := &referralHandlerStub{eligibility: &service.OpenAIReferralEligibility{AvailableInvites: &count}}
	accounts := &openAIResetAdminServiceStub{}
	h := &OpenAIOAuthHandler{adminService: accounts, quotaService: quota, referralService: referral}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{
			Policy: adminaccess.Policy{Rules: []adminaccess.Rule{{Permissions: []string{"accounts.full"}, AllGroups: true, IncludeUngrouped: true, AccountTypes: []string{"oauth", "setup-token", "apikey", "upstream", "bedrock", "service_account"}}}},
		})
		c.Request = c.Request.WithContext(adminaccess.WithAccountFullAccess(adminaccess.WithAccountDomain(ctx)))
	})
	r.GET("/:id/quota", h.QueryQuota)
	r.POST("/:id/quota/refresh", h.RefreshQuota)
	r.POST("/:id/referrals/invite", h.SendReferralInvite)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, 200, w.Code, w.Body.String())
		return w
	}
	w := request("GET", "/1/quota", "")
	require.Contains(t, w.Body.String(), "fixture@example.test")
	w = request("POST", "/1/quota/refresh", "")
	require.Contains(t, w.Body.String(), `"available_count":3`)
	require.Equal(t, 2, quota.queryCalls)
	require.Equal(t, 1, quota.creditsCacheCalls)
	require.Equal(t, 1, quota.cacheCalls)
	w = request("POST", "/1/referrals/invite", `{"email":"invitee@example.test"}`)
	require.Contains(t, w.Body.String(), "invitee@example.test")
	require.Equal(t, 1, referral.sends)
	require.Same(t, referral.eligibility, referral.cached)
	require.Zero(t, accounts.calls, "account-domain authorization must not pre-read accounts")
}
