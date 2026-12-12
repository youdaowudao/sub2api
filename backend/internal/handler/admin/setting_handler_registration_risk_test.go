//go:build unit && !red_old

package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRegistrationCountryDatabaseSettingsReadOnly(t *testing.T) {
	const pathKey = "registration_country_db_path"
	const loadedKey = "registration_country_db_loaded"
	for _, tc := range []struct {
		name   string
		path   string
		loaded bool
	}{
		{"unconfigured", "", false},
		{"missing", "../testdata/missing.mmdb", false},
		{"invalid", "setting_handler.go", false},
		{"loaded", "../testdata/registration-country.mmdb", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
			cfg := &config.Config{}
			cfg.Server.RegistrationCountryDB = " " + tc.path + " "
			h.SetAuthService(service.NewAuthService(nil, nil, nil, nil, cfg, nil, nil, nil, nil, nil, nil, nil, nil))

			put := doUpdateSettings(t, h, map[string]any{pathKey: "/other.mmdb", loadedKey: !tc.loaded}, nil)
			require.Equal(t, http.StatusOK, put.Code)
			require.NotContains(t, repo.lastUpdates, pathKey)
			require.NotContains(t, repo.lastUpdates, loadedKey)

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
			h.GetSettings(c)
			require.Equal(t, http.StatusOK, rec.Code)
			var result struct {
				Data map[string]any `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
			require.Equal(t, tc.path, result.Data[pathKey])
			require.Equal(t, tc.loaded, result.Data[loadedKey])
		})
	}
}

func TestRegistrationRiskSettingsDefaultsAndPartialUpdates(t *testing.T) {
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{})
	initial, err := h.settingService.GetAllSettings(context.Background())
	require.NoError(t, err)
	require.True(t, initial.RegistrationOverseasVerifyEnabled)
	require.False(t, initial.RegistrationOverseasEmailVerifyEnabled)
	require.True(t, initial.RegistrationRepeatIPVerifyEnabled)
	require.False(t, initial.RegistrationRiskSettingsInvalid)

	rec := doUpdateSettings(t, h, map[string]any{"registration_overseas_verify_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationOverseasVerifyEnabled])
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationOverseasEmailVerifyEnabled])
	require.Equal(t, "true", repo.values[service.SettingKeyRegistrationRepeatIPVerifyEnabled])
	require.Contains(t, rec.Body.String(), `"registration_overseas_verify_enabled":false`)
	require.Contains(t, rec.Body.String(), `"registration_repeat_ip_verify_enabled":true`)

	rec = doUpdateSettings(t, h, map[string]any{"registration_repeat_ip_verify_enabled": false}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationOverseasVerifyEnabled])
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationRepeatIPVerifyEnabled])

	rec = doUpdateSettings(t, h, map[string]any{"registration_overseas_email_verify_enabled": true}, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, "true", repo.values[service.SettingKeyRegistrationOverseasEmailVerifyEnabled])
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationOverseasVerifyEnabled])
	require.Equal(t, "false", repo.values[service.SettingKeyRegistrationRepeatIPVerifyEnabled])
	require.Contains(t, rec.Body.String(), `"registration_overseas_email_verify_enabled":true`)
	repo.values[service.SettingKeyRegistrationOverseasEmailVerifyEnabled] = "malformed"
	repo.values[service.SettingKeyRegistrationOverseasVerifyEnabled] = "malformed"
	current, err := h.settingService.GetAllSettings(context.Background())
	require.NoError(t, err)
	require.True(t, current.RegistrationOverseasVerifyEnabled)
	require.True(t, current.RegistrationOverseasEmailVerifyEnabled)
	require.False(t, current.RegistrationRepeatIPVerifyEnabled)
	require.True(t, current.RegistrationRiskSettingsInvalid)
}
