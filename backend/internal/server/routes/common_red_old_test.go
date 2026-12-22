//go:build red_old

package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHealthRouteSupportsGetAndHeadWithBootID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	RegisterCommonRoutes(router)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, "/health", nil))
		require.Equal(t, http.StatusOK, rec.Code, "method=%s", method)
		require.NotEmpty(t, rec.Header().Get("X-Sub2API-Boot-ID"), "method=%s", method)
	}
}
