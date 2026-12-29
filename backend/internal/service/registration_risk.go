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
	ErrRegistrationCaptchaRequired           = infraerrors.BadRequest("REGISTRATION_CAPTCHA_REQUIRED", "为保护账号安全，请先完成人机验证，再继续注册。")
	ErrRegistrationEmailVerificationRequired = infraerrors.BadRequest("REGISTRATION_EMAIL_VERIFICATION_REQUIRED", "请接收并输入邮箱验证码，再继续注册。")
	ErrRegistrationVerificationRequired      = infraerrors.BadRequest("REGISTRATION_VERIFICATION_REQUIRED", "为保护账号安全，请先完成人机验证，再接收并输入邮箱验证码。")
	ErrRegistrationVerificationUnavailable   = infraerrors.ServiceUnavailable("REGISTRATION_VERIFICATION_UNAVAILABLE", "暂时无法完成注册验证，请稍后重试或联系管理员。")
)

// RegistrationNetwork is supplied exclusively by the trusted registration HTTP entrypoints.
type RegistrationNetwork struct {
	IP, Country     string
	TrustedClientIP bool
}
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
		network = RegistrationNetwork{}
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
	overseasEnabled, overseasEmailEnabled, repeatEnabled        bool
	blacklist                                                   []string
	captcha                                                     CaptchaProviderConfig
	turnstileSiteKey, aliyunPrefix                              string
}

func (s *AuthService) loadRegistrationPolicy(ctx context.Context) (*registrationPolicy, error) {
	if s == nil || s.settingService == nil {
		return nil, ErrRegDisabled
	}
	keys := append([]string{SettingKeyRegistrationEnabled, SettingKeyRegistrationIPBlacklist, SettingKeyEmailVerifyEnabled,
		SettingKeyRegistrationOverseasVerifyEnabled, SettingKeyRegistrationOverseasEmailVerifyEnabled, SettingKeyRegistrationRepeatIPVerifyEnabled, SettingKeyBackendModeEnabled,
		SettingKeyTurnstileSiteKey, SettingKeyAliyunCaptchaPrefix}, captchaProviderConfigKeys...)
	var values map[string]string
	if site := PartnerFromContext(ctx); site != nil {
		values = site.Registration
	} else {
		var err error
		values, err = s.settingService.settingRepo.GetMultiple(ctx, keys)
		if err != nil {
			return nil, ErrRegistrationVerificationUnavailable
		}

	}
	flag := func(key string, defaultValue bool) bool {
		if value, exists := values[key]; exists && value != "true" && value != "false" {
			slog.Warn("invalid registration risk flag; using enabled default", "setting", key)
		}
		return registrationRiskSetting(values, key, defaultValue)
	}
	blacklist, _ := ParseRegistrationIPBlacklist(values[SettingKeyRegistrationIPBlacklist])
	captchaValues := values
	if site := PartnerFromContext(ctx); site != nil {
		var err error
		captchaValues, err = site.captchaSettings()
		if err != nil {
			return nil, err
		}
	}
	return &registrationPolicy{
		registrationEnabled: values[SettingKeyRegistrationEnabled] == "true", emailVerifyEnabled: values[SettingKeyEmailVerifyEnabled] == "true",
		backendModeEnabled: values[SettingKeyBackendModeEnabled] == "true", blacklist: blacklist,
		overseasEnabled: flag(SettingKeyRegistrationOverseasVerifyEnabled, true), overseasEmailEnabled: flag(SettingKeyRegistrationOverseasEmailVerifyEnabled, false), repeatEnabled: flag(SettingKeyRegistrationRepeatIPVerifyEnabled, true),
		captcha:          parseCaptchaProviderConfig(captchaValues),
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

type registrationRequirements struct{ human, email bool }

func (p *registrationPolicy) requirements(network RegistrationNetwork) registrationRequirements {
	overseas := network.Country != "CN"
	unknownIP := p.repeatEnabled && network.IP == ""
	return registrationRequirements{human: overseas && p.overseasEnabled || unknownIP, email: overseas && p.overseasEmailEnabled || unknownIP}
}

func (r registrationRequirements) requiredError() error {
	if r.human && r.email {
		return ErrRegistrationVerificationRequired
	}
	if r.human {
		return ErrRegistrationCaptchaRequired
	}
	return ErrRegistrationEmailVerificationRequired
}

// RegistrationVerificationMode describes the next UI step, not a verified credential.
func RegistrationVerificationMode(err error) string {
	switch {
	case errors.Is(err, ErrRegistrationVerificationRequired):
		return "both"
	case errors.Is(err, ErrRegistrationCaptchaRequired):
		return "captcha"
	case errors.Is(err, ErrRegistrationEmailVerificationRequired):
		return "email"
	default:
		return ""
	}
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

func (s *AuthService) missingRegistrationVerification(policy *registrationPolicy, req registrationRequirements, codeErr error) error {
	if req.human {
		if _, err := s.selectedRiskCaptcha(policy); err != nil {
			return ErrRegistrationVerificationUnavailable
		}
	}
	if req.email && s.emailService == nil {
		return ErrRegistrationVerificationUnavailable
	}
	if codeErr != nil {
		return codeErr
	}
	return req.requiredError()
}

func (s *AuthService) verifyRiskCaptcha(ctx context.Context, policy *registrationPolicy, input OAuthRegistrationCaptcha, req registrationRequirements) (bool, error) {
	selected, err := s.selectedRiskCaptcha(policy)
	if err != nil {
		return false, err
	}
	if selected.Tencent.Enabled {
		if strings.TrimSpace(input.Proof.TencentTicket) == "" || strings.TrimSpace(input.Proof.TencentRandstr) == "" {
			return false, req.requiredError()
		}
	} else if strings.TrimSpace(input.Proof.TurnstileToken) == "" {
		return false, req.requiredError()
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

func (s *AuthService) registrationCaptchaRequired(ctx context.Context, cfg CaptchaProviderConfig) bool {
	if PartnerFromContext(ctx) == nil && s.cfg != nil && s.cfg.Server.Mode == "release" && s.cfg.Turnstile.Required {
		return true
	}
	if cfg.Policy != nil {
		return cfg.Policy.Register
	}
	return cfg.TurnstileEnabled || cfg.Tencent.Enabled || cfg.Aliyun.Enabled
}

func (s *AuthService) verifyRegistrationSendCaptcha(ctx context.Context, input OAuthRegistrationCaptcha, p *registrationPolicy) (bool, error) {
	network := s.registrationNetworkForPolicy(ctx, p)
	req := p.requirements(network)
	if !req.human && p.repeatEnabled && network.IP != "" && !input.humanVerified && !s.registrationCaptchaRequired(ctx, p.captcha) {
		reader, ok := s.userRepo.(RegistrationActivityReader)
		if !ok {
			return false, ErrRegistrationVerificationUnavailable
		}
		recent, err := reader.HasRecentRegistration(ctx, network.IP)
		if err != nil {
			return false, ErrRegistrationVerificationUnavailable
		}
		if recent {
			req = registrationRequirements{human: true, email: true}
		}
	}
	if req.human {
		if _, err := s.selectedRiskCaptcha(p); err != nil || req.email && s.emailService == nil {
			return false, ErrRegistrationVerificationUnavailable
		}
		if input.humanVerified {
			return true, nil
		}
		return s.verifyRiskCaptcha(ctx, p, input, req)
	}
	if req.email && s.emailService == nil {
		return false, ErrRegistrationVerificationUnavailable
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
	policy        *registrationPolicy
	network       RegistrationNetwork
	dualVerified  bool
	emailVerified bool
	codeErr       error
}

func WithRegistrationActivity(ctx context.Context, ip string, dualVerified, enabled bool) context.Context {
	return context.WithValue(ctx, registrationActivityKey{}, registrationActivity{ip: ip, dualVerified: dualVerified, enabled: enabled})
}

func (a registrationAttempt) creationContext(ctx context.Context) context.Context {
	return WithRegistrationActivity(ctx, a.network.IP, a.dualVerified, a.policy.repeatEnabled && a.network.IP != "")
}

func (s *AuthService) registrationCreationError(attempt registrationAttempt, err error) error {
	if errors.Is(err, ErrRegistrationVerificationRequired) {
		return s.missingRegistrationVerification(attempt.policy, registrationRequirements{human: true, email: true}, attempt.codeErr)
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

func (s *AuthService) prepareRegistration(ctx context.Context, p *registrationPolicy, network RegistrationNetwork, email, code string, input OAuthRegistrationCaptcha, mode registrationMode) (registrationAttempt, error) {
	a := registrationAttempt{policy: p, network: network}
	req := p.requirements(a.network)
	hasCode := strings.TrimSpace(code) != ""
	// Only the existing human/repeat rules make an otherwise optional code useful.
	// An overseas email-only switch must not cause unrelated domestic code lookups.
	// If the existing global registration scene already requires human verification,
	// a real proof attached to the required email code remains usable.
	riskEvidence := p.riskActive() || req.email && s.registrationCaptchaRequired(ctx, p.captcha)
	var riskConfigErr error
	if req.human || riskEvidence && hasCode {
		_, riskConfigErr = s.selectedRiskCaptcha(p)
	}
	if req.human && riskConfigErr != nil || req.email && s.emailService == nil {
		return a, ErrRegistrationVerificationUnavailable
	}
	if site := PartnerFromContext(ctx); site != nil && (req.email || mode == registrationOrdinary && p.emailVerifyEnabled || hasCode) {
		if err := site.checkMailer(); err != nil {
			return a, ErrRegistrationVerificationUnavailable
		}
	}
	if req.email && (!hasCode || isReservedEmail(email)) {
		return a, req.requiredError()
	}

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
			if req.human {
				return req.requiredError()
			}
			return ErrOAuthRegistrationCaptchaRequired
		}
		human, err := s.verifyCaptchaConfigResult(ctx, p.captcha, CaptchaRegister, input.Proof, input.RemoteIP)
		if err != nil {
			if req.human {
				return registrationCaptchaError(err)
			}
			return err
		}
		currentHumanVerified = human
		return nil
	}
	deferOrdinaryGlobal := !globalChecked && mode == registrationOrdinary && !p.emailVerifyEnabled &&
		riskEvidence && hasCode && riskConfigErr == nil && s.emailService != nil && s.registrationCaptchaRequired(ctx, p.captcha) &&
		(p.captcha.Policy == nil || p.captcha.Policy.Register)
	if !deferOrdinaryGlobal {
		if err := checkGlobal(); err != nil {
			return a, err
		}
	}

	legacyCodeRequired := mode == registrationOAuthEmail || mode == registrationOrdinary && p.emailVerifyEnabled
	codeRequired := legacyCodeRequired || req.email
	if mode == registrationOrdinary && p.emailVerifyEnabled && s.emailService == nil {
		return a, ErrServiceUnavailable
	}
	if legacyCodeRequired && (!hasCode || mode == registrationOAuthEmail && email == "") {
		return a, ErrEmailVerifyRequired
	}
	ensureRiskHuman := func() error {
		if !req.human || currentHumanVerified {
			return nil
		}
		human, err := s.verifyRiskCaptcha(ctx, p, input, req)
		if err == nil {
			currentHumanVerified = human
		}
		return err
	}
	if (!codeRequired && !riskEvidence) || !hasCode || isReservedEmail(email) {
		return a, ensureRiskHuman()
	}
	if s.emailService == nil {
		if codeRequired {
			return a, ErrServiceUnavailable
		}
		a.codeErr = ErrRegistrationVerificationUnavailable
		return a, ensureRiskHuman()
	}

	// Validate a required human proof before consuming the matching email code.
	// Actual human and email results only become dual evidence if both succeeded.
	var deferredGlobalErr, requiredHumanErr error
	_, a.codeErr = s.emailService.verifyRegistrationCode(ctx, email, code, func(markedHuman bool) error {
		if deferOrdinaryGlobal && !globalChecked {
			if markedHuman {
				globalChecked = true
			} else {
				deferredGlobalErr = checkGlobal()
				if deferredGlobalErr != nil {
					return deferredGlobalErr
				}
			}
		}
		if !riskEvidence {
			return nil
		}
		if riskConfigErr != nil {
			if codeRequired {
				return nil
			}
			return riskConfigErr
		}
		if markedHuman || currentHumanVerified {
			currentHumanVerified = true
			return nil
		}
		if req.human || hasCaptchaProof(input.Proof) {
			proofReq := req
			if !proofReq.human {
				proofReq = registrationRequirements{human: true, email: true}
			}
			human, err := s.verifyRiskCaptcha(ctx, p, input, proofReq)
			if err != nil {
				if req.human {
					requiredHumanErr = err
				}
				if !req.human && codeRequired {
					return nil
				}
				return err
			}
			currentHumanVerified = human
		}
		return nil
	})
	if deferredGlobalErr != nil {
		return a, deferredGlobalErr
	}
	if requiredHumanErr != nil {
		return a, requiredHumanErr
	}
	if deferOrdinaryGlobal && !globalChecked {
		if err := checkGlobal(); err != nil {
			return a, err
		}
	}
	if a.codeErr != nil {
		if codeRequired {
			if mode == registrationOrdinary && legacyCodeRequired && !req.human && !req.email {
				return a, fmt.Errorf("verify code: %w", a.codeErr)
			}
			return a, a.codeErr
		}
		// An optional invalid code is not email proof, but a first signup may
		// still proceed once its independent human requirement is satisfied.
		return a, ensureRiskHuman()
	}
	if err := ensureRiskHuman(); err != nil {
		return a, err
	}
	a.emailVerified = true
	a.dualVerified = riskEvidence && riskConfigErr == nil && currentHumanVerified
	return a, nil
}

func hasCaptchaProof(proof CaptchaProof) bool {
	return strings.TrimSpace(proof.TurnstileToken) != "" || strings.TrimSpace(proof.TencentTicket) != ""
}
