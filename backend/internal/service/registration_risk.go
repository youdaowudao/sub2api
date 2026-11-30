package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrRegistrationVerificationRequired    = infraerrors.BadRequest("REGISTRATION_VERIFICATION_REQUIRED", "为保护账号安全，请先完成人机验证，再接收并输入邮箱验证码。")
	ErrRegistrationVerificationUnavailable = infraerrors.ServiceUnavailable("REGISTRATION_VERIFICATION_UNAVAILABLE", "暂时无法完成注册验证，请稍后重试或联系管理员。")
)

// RegistrationNetwork is supplied exclusively by the trusted registration HTTP entrypoints.
type RegistrationNetwork struct{ IP, Country string }
type registrationNetworkKey struct{}
type registrationActivityKey struct{}
type registrationActivity struct {
	ip           string
	dualVerified bool
	enabled      bool
}

func WithRegistrationNetwork(ctx context.Context, network RegistrationNetwork) context.Context {
	if parsed := net.ParseIP(network.IP); parsed != nil {
		network.IP = parsed.String()
	} else {
		network.IP, network.Country = "", ""
	}
	return context.WithValue(ctx, registrationNetworkKey{}, network)
}

// RegistrationActivityFromContext exposes only the registration-specific creation input.
// Other user repository callers (e.g. administrators) have no such input.
func RegistrationActivityFromContext(ctx context.Context) (ip string, dualVerified bool, enabled bool) {
	activity, _ := ctx.Value(registrationActivityKey{}).(registrationActivity)
	return activity.ip, activity.dualVerified, activity.enabled
}

type RegistrationActivityReader interface {
	HasRecentRegistration(ctx context.Context, ip string) (bool, error)
}

type registrationPolicy struct {
	registrationEnabled, emailVerifyEnabled, backendModeEnabled bool
	overseasEnabled, repeatEnabled                              bool
	blacklist                                                   []string
	captcha                                                     CaptchaProviderConfig
	turnstileSiteKey, aliyunPrefix                              string
}

func (s *AuthService) loadRegistrationPolicy(ctx context.Context) (*registrationPolicy, error) {
	if s == nil || s.settingService == nil {
		return nil, ErrRegDisabled
	}
	keys := append([]string{SettingKeyRegistrationEnabled, SettingKeyRegistrationIPBlacklist, SettingKeyEmailVerifyEnabled,
		SettingKeyRegistrationOverseasVerifyEnabled, SettingKeyRegistrationRepeatIPVerifyEnabled, SettingKeyBackendModeEnabled,
		SettingKeyTurnstileSiteKey, SettingKeyAliyunCaptchaPrefix}, captchaProviderConfigKeys...)
	values, err := s.settingService.settingRepo.GetMultiple(ctx, keys)
	if err != nil {
		return nil, ErrRegistrationVerificationUnavailable
	}
	flag := func(key string) bool {
		if value, exists := values[key]; exists && value != "true" && value != "false" {
			slog.Warn("invalid registration risk flag; using enabled default", "setting", key)
		}
		return values[key] != "false"
	}
	blacklist, _ := ParseRegistrationIPBlacklist(values[SettingKeyRegistrationIPBlacklist])
	return &registrationPolicy{
		registrationEnabled: values[SettingKeyRegistrationEnabled] == "true", emailVerifyEnabled: values[SettingKeyEmailVerifyEnabled] == "true",
		backendModeEnabled: values[SettingKeyBackendModeEnabled] == "true", blacklist: blacklist,
		overseasEnabled: flag(SettingKeyRegistrationOverseasVerifyEnabled), repeatEnabled: flag(SettingKeyRegistrationRepeatIPVerifyEnabled),
		captcha:          parseCaptchaProviderConfig(values),
		turnstileSiteKey: values[SettingKeyTurnstileSiteKey], aliyunPrefix: values[SettingKeyAliyunCaptchaPrefix],
	}, nil
}

func (s *AuthService) registrationPolicyForAttempt(ctx context.Context, input OAuthRegistrationCaptcha, source string, bypass bool) (*registrationPolicy, error) {
	policy := input.policy
	if policy == nil {
		var err error
		policy, err = s.loadRegistrationPolicy(ctx)
		if err != nil {
			return nil, err
		}
	}
	if err := s.checkRegistrationAllowed(ctx, source, bypass, policy); err != nil {
		return nil, err
	}
	if input.Continuation && policy.backendModeEnabled {
		return nil, infraerrors.Forbidden("BACKEND_MODE_ADMIN_ONLY", "Backend mode is active. Only admin login is allowed.")
	}
	return policy, nil
}

func (p *registrationPolicy) riskActive() bool { return p.overseasEnabled || p.repeatEnabled }
func (p *registrationPolicy) requiresDual(network RegistrationNetwork) bool {
	return p.overseasEnabled && network.Country != "CN" || p.repeatEnabled && network.IP == ""
}

func registrationNetworkFromContext(ctx context.Context) RegistrationNetwork {
	network, _ := ctx.Value(registrationNetworkKey{}).(RegistrationNetwork)
	return network
}

// selectedRiskCaptcha ignores the registration scene toggle but honors the selected provider.
// It checks local configuration without calling an external verifier.
func (s *AuthService) selectedRiskCaptcha(policy *registrationPolicy) (CaptchaProviderConfig, error) {
	cfg := policy.captcha
	if cfg.PolicyInvalid {
		return cfg, ErrRegistrationVerificationUnavailable
	}
	// With an explicit policy, only the selected provider is used. With legacy settings,
	// exactly one provider must be enabled, as in the existing verifier.
	cfg = cfg.selectConfiguredProvider()
	if captchaProvidersConflict(cfg.TurnstileEnabled, cfg.Tencent.Enabled, cfg.Aliyun.Enabled) {
		return cfg, ErrRegistrationVerificationUnavailable
	}
	switch {
	case cfg.TurnstileEnabled:
		if s.turnstileService != nil && s.turnstileService.verifier != nil && strings.TrimSpace(cfg.TurnstileSecretKey) != "" && strings.TrimSpace(policy.turnstileSiteKey) != "" {
			return cfg, nil
		}
	case cfg.Tencent.Enabled:
		if _, ok := parseTencentCaptchaCredentials(cfg.Tencent); ok && s.tencentCaptchaService != nil && s.tencentCaptchaService.verifier != nil {
			return cfg, nil
		}
	case cfg.Aliyun.Enabled:
		if _, ok := aliyunCaptchaCredentials(cfg.Aliyun); ok && s.aliyunCaptchaService != nil && s.aliyunCaptchaService.verifier != nil && strings.TrimSpace(policy.aliyunPrefix) != "" {
			return cfg, nil
		}
	}
	return cfg, ErrRegistrationVerificationUnavailable
}

func (s *AuthService) missingRegistrationVerification(policy *registrationPolicy, codeErr error) error {
	if _, err := s.selectedRiskCaptcha(policy); err != nil || s.emailService == nil {
		return ErrRegistrationVerificationUnavailable
	}
	if codeErr != nil {
		return codeErr
	}
	return ErrRegistrationVerificationRequired
}

func (s *AuthService) verifyRiskCaptcha(ctx context.Context, policy *registrationPolicy, input OAuthRegistrationCaptcha) (bool, error) {
	selected, err := s.selectedRiskCaptcha(policy)
	if err != nil {
		return false, err
	}
	if selected.Tencent.Enabled {
		if strings.TrimSpace(input.Proof.TencentTicket) == "" || strings.TrimSpace(input.Proof.TencentRandstr) == "" {
			return false, ErrRegistrationVerificationRequired
		}
	} else if strings.TrimSpace(input.Proof.TurnstileToken) == "" {
		return false, ErrRegistrationVerificationRequired
	}
	// The policy selection has already been applied. Force the existing verifier to run
	// even when the global register scene is disabled, without modifying stored policy.
	selected.Policy = nil
	err = s.verifyCaptchaConfig(ctx, selected, CaptchaRegister, input.Proof, input.RemoteIP)
	if err == nil {
		return true, nil
	}
	return false, registrationCaptchaError(err)
}

// Keep invalid proof errors, but provider/configuration/upstream failures cannot
// be treated as a completed human verification.
func registrationCaptchaError(err error) error {
	if err == ErrTurnstileVerificationFailed || err == ErrTencentCaptchaVerificationFailed || err == ErrAliyunCaptchaVerificationFailed {
		return err
	}
	return ErrRegistrationVerificationUnavailable
}

func (s *AuthService) registrationCaptchaRequired(cfg CaptchaProviderConfig) bool {
	if s.cfg != nil && s.cfg.Server.Mode == "release" && s.cfg.Turnstile.Required {
		return true
	}
	if cfg.Policy != nil {
		return cfg.Policy.Register
	}
	return cfg.TurnstileEnabled || cfg.Tencent.Enabled || cfg.Aliyun.Enabled
}

func (s *AuthService) verifyRegistrationSendCaptcha(ctx context.Context, input OAuthRegistrationCaptcha, p *registrationPolicy) (bool, error) {
	network := registrationNetworkFromContext(ctx)
	required := p.requiresDual(network)
	if !required && p.repeatEnabled && network.IP != "" && !input.humanVerified && !s.registrationCaptchaRequired(p.captcha) {
		reader, ok := s.userRepo.(RegistrationActivityReader)
		if !ok {
			return false, ErrRegistrationVerificationUnavailable
		}
		recent, err := reader.HasRecentRegistration(ctx, network.IP)
		if err != nil {
			return false, ErrRegistrationVerificationUnavailable
		}
		required = recent
	}
	if required {
		if _, err := s.selectedRiskCaptcha(p); err != nil || s.emailService == nil {
			return false, ErrRegistrationVerificationUnavailable
		}
		if input.humanVerified {
			return true, nil
		}
		return s.verifyRiskCaptcha(ctx, p, input)
	}
	if input.humanVerified {
		return true, nil
	}
	return s.verifyCaptchaConfigResult(ctx, p.captcha, CaptchaRegister, input.Proof, input.RemoteIP)
}

// registrationAttempt carries only this request's server-verified results. No repeat-IP
// query is performed during account creation: the repository's atomic registration
// statement decides whether another successful signup occurred in the rolling window.
type registrationAttempt struct {
	policy       *registrationPolicy
	network      RegistrationNetwork
	dualVerified bool
	codeErr      error
}

func WithRegistrationActivity(ctx context.Context, ip string, dualVerified, enabled bool) context.Context {
	return context.WithValue(ctx, registrationActivityKey{}, registrationActivity{ip: ip, dualVerified: dualVerified, enabled: enabled})
}

func (a registrationAttempt) creationContext(ctx context.Context) context.Context {
	return WithRegistrationActivity(ctx, a.network.IP, a.dualVerified, a.policy.repeatEnabled && a.network.IP != "")
}

func (s *AuthService) registrationCreationError(attempt registrationAttempt, err error) error {
	if errors.Is(err, ErrRegistrationVerificationRequired) {
		return s.missingRegistrationVerification(attempt.policy, attempt.codeErr)
	}
	return err
}

// Modes preserve the old requirement on each signup path, independently of risk.
// Implicit legacy captcha was not required by auto-OAuth/verified-account completion.
type registrationMode uint8

const (
	registrationOrdinary registrationMode = iota
	registrationOAuthAuto
	registrationOAuthEmail
	registrationOAuthVerified
	registrationOAuthLegacy
)

func (s *AuthService) prepareRegistration(ctx context.Context, p *registrationPolicy, email, code string, input OAuthRegistrationCaptcha, mode registrationMode) (registrationAttempt, error) {
	a := registrationAttempt{policy: p, network: registrationNetworkFromContext(ctx)}
	riskRequired := p.requiresDual(a.network)
	hasCode := strings.TrimSpace(code) != ""
	// Check the current risk configuration even if the code already carries a proof.
	// Without a complete current provider configuration the registration cannot be
	// accepted as dual-verified. Low-risk users retain their existing global rules.
	var riskConfigErr error
	if p.riskActive() && (riskRequired || hasCode) {
		_, riskConfigErr = s.selectedRiskCaptcha(p)
		if s.emailService == nil {
			riskConfigErr = ErrRegistrationVerificationUnavailable
		}
	}
	if riskRequired {
		if riskConfigErr != nil {
			return a, riskConfigErr
		}
		if !hasCode || isReservedEmail(email) {
			return a, ErrRegistrationVerificationRequired
		}
	}

	// Preserve the original independent OAuth challenge and ordinary email-code
	// skip. Only an ordinary risk continuation may reuse the human proof from
	// a matching code in place of the old standalone registration challenge.
	legacyCheck := mode == registrationOrdinary || mode == registrationOAuthEmail ||
		(mode != registrationOAuthLegacy && (p.captcha.Policy != nil || p.captcha.PolicyInvalid))
	oldEmailSkip := mode == registrationOrdinary && p.emailVerifyEnabled && hasCode
	currentHumanVerified := input.humanVerified
	globalChecked := !legacyCheck || oldEmailSkip || currentHumanVerified
	checkGlobal := func() error {
		if globalChecked {
			return nil
		}
		globalChecked = true
		if mode != registrationOrdinary && mode != registrationOAuthEmail && p.captcha.Policy != nil && p.captcha.Policy.Register && !hasCaptchaProof(input.Proof) {
			if riskRequired {
				return ErrRegistrationVerificationRequired
			}
			return ErrOAuthRegistrationCaptchaRequired
		}
		human, err := s.verifyCaptchaConfigResult(ctx, p.captcha, CaptchaRegister, input.Proof, input.RemoteIP)
		if err != nil {
			if riskRequired {
				return registrationCaptchaError(err)
			}
			return err
		}
		currentHumanVerified = human
		return nil
	}
	// A code marker is usable only under current, complete risk/provider config
	// and while the risk rules are enabled. Defer the old ordinary global check
	// until we know if the actual code matches. Do not bypass a server-forced
	// captcha when an explicit policy incorrectly disabled the register scene.
	deferOrdinaryGlobal := !globalChecked && mode == registrationOrdinary && !p.emailVerifyEnabled &&
		p.riskActive() && hasCode && riskConfigErr == nil && s.registrationCaptchaRequired(p.captcha) &&
		(p.captcha.Policy == nil || p.captcha.Policy.Register)
	if !deferOrdinaryGlobal {
		if err := checkGlobal(); err != nil {
			return a, err
		}
	}
	codeRequired := mode == registrationOAuthEmail || mode == registrationOrdinary && p.emailVerifyEnabled
	if mode == registrationOrdinary && p.emailVerifyEnabled && s.emailService == nil {
		return a, ErrServiceUnavailable
	}
	if codeRequired && (!hasCode || mode == registrationOAuthEmail && email == "") {
		return a, ErrEmailVerifyRequired
	}
	if (!codeRequired && !p.riskActive()) || !hasCode || isReservedEmail(email) {
		return a, nil
	}
	if s.emailService == nil {
		if codeRequired {
			return a, ErrServiceUnavailable
		}
		a.codeErr = ErrRegistrationVerificationUnavailable
		return a, nil
	}

	// Once the actual email and code have matched, validate any additional human
	// proof before the normal delete-on-success. This preserves the valid email
	// code when a required risk challenge is missing, fails or is unavailable, with
	// the same GET/attempt increment/delete commands as the original verifier.
	var deferredGlobalErr error
	_, a.codeErr = s.emailService.verifyRegistrationCode(ctx, email, code, func(markedHuman bool) error {
		if deferOrdinaryGlobal && !globalChecked {
			if markedHuman {
				globalChecked = true
			} else {
				// The marker is absent, so a correct email code alone cannot bypass
				// the old global challenge. A failed challenge leaves the code intact.
				deferredGlobalErr = checkGlobal()
				if deferredGlobalErr != nil {
					return deferredGlobalErr
				}
			}
		}
		if !p.riskActive() {
			return nil
		}
		if riskConfigErr != nil {
			// Do not convert an existing global email requirement into a new
			// configuration gate for a domestic first signup. The repository's
			// repeat-IP decision maps the late rejection to unavailable.
			if codeRequired {
				return nil
			}
			return riskConfigErr
		}
		if markedHuman || currentHumanVerified {
			a.dualVerified = true
			return nil
		}
		if riskRequired || hasCaptchaProof(input.Proof) {
			human, err := s.verifyRiskCaptcha(ctx, p, input)
			if err != nil {
				// A failed *optional* human proof must not reject a valid code
				// expected by the old global email flow. If repeat IP is later
				// discovered, this attempt is still not dual-verified.
				if !riskRequired && codeRequired {
					return nil
				}
				return err
			}
			a.dualVerified = human
		}
		return nil
	})
	if deferredGlobalErr != nil {
		return a, deferredGlobalErr
	}
	if deferOrdinaryGlobal && !globalChecked {
		// The code did not validate, so the old ordinary challenge still applies.
		if err := checkGlobal(); err != nil {
			return a, err
		}
	}
	if a.codeErr != nil {
		a.dualVerified = false
		if codeRequired || riskRequired {
			if mode == registrationOrdinary && codeRequired && !riskRequired {
				// Preserve the original ordinary registration error context.
				return a, fmt.Errorf("verify code: %w", a.codeErr)
			}
			return a, a.codeErr
		}
	}
	if riskRequired && !a.dualVerified {
		return a, s.missingRegistrationVerification(p, a.codeErr)
	}
	return a, nil
}

func hasCaptchaProof(proof CaptchaProof) bool {
	return strings.TrimSpace(proof.TurnstileToken) != "" || strings.TrimSpace(proof.TencentTicket) != ""
}
