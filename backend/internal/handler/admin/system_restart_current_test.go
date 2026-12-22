//go:build unit && !red_old

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/stretchr/testify/require"
)

func TestSystemHandlerRestartServiceReturnsBootIDAndInvokesSupervisorReload(t *testing.T) {
	var reloaded atomic.Int32
	sysutil.SetSupervisorReloadFunc(func() error {
		reloaded.Add(1)
		return nil
	})
	t.Cleanup(func() { sysutil.SetSupervisorReloadFunc(nil) })

	updateSvc := &systemHandlerUpdateServiceStub{}
	repo := newMemoryIdempotencyRepoStub()
	router := newSystemHandlerTestRouter(t, updateSvc, repo)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/system/restart", nil)
	req.Header.Set("Idempotency-Key", "graceful-restart-1")
	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var body struct {
		Code int `json:"code"`
		Data struct {
			Message     string `json:"message"`
			OperationID string `json:"operation_id"`
			BootID      string `json:"boot_id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, sysutil.BootID(), body.Data.BootID)
	require.NotEmpty(t, body.Data.BootID)

	require.Eventually(t, func() bool {
		return reloaded.Load() == 1
	}, 2*time.Second, 20*time.Millisecond)
}
