//go:build unit

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

type registrationCountrySettingRepo struct {
	service.SettingRepository
	values map[string]string
}

func (r registrationCountrySettingRepo) GetValue(_ context.Context, key string) (string, error) {
	v, ok := r.values[key]
	if !ok {
		return "", service.ErrSettingNotFound
	}
	return v, nil
}

func (r registrationCountrySettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	values := make(map[string]string)
	for _, key := range keys {
		if value, ok := r.values[key]; ok {
			values[key] = value
		}
	}
	return values, nil
}

type registrationCountryUserRepo struct {
	service.UserRepository
	recordedIP string
}

func (*registrationCountryUserRepo) ExistsByEmail(context.Context, string) (bool, error) {
	return false, nil
}

func (*registrationCountryUserRepo) ExistsByEmailAlias(context.Context, string) (bool, error) {
	return false, nil
}

func (r *registrationCountryUserRepo) CreateWithEmailAliasGuard(ctx context.Context, user *service.User) error {
	if address, _, enabled := service.RegistrationActivityFromContext(ctx); enabled {
		r.recordedIP = address
	}
	user.ID = 1
	return nil
}

type registrationCountryCaptchaVerifier struct{}

func (registrationCountryCaptchaVerifier) VerifyToken(context.Context, string, string, string) (*service.TurnstileVerifyResponse, error) {
	panic("registering without a proof should not call the captcha server")
}

func TestRegisterWithOfflineCountrySource(t *testing.T) {
	// Synthetic country assignments on reserved documentation prefixes.
	countryFile, err := filepath.Abs("testdata/registration-country.mmdb")
	require.NoError(t, err)
	for _, tt := range []struct {
		name, countryFile, peer, forwarded, realIP, countryHeader, reason string
		wantIP                                                            string
	}{
		{name: "mainland_first", countryFile: countryFile, forwarded: "192.0.2.1", wantIP: "192.0.2.1"},
		{name: "overseas_first", countryFile: countryFile, forwarded: "198.51.100.1", reason: "REGISTRATION_CAPTCHA_REQUIRED"},
		{name: "trusted_header_first", countryFile: countryFile, forwarded: "192.0.2.1", countryHeader: "JP", reason: "REGISTRATION_CAPTCHA_REQUIRED"},
		{name: "missing_country_record", countryFile: countryFile, forwarded: "203.0.113.1", reason: "REGISTRATION_CAPTCHA_REQUIRED"},
		{name: "missing_country_file", countryFile: countryFile + ".absent", forwarded: "192.0.2.1", reason: "REGISTRATION_CAPTCHA_REQUIRED"},
		{name: "real_ip_without_xff", countryFile: countryFile, realIP: "192.0.2.1", reason: "REGISTRATION_VERIFICATION_REQUIRED"},
		{name: "untrusted_peer", countryFile: countryFile, peer: "192.0.2.9:4567", forwarded: "192.0.2.1", reason: "REGISTRATION_VERIFICATION_REQUIRED"},
		{name: "proxy_address", countryFile: countryFile, forwarded: "172.18.0.1", reason: "REGISTRATION_VERIFICATION_REQUIRED"},
		{name: "legacy_trusted_header", forwarded: "198.51.100.1", countryHeader: "CN", wantIP: "198.51.100.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			path := filepath.Join(t.TempDir(), "config.yaml")
			settingsYAML := fmt.Sprintf("server:\n  trusted_proxies: [172.18.0.1/32]\n  registration_country_header: X-Registration-Country\n  registration_country_db_path: %q\njwt:\n  secret: synthetic-registration-country-fixture\n", tt.countryFile)
			require.NoError(t, os.WriteFile(path, []byte(settingsYAML), 0o600))
			t.Setenv("CONFIG_FILE", path)
			cfg, err := config.LoadForBootstrap()
			require.NoError(t, err)

			settings := service.NewSettingService(registrationCountrySettingRepo{values: map[string]string{
				service.SettingKeyRegistrationEnabled:               "true",
				service.SettingKeyRegistrationOverseasVerifyEnabled: "true",
				service.SettingKeyRegistrationRepeatIPVerifyEnabled: "true",
				service.SettingKeyCaptchaScenePolicy:                `{"provider":"turnstile","register":false,"login":false,"forgot_password":false}`,
				service.SettingKeyTurnstileSiteKey:                  "synthetic-site",
				service.SettingKeyTurnstileSecretKey:                "synthetic-secret",
			}}, cfg)
			users := &registrationCountryUserRepo{}
			challenge := service.NewTurnstileService(settings, registrationCountryCaptchaVerifier{})
			auth := service.NewAuthService(nil, users, nil, nil, cfg, settings, &service.EmailService{}, challenge, nil, nil, nil, nil, nil)
			handler := NewAuthHandler(cfg, auth, nil, settings, nil, nil, nil, nil)
			router := gin.New()
			require.NoError(t, router.SetTrustedProxies(cfg.Server.TrustedProxies))
			router.POST("/api/v1/auth/register", handler.Register)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", strings.NewReader(`{"email":"new-registration@example.com","password":"synthetic-password"}`))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "172.18.0.1:4567"
			if tt.peer != "" {
				req.RemoteAddr = tt.peer
			}
			if tt.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tt.forwarded)
			}
			if tt.realIP != "" {
				req.Header.Set("X-Real-IP", tt.realIP)
			}
			if tt.countryHeader != "" {
				req.Header.Set("X-Registration-Country", tt.countryHeader)
			}
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			var body struct {
				Reason string `json:"reason"`
			}
			require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &body))
			if tt.reason != "" {
				require.Equal(t, http.StatusBadRequest, resp.Code, body.Reason)
				require.Equal(t, tt.reason, body.Reason)
			} else {
				require.Equal(t, http.StatusOK, resp.Code, body.Reason)
			}
			require.Equal(t, tt.wantIP, users.recordedIP)
		})
	}
}
