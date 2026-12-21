//go:build !red_old

package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminUsageSessionFilterRequiresKeyAndDates(t *testing.T) {
	repo := &adminUsageRepoCapture{}
	router := newAdminUsageRequestTypeTestRouter(repo)
	for _, query := range []string{"session_id=sess-fixture", "session_id=sess-fixture&api_key_id=12"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/usage?"+query, nil))
		require.Equal(t, http.StatusBadRequest, rec.Code)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/usage?session_id=sess-fixture&api_key_id=12&start_date=2026-12-20&end_date=2026-12-21&sort_order=asc", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, int64(12), repo.listFilters.APIKeyID)
	require.Equal(t, "sess-fixture", repo.listFilters.SessionID)
	require.True(t, repo.listFilters.IncludeRequestObservation)
	require.NotNil(t, repo.listFilters.StartTime)
	require.NotNil(t, repo.listFilters.EndTime)
}
