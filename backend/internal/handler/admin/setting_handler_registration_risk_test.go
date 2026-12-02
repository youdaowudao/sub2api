//go:build unit && !red_old

package admin

import (
	"context"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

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
