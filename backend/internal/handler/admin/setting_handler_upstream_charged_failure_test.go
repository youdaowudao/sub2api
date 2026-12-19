//go:build unit && !red_old

package admin

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestChargedFailureSettingsSaveOmitValidateAndAudit(t *testing.T) {
	const key = service.SettingKeyUpstreamChargedFailure
	settings := service.DefaultUpstreamChargedFailureSettings()
	settings.RateLimitFirstWaitSeconds = 9
	raw, err := json.Marshal(settings)
	require.NoError(t, err)
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{key: string(raw)})
	var audit bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&audit, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })

	rec := doUpdateSettings(t, h, map[string]any{"site_name": "Example Gateway"}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, repo.lastUpdates, key)
	require.Equal(t, string(raw), repo.values[key])
	require.NotContains(t, audit.String(), key)

	settings.Enabled = false
	rec = doUpdateSettings(t, h, map[string]any{key: settings}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	got, err := service.ParseUpstreamChargedFailureSettings([]byte(repo.values[key]))
	require.NoError(t, err)
	require.Equal(t, settings, got)
	require.Contains(t, audit.String(), key)

	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	for _, invalid := range []any{0, 11, 1.5, nil, "3"} {
		fields["rate_limit_switch_after"] = invalid
		rec = doUpdateSettings(t, h, map[string]any{key: fields}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "rate_limit_switch_after")
		stored, err := service.ParseUpstreamChargedFailureSettings([]byte(repo.values[key]))
		require.NoError(t, err)
		require.Equal(t, settings, stored)
	}
}
