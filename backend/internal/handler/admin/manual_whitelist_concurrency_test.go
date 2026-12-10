//go:build unit && !red_old

package admin

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestManualWhitelistStartRejectsMalformedConcurrencyWithoutStarting(t *testing.T) {
	h := NewScheduledTestHandler(service.NewScheduledTestService(nil, nil, nil))
	for _, body := range []string{`null`, `[]`, `{}` + `{}`, `{"concurrency":0}`, `{"concurrency":null}`, `{"concurrency":"10"}`, `{"concurrency":1e1}`, `{"concurrency":1.5}`, `{"concurrency":9007199254740992}`, `{"retry_run_id":""}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodJWT, body, nil)
		h.StartManualWhitelistRun(c)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
	for _, body := range []string{"", `{}`, `{"concurrency":10}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodJWT, body, nil)
		h.StartManualWhitelistRun(c)
		require.Equal(t, http.StatusServiceUnavailable, rec.Code, "no ready runner must never silently create a plan: %s", body)
	}
}

func TestDraftWhitelistStartRejectsInvalidScopeWithoutStarting(t *testing.T) {
	h := NewScheduledTestHandler(service.NewScheduledTestService(nil, nil, nil))
	for _, body := range []string{"", `{}`, `{"models":null}`, `{"models":[]}`, `{"models":[null]}`,
		`{"models":[{"model":"valid"}],"retry_run_id":"existing"}`, `{"models":[{"model":"valid","preview_protocol":"invalid"}]}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodJWT, body, nil)
		h.StartDraftManualWhitelistRun(c)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
		require.Contains(t, rec.Body.String(), "INVALID_MANUAL_TEST")
	}
}

func TestAccountTestConcurrencyPermissionAndCapabilityHeader(t *testing.T) {
	h := &AccountHandler{}
	for _, identity := range []struct {
		method    string
		principal *adminaccess.Principal
		allowed   bool
	}{
		{service.AuditAuthMethodJWT, nil, true},
		{service.AuditAuthMethodAdminAPIKey, &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}, false},
		{service.AuditAuthMethodJWT, &adminaccess.Principal{}, false},
		{"", nil, false},
	} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, identity.method, `{"test_concurrency":null}`, identity.principal)
		h.Test(c)
		if identity.allowed {
			require.Equal(t, http.StatusBadRequest, rec.Code)
		} else {
			require.Equal(t, http.StatusForbidden, rec.Code)
		}
		c, rec = scheduledWhitelistRequest(http.MethodGet, identity.method, "", identity.principal)
		h.respondAvailableModels(c, &service.Account{Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey})
		if identity.allowed {
			require.Equal(t, "1", rec.Header().Get("X-Admin-Test-Pool"))
		} else {
			require.Empty(t, rec.Header().Get("X-Admin-Test-Pool"))
		}
	}
}
