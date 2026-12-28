package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

func EnterpriseTransferLimits(settings map[string]string) (personal, company float64) {
	return parseEnterpriseAmount(settings[SettingKeyEnterpriseTransferPersonalLimit], 1),
		parseEnterpriseAmount(settings[SettingKeyEnterpriseTransferCompanyLimit], 10)
}

var (
	ErrEnterpriseTransferSite    = infraerrors.Conflict("ENTERPRISE_TRANSFER_SITE", "当前账号是分站站长，转入会注销原账号并影响分站运营。请使用另一个账号加入企业。")
	ErrEnterpriseTransferChanged = infraerrors.Conflict("ENTERPRISE_TRANSFER_CHANGED", "转入金额或账户信息已变化，请重新核对后确认。原账号未注销。")
	ErrEnterpriseTransferBusy    = infraerrors.Conflict("ENTERPRISE_TRANSFER_BUSY", "旧账号还有任务或请求正在结算，请稍后再试。原账号未注销。")
	ErrEnterpriseTransferBalance = infraerrors.BadRequest("ENTERPRISE_TRANSFER_BALANCE", "旧余额超过个人上限，请先使用原账号的余额。原账号未注销。")
	ErrEnterpriseTransferOrder   = infraerrors.Conflict("ENTERPRISE_TRANSFER_ORDER", "旧充值订单尚未到账，请按页面提示等待。原账号未注销。")
)

// All amounts stay decimal from the balance query through the confirmation.
type EnterpriseTransferPreview struct {
	CompanyID         int64           `json:"company_id"`
	Company           string          `json:"company"`
	Email             string          `json:"email"`
	Balance           decimal.Decimal `json:"balance"`
	Frozen            decimal.Decimal `json:"frozen"`
	PersonalLimit     decimal.Decimal `json:"personal_limit"`
	CompanyLimit      decimal.Decimal `json:"company_limit"`
	CompanyRemaining  decimal.Decimal `json:"company_remaining"`
	Amount            decimal.Decimal `json:"amount"`
	Forfeit           decimal.Decimal `json:"forfeit"`
	WaitSeconds       int             `json:"wait_seconds"`
	SubscriptionUntil *time.Time      `json:"subscription_until"`
	Rebate            decimal.Decimal `json:"rebate"`
	FrozenRebate      decimal.Decimal `json:"frozen_rebate"`
}

func (p *EnterpriseTransferPreview) Calculate(settings map[string]string, previous decimal.Decimal) {
	personal, company := EnterpriseTransferLimits(settings)
	p.PersonalLimit = decimal.NewFromFloat(personal)
	p.CompanyLimit = decimal.NewFromFloat(company)
	p.CompanyRemaining = decimal.Max(decimal.Zero, p.CompanyLimit.Sub(previous))
	p.Amount = decimal.Zero
	if !p.Balance.GreaterThan(p.PersonalLimit) {
		p.Amount = decimal.Max(decimal.Zero, decimal.Min(p.Balance, p.CompanyRemaining))
	}
	p.Forfeit = decimal.Max(decimal.Zero, p.Balance.Sub(p.Amount))
}

// A blocked preview can be displayed but can never authorize an account change.
func (p EnterpriseTransferPreview) Check(confirmed EnterpriseTransferPreview) error {
	if p.Balance.GreaterThan(p.PersonalLimit) {
		return ErrEnterpriseTransferBalance
	}
	if p.Frozen.IsPositive() {
		return ErrEnterpriseTransferBusy
	}
	if p.WaitSeconds > 0 {
		return ErrEnterpriseTransferOrder
	}
	if p.CompanyID != confirmed.CompanyID || p.Company != confirmed.Company || p.Email != confirmed.Email ||
		!p.Balance.Equal(confirmed.Balance) || !p.Amount.Equal(confirmed.Amount) || !p.Forfeit.Equal(confirmed.Forfeit) ||
		!p.Rebate.Equal(confirmed.Rebate) || !p.FrozenRebate.Equal(confirmed.FrozenRebate) ||
		!p.PersonalLimit.Equal(confirmed.PersonalLimit) || !p.CompanyLimit.Equal(confirmed.CompanyLimit) ||
		(p.SubscriptionUntil == nil) != (confirmed.SubscriptionUntil == nil) ||
		p.SubscriptionUntil != nil && !p.SubscriptionUntil.Equal(*confirmed.SubscriptionUntil) {
		return ErrEnterpriseTransferChanged
	}
	return nil
}

type EnterpriseTransferRepository interface {
	PreviewEnterpriseTransfer(context.Context, int64, string) (*EnterpriseTransferPreview, error)
	TransferEnterpriseUser(context.Context, *User, string, EnterpriseTransferPreview, func(context.Context, *User) error) (int64, []string, error)
}

// A transfer confirmation is tied to a particular invitation. A code for
// logging in or changing email cannot authorize the account replacement.
func EnterpriseTransferPurpose(code string) string {
	return fmt.Sprintf("transfer:%x", sha256.Sum256([]byte(code)))
}

func (s *AuthService) EnterpriseTransferAccount(ctx context.Context, id int64) (*User, error) {
	user, err := s.userRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if user.Role != RoleUser || !user.IsActive() || user.EnterpriseID != 0 || !hasBindableEmailIdentitySubject(user.Email) {
		return nil, ErrEnterpriseForbidden
	}
	return user, nil
}

func (s *AuthService) PreviewEnterpriseTransfer(ctx context.Context, id int64, code string) (*EnterpriseTransferPreview, error) {
	repo, ok := s.userRepo.(EnterpriseTransferRepository)
	if !ok {
		return nil, ErrServiceUnavailable
	}
	return repo.PreviewEnterpriseTransfer(ctx, id, code)
}

// The handler sets these only after confirming the signed-in account and
// consuming the transfer-specific proof. An administrator cannot supply a password.
type EnterpriseTransferAuthorization struct {
	Admin         bool
	NewPassword   string
	Captcha       OAuthRegistrationCaptcha
	EmailVerified bool
}

func (s *AuthService) TransferEnterpriseUser(ctx context.Context, users *UserService, old *User, code, siteInvitation string, confirmed EnterpriseTransferPreview, proof EnterpriseTransferAuthorization) (int64, error) {
	repo, ok := s.userRepo.(EnterpriseTransferRepository)
	if !ok || users == nil || s.settingService == nil {
		return 0, ErrServiceUnavailable
	}
	policy, err := s.registrationPolicyForAttempt(ctx, proof.Captcha, "", false)
	if err != nil {
		return 0, err
	}
	passwordHash := old.PasswordHash
	if !proof.Admin {
		if len(proof.NewPassword) < 6 {
			return 0, ErrEnterpriseNoPassword
		}
		passwordHash, err = s.HashPassword(proof.NewPassword)
		if err != nil {
			return 0, err
		}
		// The transfer-specific email proof has already been consumed.
		// Apply the same human verification and atomic IP accounting as signup.
		human, err := s.verifyRegistrationSendCaptcha(ctx, proof.Captcha, policy)
		if err != nil {
			return 0, err
		}
		network := s.registrationNetworkForPolicy(ctx, policy)
		if (policy.emailVerifyEnabled || policy.requirements(network).email) && !proof.EmailVerified {
			return 0, ErrRegistrationEmailVerificationRequired
		}
		attempt := registrationAttempt{policy: policy, network: network, dualVerified: human && proof.EmailVerified}
		ctx = attempt.creationContext(ctx)
	} else if passwordHash == "" {
		return 0, ErrEnterpriseNoPassword
	}
	// The guarded create below checks the whitelist and per-domain
	// allowance after the old account has been removed in the same transaction.
	if s.settingService.IsRegistrationEmailBlacklisted(ctx, old.Email) {
		return 0, ErrEmailBlocked
	}
	invitation, err := s.validateOAuthRegistrationInvitation(ctx, siteInvitation)
	if err != nil {
		return 0, err
	}
	plan := s.resolveSignupGrantPlan(ctx, "email")
	rpm := s.settingService.GetDefaultUserRPMLimit(ctx)
	create := func(tx context.Context, member *User) error {
		member.PasswordHash = passwordHash
		member.Concurrency = plan.Concurrency
		member.RPMLimit = rpm
		if err := s.createUserWithRegistrationEmailGuard(tx, member); err != nil {
			return err
		}
		if invitation != nil {
			if err := s.redeemRepo.Use(tx, invitation.ID, member.ID); err != nil {
				return ErrInvitationCodeInvalid
			}
		}
		return nil
	}

	// Use the same reservation as normal billing. With no available balance,
	// an existing positive reservation prevents the transfer from starting.
	cache, ok := users.billingCache.(InflightBalanceReservationCache)
	if !ok {
		return 0, ErrServiceUnavailable
	}
	reservation, err := generateRandomToken(32)
	if err != nil {
		return 0, err
	}
	allowed, _, err := cache.ReserveInflightBalance(ctx, old.ID, reservation, 1e12, 0, time.Minute)
	if err != nil {
		return 0, ErrServiceUnavailable
	}
	if !allowed {
		return 0, ErrEnterpriseTransferBusy
	}
	defer func() {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = cache.ReleaseInflightBalance(releaseCtx, old.ID, reservation)
	}()
	member, keys, err := repo.TransferEnterpriseUser(ctx, old, code, confirmed, create)
	if err != nil {
		return 0, err
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if s.authCacheInvalidator != nil {
		for _, key := range keys {
			s.authCacheInvalidator.InvalidateAuthCacheByKey(cleanup, key)
		}
	}
	if confirmed.Amount.IsPositive() {
		_ = users.billingCache.InvalidateUserBalance(cleanup, confirmed.CompanyID)
	}
	_ = s.RevokeAllUserSessions(cleanup, old.ID)
	_ = s.snapshotPlatformQuotaDefaults(cleanup, member, &plan)
	return member, nil
}
