//go:build unit && !red_old

package admin

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAccountBatchModelPreviewReusesSyncedCommandCodeProtocol(t *testing.T) {
	testAccountWhitelistPreviewReusesSyncedCommandCodeProtocol(t, (*AccountHandler).TestModelPreview)
}

func TestAccountBatchModelPreviewRequiresOnlyACandidateTarget(t *testing.T) {
	h := &AccountHandler{}
	for _, body := range []string{"", `{}`, `null`, `{"preview_model":null}`, `{"model_id":"claude-default"}`, `{"preview_model":"claude-candidate","test_concurrency":1}`} {
		c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodJWT, body, nil)
		h.TestModelPreview(c)
		require.Equal(t, http.StatusBadRequest, rec.Code, body)
	}
	c, rec := scheduledWhitelistRequest(http.MethodPost, service.AuditAuthMethodAdminAPIKey, `{"preview_model":"claude-candidate"}`, nil)
	h.TestModelPreview(c)
	require.Equal(t, http.StatusForbidden, rec.Code)
}
