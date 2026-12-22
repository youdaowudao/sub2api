//go:build !red_old

package setup

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestSetupStatusStaysNeedsSetupWhileRestartPending(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupRestartPending.Store(true)
	t.Cleanup(func() { setupRestartPending.Store(false) })

	r := gin.New()
	RegisterRoutes(r)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/setup/status", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}

	var resp struct {
		Code int         `json:"code"`
		Data SetupStatus `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Data.NeedsSetup || resp.Data.Step != "restarting" {
		t.Fatalf("SetupStatus = %+v, want NeedsSetup=true Step=restarting", resp.Data)
	}
}
