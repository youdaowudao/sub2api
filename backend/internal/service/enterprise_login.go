package service

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrEnterpriseLoginRequired       = infraerrors.Forbidden("ENTERPRISE_LOGIN_REQUIRED", "公司已启用登录验证，请使用密码和验证码登录，或使用通行密钥")
	ErrEnterpriseVerificationExpired = infraerrors.BadRequest("ENTERPRISE_VERIFICATION_EXPIRED", "验证已失效，请重新发起验证")
	ErrEnterpriseVerificationFailed  = infraerrors.BadRequest("ENTERPRISE_VERIFICATION_FAILED", "验证码不正确，请重新输入")
)

type enterpriseLoginProofKey struct{}
type enterpriseLoginProof struct {
	userID  int64
	version int64
}

// A proof is local to this request. Never trust a client-supplied flag.
func WithEnterpriseLoginProof(ctx context.Context, user *User) context.Context {
	if user.EnterpriseID == 0 {
		return ctx
	}
	return context.WithValue(ctx, enterpriseLoginProofKey{}, enterpriseLoginProof{user.ID, resolvedTokenVersion(user)})
}

func hasEnterpriseLoginProof(ctx context.Context, user *User) bool {
	proof, ok := ctx.Value(enterpriseLoginProofKey{}).(enterpriseLoginProof)
	return ok && proof.userID == user.ID && proof.version == resolvedTokenVersion(user)
}

func (s *AuthService) CheckEnterpriseLogin(ctx context.Context, user *User) error {
	if user == nil || user.EnterpriseID == 0 {
		return nil
	}
	repo, ok := s.userRepo.(EnterpriseRepository)
	if !ok {
		return ErrServiceUnavailable
	}
	required, err := repo.EnterpriseLoginRequired(ctx, user.EnterpriseID)
	if err != nil {
		return ErrServiceUnavailable
	}
	if required {
		return ErrEnterpriseLoginRequired
	}
	return nil
}

const (
	EnterpriseLogin        = "login"
	EnterpriseEnableLogin  = "enable"
	EnterpriseDisableLogin = "disable"
	EnterpriseChangeEmail  = "email"
	EnterpriseOpenAccount  = "open_company"
	EnterpriseCloseAccount = "restore_personal"
)

// The account snapshot is only trusted within the request that verified it.
// The repository checks the password and policy again under the company lock.
type enterpriseSwitchAccountKey struct{}

func WithVerifiedEnterpriseSwitch(ctx context.Context, user *User) context.Context {
	return context.WithValue(ctx, enterpriseSwitchAccountKey{}, user)
}

func (u *User) MatchesTokenVersion(version int64) bool {
	return resolvedTokenVersion(u) == version
}

func VerifiedEnterpriseSwitch(ctx context.Context, id int64) *User {
	user, _ := ctx.Value(enterpriseSwitchAccountKey{}).(*User)
	if user == nil || user.ID != id {
		return nil
	}
	return user
}

type EnterpriseVerification struct {
	LoginRequired bool
	TotpEnabled   bool
	TotpEnabledAt *time.Time
	Purpose       string
	Version       int64
	EmailCode     string
}

type enterpriseVerificationCache interface {
	ReserveEnterpriseEmail(context.Context, int64, time.Duration) (bool, error)
	ConsumeEnterpriseVerification(context.Context, string) (bool, error)
}

func (s *TotpService) StartEnterpriseVerification(ctx context.Context, user *User, purpose string, email bool) (string, error) {
	transfer := strings.HasPrefix(purpose, "transfer:")
	personal := transfer || purpose == EnterpriseOpenAccount
	if s == nil || user == nil || !user.IsActive() || (user.EnterpriseID == 0) != personal || transfer && user.Role != RoleUser {
		return "", ErrEnterpriseForbidden
	}
	cache, ok := s.cache.(enterpriseVerificationCache)
	if !ok {
		return "", ErrServiceUnavailable
	}
	token, err := generateRandomToken(32)
	if err != nil {
		return "", ErrServiceUnavailable
	}
	session := &TotpLoginSession{
		UserID: user.ID, Email: user.Email, TokenExpiry: time.Now().Add(totpLoginTTL),
		Enterprise: &EnterpriseVerification{Purpose: purpose, Version: resolvedTokenVersion(user), LoginRequired: user.EnterpriseLoginRequired,
			TotpEnabled: user.TotpEnabled, TotpEnabledAt: user.TotpEnabledAt},
	}
	if email {
		if s.emailService == nil || !hasBindableEmailIdentitySubject(user.Email) {
			return "", infraerrors.BadRequest("ENTERPRISE_EMAIL_UNAVAILABLE", "请先绑定可接收验证码的邮箱，或联系主站管理员")
		}
		allowed, err := cache.ReserveEnterpriseEmail(ctx, user.ID, verifyCodeCooldown)
		if err != nil {
			return "", ErrServiceUnavailable
		}
		if !allowed {
			return "", infraerrors.TooManyRequests("ENTERPRISE_EMAIL_COOLDOWN", "验证码已发送，请等一分钟后再试")
		}
		code, err := s.emailService.GenerateVerifyCode()
		if err != nil {
			return "", ErrServiceUnavailable
		}
		session.Enterprise.EmailCode = code
	}
	if err := s.cache.SetLoginSession(ctx, token, session, totpLoginTTL); err != nil {
		return "", ErrServiceUnavailable
	}
	if email {
		body := fmt.Sprintf("您的企业账户验证码为 <strong>%s</strong>，5 分钟内有效。请勿向他人提供验证码。", session.Enterprise.EmailCode)
		if err := s.emailService.SendEmail(ctx, user.Email, "企业账户验证", body); err != nil {
			_ = s.cache.DeleteLoginSession(ctx, token)
			return "", infraerrors.ServiceUnavailable("ENTERPRISE_EMAIL_SEND_FAILED", "验证码发送失败，请稍后重试或联系主站管理员")
		}
	}
	return token, nil
}

func (s *TotpService) VerifyEnterpriseSession(ctx context.Context, session *TotpLoginSession, user *User, token, code, purpose string) error {
	if session == nil || session.Enterprise == nil || session.Enterprise.Purpose != purpose ||
		session.UserID != user.ID || session.Email != user.Email || !user.IsActive() ||
		session.Enterprise.Version != resolvedTokenVersion(user) || !time.Now().Before(session.TokenExpiry) {
		return ErrEnterpriseVerificationExpired
	}
	verification := session.Enterprise
	if verification.TotpEnabled != user.TotpEnabled || (verification.TotpEnabledAt == nil) != (user.TotpEnabledAt == nil) ||
		(verification.TotpEnabledAt != nil && !verification.TotpEnabledAt.Equal(*user.TotpEnabledAt)) ||
		((purpose == EnterpriseLogin || purpose == EnterpriseOpenAccount || purpose == EnterpriseCloseAccount) &&
			verification.LoginRequired != user.EnterpriseLoginRequired) {
		return ErrEnterpriseVerificationExpired
	}
	cache, ok := s.cache.(enterpriseVerificationCache)
	if !ok {
		return ErrServiceUnavailable
	}
	if session.Enterprise.EmailCode == "" {
		if err := s.VerifyCode(ctx, user.ID, code); err != nil {
			return err
		}
	} else {
		attempts, err := s.cache.IncrementVerifyAttempts(ctx, user.ID)
		if err != nil {
			return ErrServiceUnavailable
		}
		if attempts > maxTotpAttempts {
			return ErrTotpTooManyAttempts
		}
		if subtle.ConstantTimeCompare([]byte(code), []byte(session.Enterprise.EmailCode)) != 1 {
			return ErrEnterpriseVerificationFailed
		}
	}
	consumed, err := cache.ConsumeEnterpriseVerification(ctx, token)
	if err != nil {
		return ErrServiceUnavailable
	}
	if !consumed {
		return ErrEnterpriseVerificationExpired
	}
	if session.Enterprise.EmailCode != "" {
		_ = s.cache.ClearVerifyAttempts(ctx, user.ID)
	}
	return nil
}
