package service

import (
	"context"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrOAuthRegistrationCaptchaRequired = infraerrors.BadRequest("OAUTH_REGISTRATION_CAPTCHA_REQUIRED", "请完成人机验证后继续注册")
var ErrOAuthRegistrationChanged = infraerrors.Conflict("OAUTH_REGISTRATION_CHANGED", "账号状态已变化，请重新从第三方登录")

// OAuthRegistrationCaptcha carries server-side request context, not a trusted
// client assertion. Only a successful existing verifier can mark a code send.
type OAuthRegistrationCaptcha struct {
	Proof        CaptchaProof
	RemoteIP     string
	Continuation bool
	EmailCode    string
	// Only trusted pending-session state may supply these conversion defaults.
	RiskEmailConversion bool
	Username            string
	policy              *registrationPolicy
	humanVerified       bool
}

func oauthCaptchaInput(in []OAuthRegistrationCaptcha) OAuthRegistrationCaptcha {
	if len(in) > 0 {
		return in[0]
	}
	return OAuthRegistrationCaptcha{}
}
func (p OAuthRegistrationCaptcha) ExplicitPolicy() bool {
	return p.policy != nil && (p.policy.captcha.Policy != nil || p.policy.captcha.PolicyInvalid)
}
func (s *AuthService) LoadOAuthRegistrationCaptcha(ctx context.Context, proof CaptchaProof, remoteIP string) (OAuthRegistrationCaptcha, error) {
	input := OAuthRegistrationCaptcha{Proof: proof, RemoteIP: remoteIP}
	if s.settingService == nil {
		if s.cfg != nil && s.cfg.Server.Mode == "release" && s.cfg.Turnstile.Required {
			return input, ErrTurnstileNotConfigured
		}
		return input, nil
	}
	policy, err := s.loadRegistrationPolicy(ctx)
	if err != nil {
		return input, err
	}
	input.policy = policy
	return input, nil
}

// VerifyLoadedOAuthRegistrationCaptcha preserves the original provider/scene checks
// for existing-account binding or other non-creation pending endpoints.
func (s *AuthService) VerifyLoadedOAuthRegistrationCaptcha(ctx context.Context, input OAuthRegistrationCaptcha) (OAuthRegistrationCaptcha, error) {
	if input.policy != nil {
		human, err := s.verifyCaptchaConfigResult(ctx, input.policy.captcha, CaptchaRegister, input.Proof, input.RemoteIP)
		if err != nil {
			return input, err
		}
		input.humanVerified = human
	}
	return input, nil
}
func (s *AuthService) VerifyOAuthRegistrationCaptcha(ctx context.Context, proof CaptchaProof, ip string) (OAuthRegistrationCaptcha, error) {
	input, err := s.LoadOAuthRegistrationCaptcha(ctx, proof, ip)
	if err != nil {
		return input, err
	}
	return s.VerifyLoadedOAuthRegistrationCaptcha(ctx, input)
}

// VerifyOAuthRegistrationSendCaptcha is used only when the pending session has
// been checked and the recipient does not already own an account. The returned
// proof is passed to the existing synchronous email operation.
func (s *AuthService) VerifyOAuthRegistrationSendCaptcha(ctx context.Context, input OAuthRegistrationCaptcha, source string) (OAuthRegistrationCaptcha, error) {
	p, err := s.registrationPolicyForAttempt(ctx, input, source, true)
	if err != nil {
		return input, err
	}
	input.policy = p
	input.humanVerified, err = s.verifyRegistrationSendCaptcha(ctx, input, p)
	return input, err
}
