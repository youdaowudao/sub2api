package service

import (
	"context"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"strings"
)

var ErrOAuthRegistrationCaptchaRequired = infraerrors.BadRequest("OAUTH_REGISTRATION_CAPTCHA_REQUIRED", "请完成人机验证后继续注册")
var ErrOAuthRegistrationChanged = infraerrors.Conflict("OAUTH_REGISTRATION_CHANGED", "账号状态已变化，请重新从第三方登录")

// OAuthRegistrationCaptcha carries server-side request context, not a trusted
// client assertion. Only a successful existing verifier can mark it verified.
type OAuthRegistrationCaptcha struct {
	Proof        CaptchaProof
	RemoteIP     string
	Continuation bool
	config       *CaptchaProviderConfig
	verified     bool
}

func oauthCaptchaInput(in []OAuthRegistrationCaptcha) OAuthRegistrationCaptcha {
	if len(in) > 0 {
		return in[0]
	}
	return OAuthRegistrationCaptcha{}
}
func (p OAuthRegistrationCaptcha) ExplicitPolicy() bool {
	return p.config != nil && (p.config.Policy != nil || p.config.PolicyInvalid)
}
func (s *AuthService) LoadOAuthRegistrationCaptcha(ctx context.Context, proof CaptchaProof, remoteIP string) (OAuthRegistrationCaptcha, error) {
	input := OAuthRegistrationCaptcha{Proof: proof, RemoteIP: remoteIP}
	if s.settingService == nil {
		if s.cfg != nil && s.cfg.Server.Mode == "release" && s.cfg.Turnstile.Required {
			return input, ErrTurnstileNotConfigured
		}
		return input, nil
	}
	cfg, err := s.settingService.GetCaptchaProviderConfig(ctx)
	if err != nil {
		return input, ErrServiceUnavailable
	}
	input.config = &cfg
	return input, nil
}
func (s *AuthService) VerifyLoadedOAuthRegistrationCaptcha(ctx context.Context, input OAuthRegistrationCaptcha) (OAuthRegistrationCaptcha, error) {
	if input.config != nil {
		if err := s.verifyCaptchaConfig(ctx, *input.config, CaptchaRegister, input.Proof, input.RemoteIP); err != nil {
			return input, err
		}
	}
	input.verified = true
	return input, nil
}
func (s *AuthService) VerifyOAuthRegistrationCaptcha(ctx context.Context, proof CaptchaProof, ip string) (OAuthRegistrationCaptcha, error) {
	input, err := s.LoadOAuthRegistrationCaptcha(ctx, proof, ip)
	if err != nil {
		return input, err
	}
	return s.VerifyLoadedOAuthRegistrationCaptcha(ctx, input)
}
func (s *AuthService) checkOAuthRegistrationAllowed(ctx context.Context, source string, allowBypass bool, input OAuthRegistrationCaptcha) error {
	if input.verified && !input.Continuation {
		return s.checkRegistrationAllowed(ctx, source, allowBypass)
	}
	if s.settingService == nil {
		return ErrRegDisabled
	}
	keys := append([]string{SettingKeyRegistrationEnabled, SettingKeyRegistrationIPBlacklist}, captchaProviderConfigKeys...)
	if input.Continuation {
		keys = append(keys, SettingKeyBackendModeEnabled)
	}
	values, err := s.settingService.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		// New registration requires authoritative current settings.
		return ErrServiceUnavailable
	}
	ips, _ := ParseRegistrationIPBlacklist(values[SettingKeyRegistrationIPBlacklist])
	if err := s.checkRegistrationAccess(ctx, source, allowBypass, values[SettingKeyRegistrationEnabled] == "true", ips); err != nil {
		return err
	}
	if input.Continuation && values[SettingKeyBackendModeEnabled] == "true" {
		return infraerrors.Forbidden("BACKEND_MODE_ADMIN_ONLY", "Backend mode is active. Only admin login is allowed.")
	}
	cfg := parseCaptchaProviderConfig(values)
	if cfg.PolicyInvalid {
		return ErrServiceUnavailable
	}
	// Legacy auto-registration never consumed a captcha at this stage.
	if cfg.Policy == nil {
		return nil
	}
	if cfg.Policy.Register && strings.TrimSpace(input.Proof.TurnstileToken) == "" && strings.TrimSpace(input.Proof.TencentTicket) == "" {
		return ErrOAuthRegistrationCaptchaRequired
	}
	return s.verifyCaptchaConfig(ctx, cfg, CaptchaRegister, input.Proof, input.RemoteIP)
}
