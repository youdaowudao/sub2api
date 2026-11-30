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

func TestUpdateSettingsUpstreamBalanceAutoPausePreservesOmittedValues(t *testing.T) {
	const key = service.SettingKeyUpstreamBalanceAutoPauseEnabled
	for _, tc := range []struct {
		name   string
		stored map[string]string
		want   bool
	}{
		{name: "missing", stored: map[string]string{}, want: true},
		{name: "enabled", stored: map[string]string{key: "true"}, want: true},
		{name: "disabled", stored: map[string]string{key: "false"}},
		{name: "invalid_stored_value", stored: map[string]string{key: ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var auditLog bytes.Buffer
			previousLogger := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&auditLog, nil)))
			t.Cleanup(func() { slog.SetDefault(previousLogger) })

			oldValue, hadKey := tc.stored[key]
			h, repo := newStepUpSwitchTestHandler(t, tc.stored)

			rec := doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
			require.Equal(t, http.StatusOK, rec.Code)
			require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.FormatBool(tc.want))
			require.NotContains(t, repo.lastUpdates, key)
			if hadKey {
				require.Equal(t, oldValue, repo.values[key])
			} else {
				require.NotContains(t, repo.values, key)
			}
			require.NotContains(t, auditLog.String(), key)

			// Explicit true and false both use the old admin PUT, return the
			// persisted value, and correctly audit a change of effective value.
			for _, enabled := range []bool{!tc.want, tc.want} {
				auditLog.Reset()
				rec = doUpdateSettings(t, h, map[string]any{key: enabled}, nil)
				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, strconv.FormatBool(enabled), repo.lastUpdates[key])
				require.Equal(t, strconv.FormatBool(enabled), repo.values[key])
				require.Contains(t, rec.Body.String(), `"`+key+`":`+strconv.FormatBool(enabled))
				require.Contains(t, auditLog.String(), key)

				getRec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(getRec)
				c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
				h.GetSettings(c)
				require.Equal(t, http.StatusOK, getRec.Code)
				require.Contains(t, getRec.Body.String(), `"`+key+`":`+strconv.FormatBool(enabled))
			}
		})
	}
}

func TestUpdateSettingsUpstreamBalanceAutoPauseRejectsNonBoolean(t *testing.T) {
	const key = service.SettingKeyUpstreamBalanceAutoPauseEnabled
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{key: "false"})
	for _, invalid := range []any{nil, "true", "false", "", 0, 1, []bool{true}, map[string]bool{"enabled": true}} {
		rec := doUpdateSettings(t, h, map[string]any{key: invalid}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.Contains(t, rec.Body.String(), "must be true or false")
		require.Equal(t, "false", repo.values[key])
		require.Empty(t, repo.lastUpdates)
	}
}
