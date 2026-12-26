//go:build unit && !red_old

package admin

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsNativeTPMRecovery(t *testing.T) {
	testBooleanGatewaySetting(t, service.SettingKeyOpenAINativeTPMStreamRecoveryEnabled, true)
}

func TestUpdateSettingsResponsesHistoryFailover(t *testing.T) {
	testBooleanGatewaySetting(t, service.SettingKeyOpenAIResponsesHistoryFailoverEnabled, false)
}

func testBooleanGatewaySetting(t *testing.T, key string, defaultValue bool) {
	t.Helper()
	var auditLog bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&auditLog, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	rec := doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.FormatBool(defaultValue))
	require.NotContains(t, repo.lastUpdates, key)
	require.NotContains(t, auditLog.String(), key)
	values := []bool{!defaultValue, defaultValue}
	if defaultValue {
		values = append(values, false)
	}
	for _, enabled := range values {
		auditLog.Reset()
		rec = doUpdateSettings(t, h, map[string]any{key: enabled}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, strconv.FormatBool(enabled), repo.values[key])
		require.Contains(t, auditLog.String(), key)
		require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.FormatBool(enabled))
		getRec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(getRec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, getRec.Code)
		require.Contains(t, getRec.Body.String(), `"`+key+`":`+strconv.FormatBool(enabled))
		for _, omitted := range []map[string]any{{"site_name": "Example Gateway"}, {key: nil}} {
			auditLog.Reset()
			rec = doUpdateSettings(t, h, omitted, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			require.NotContains(t, repo.lastUpdates, key)
			require.NotContains(t, auditLog.String(), key)
			require.Equal(t, strconv.FormatBool(enabled), repo.values[key])
			require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.FormatBool(enabled))
		}
	}
	for _, invalid := range []any{"true", 1, []bool{false}} {
		rec = doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "false", repo.values[key])
	}
}

func TestGeminiImageLimitAdminRoundTrip(t *testing.T) {
	const key = service.SettingKeyGeminiImageResponseReadMaxMiB
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	for _, value := range []int{0, 310} {
		rec := doUpdateSettings(t, h, map[string]any{key: value}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		require.Equal(t, strconv.Itoa(value), repo.values[key])
		require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.Itoa(value))
		for _, form := range []map[string]any{{key: nil}, {"site_name": "test"}} {
			rec = doUpdateSettings(t, h, form, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			require.NotContains(t, repo.lastUpdates, key)
			require.Equal(t, strconv.Itoa(value), repo.values[key])
		}
		get := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(get)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
		h.GetSettings(c)
		require.Equal(t, http.StatusOK, get.Code)
		require.Contains(t, get.Body.String(), `"`+key+`":`+strconv.Itoa(value))
	}
	for _, invalid := range []any{-1, 2.5, "1"} {
		rec := doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Equal(t, "310", repo.values[key])
	}
}
