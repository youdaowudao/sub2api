//go:build unit && !red_old

package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsOpenAIWSNewAccountDefaultMode(t *testing.T) {
	const key = service.SettingKeyOpenAIWSNewAccountDefaultMode
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	put := func(body map[string]any) *httptest.ResponseRecorder {
		repo.lastUpdates = nil
		return doUpdateSettings(t, h, body, nil)
	}
	rec := put(map[string]any{key: " HTTP_Bridge "})
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"`+key+`":"http_bridge"`)
	require.Equal(t, "http_bridge", repo.values[key])

	for _, body := range []map[string]any{{"site_name": "Example Gateway"}, {key: nil}} {
		rec = put(body)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, "http_bridge", repo.lastUpdates[key])
		require.Equal(t, "http_bridge", repo.values[key])
	}

	for _, invalid := range []any{"legacy", 1} {
		rec = put(map[string]any{key: invalid})
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Nil(t, repo.lastUpdates, "invalid input must not reach SetMultiple")
		if _, ok := invalid.(string); ok {
			for _, mode := range []string{"off", "ctx_pool", "passthrough", "http_bridge"} {
				require.Contains(t, rec.Body.String(), mode)
			}
		}
		require.Equal(t, "http_bridge", repo.values[key])
	}

	get := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(get)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	require.Equal(t, http.StatusOK, get.Code)
	require.Contains(t, get.Body.String(), `"`+key+`":"http_bridge"`)
}
