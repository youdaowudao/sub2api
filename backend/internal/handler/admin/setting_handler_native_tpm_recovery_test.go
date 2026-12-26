//go:build unit && !red_old

package admin

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUpdateSettingsStreamDiagnostics(t *testing.T) {
	const action = "openai_stream_diagnostics_enabled"
	const key = service.SettingKeyOpenAIStreamDiagnosticsUntil
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	save := func(values map[string]any) string {
		t.Helper()
		rec := doUpdateSettings(t, h, values, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		return rec.Body.String()
	}
	require.Contains(t, save(map[string]any{key: 123}), `"openai_stream_diagnostics_until":0`)
	require.NotContains(t, repo.lastUpdates, key)
	before := time.Now()
	body := save(map[string]any{action: true, key: 123})
	deadline, err := strconv.ParseInt(repo.values[key], 10, 64)
	require.NoError(t, err)
	require.GreaterOrEqual(t, deadline, before.Add(168*time.Hour).UnixMilli())
	require.LessOrEqual(t, deadline, time.Now().Add(168*time.Hour).UnixMilli())
	require.Contains(t, body, `"openai_stream_diagnostics_until":`+repo.values[key])
	require.Contains(t, body, `"openai_stream_diagnostics_server_time":`)
	for _, patch := range []map[string]any{{"site_name": "Gateway"}, {action: nil}, {key: 0}} {
		save(patch)
		require.NotContains(t, repo.lastUpdates, key)
		require.Equal(t, strconv.FormatInt(deadline, 10), repo.values[key])
	}
	shorter := strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10)
	repo.values[key] = shorter
	save(map[string]any{action: true})
	require.Equal(t, shorter, repo.values[key])
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"openai_stream_diagnostics_until":`+shorter)
	require.Contains(t, save(map[string]any{action: false}), `"openai_stream_diagnostics_until":0`)
	require.Equal(t, "0", repo.values[key])
}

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
