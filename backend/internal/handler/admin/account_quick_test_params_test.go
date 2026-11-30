//go:build unit && !red_old

package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAccountQuickTestRejectsInvalidExplicitTargetsBeforeService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &AccountHandler{}
	r := gin.New()
	r.POST("/accounts/:id/test", h.Test)
	for _, body := range []string{`{"model_id":"flash","mapping_target":null}`, `{"model_id":"flash","mapping_target":""}`, `{"model_id":"flash","mapping_target":123}`, `{"model_id":"","mapping_target":"B"}`, `{"mapping_target":`, `{"model_id":"flash","mapping_target":"B"} trailing`, `{"model_id":"flash","mapping_target":"B"}{}`} {
		t.Run(body, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/accounts/1/test", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			require.Equal(t, http.StatusBadRequest, rec.Code)
		})
	}
}
