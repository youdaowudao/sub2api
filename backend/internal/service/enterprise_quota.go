package service

import (
	"context"
	"log/slog"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var (
	ErrEnterpriseBalanceInsufficient = infraerrors.Forbidden("ENTERPRISE_BALANCE_INSUFFICIENT", "Insufficient company balance.（公司余额不足，请联系企业管理员）")
	ErrEnterpriseQuotaExceeded       = infraerrors.TooManyRequests("ENTERPRISE_QUOTA_EXCEEDED", "Your spending limit has been reached.（个人额度已用完，请等待恢复或联系企业管理员）")
	ErrEnterpriseQuotaUnavailable    = infraerrors.ServiceUnavailable("ENTERPRISE_QUOTA_UNAVAILABLE", "Unable to verify your spending limit. Please retry later.（暂时无法核对个人额度，请稍后重试）")
)

// All keys of a member share a single decision. The database holds the amounts.
const (
	EnterpriseQuotaAllowed  = "ok"
	EnterpriseQuotaExceeded = "over"
	enterpriseQuotaTTL      = time.Minute
	enterpriseQuotaLoadTTL  = 5 * time.Second
	enterpriseQuotaSaveTTL  = 15 * time.Second
)

type EnterpriseQuotaState struct {
	Exceeded bool       `json:"exceeded"`
	ResetAt  *time.Time `json:"reset_at"`
}

type EnterpriseQuotaCache interface {
	// A nil balance is a miss, distinct from an empty wallet.
	EnterpriseAdmission(ctx context.Context, payerID, memberID int64) (*float64, string, error)
	ReserveEnterpriseQuota(ctx context.Context, memberID int64, token string, ttl time.Duration, saving bool) (bool, error)
	PublishEnterpriseQuota(ctx context.Context, memberID int64, token, state string, ttl time.Duration) (bool, error)
	InvalidateEnterpriseQuota(ctx context.Context, memberID int64) error
}

type enterpriseQuotaReader interface {
	EnterpriseQuota(ctx context.Context, memberID int64) (EnterpriseQuotaState, error)
}

func saveEnterpriseMember(ctx context.Context, repo EnterpriseRepository, cache EnterpriseQuotaCache, actor EnterpriseIdentity, id int64, settings EnterpriseSettings) (*EnterpriseSpending, error) {
	txCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var token string
	started := time.Now()
	var state EnterpriseQuotaState
	spending, err := repo.SaveEnterpriseMember(txCtx, actor, id, settings, func(ctx context.Context, saved EnterpriseQuotaState) error {
		// Only an authorized update may replace the member's cache entry.
		// Failure before commit rolls the settings change back.
		state = saved
		token = "save:" + uuid.NewString()
		reserved, err := cache.ReserveEnterpriseQuota(ctx, id, token, enterpriseQuotaSaveTTL, true)
		if err != nil || !reserved {
			return ErrEnterpriseQuotaUnavailable.WithCause(err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if token == "" {
		return spending, nil
	}
	// Commit has succeeded. On a failed publication the save token expires
	// and the next load reads the committed state.
	writeCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), cacheWriteTimeout)
	defer stop()
	if _, err := publishEnterpriseQuota(writeCtx, cache, id, token, state, started); err != nil {
		slog.Warn("enterprise settings committed but quota publication failed", "member_id", id, "error", err)
	}
	return spending, nil
}

func publishEnterpriseQuota(ctx context.Context, cache EnterpriseQuotaCache, id int64, token string, state EnterpriseQuotaState, started time.Time) (bool, error) {
	value := EnterpriseQuotaAllowed
	deadline := started.Add(enterpriseQuotaTTL)
	if state.Exceeded {
		value = EnterpriseQuotaExceeded
		if state.ResetAt != nil && state.ResetAt.Before(deadline) {
			deadline = *state.ResetAt
		}
	}
	// A delayed response must not extend a decision past a reset.
	ttl := time.Until(deadline).Truncate(time.Millisecond)
	if ttl <= 0 {
		return false, nil
	}
	return cache.PublishEnterpriseQuota(ctx, id, token, value, ttl)
}

func (u *User) insufficientBalanceError() error {
	if u.IsEnterpriseMember() {
		return ErrEnterpriseBalanceInsufficient
	}
	return ErrInsufficientBalance
}

func (s *BillingCacheService) checkEnterpriseBalance(ctx context.Context, user *User) error {
	if _, blocked := s.enterpriseQuotaFailures.Load(user.ID); blocked {
		return ErrEnterpriseQuotaUnavailable
	}
	cache, ok := s.cache.(EnterpriseQuotaCache)
	if !ok {
		return ErrEnterpriseQuotaUnavailable
	}
	payerID := user.BalancePayerID()
	balance, status, err := cache.EnterpriseAdmission(ctx, payerID, user.ID)
	if err != nil {
		return ErrEnterpriseQuotaUnavailable.WithCause(err)
	}
	switch status {
	case EnterpriseQuotaExceeded:
		return ErrEnterpriseQuotaExceeded
	case EnterpriseQuotaAllowed:
	case "":
		if err := s.loadEnterpriseQuota(ctx, cache, user.ID); err != nil {
			return err
		}
	default:
		// An active load or save owns the key. Never start a second query.
		return ErrEnterpriseQuotaUnavailable
	}
	if balance == nil {
		value, err := s.loadUserBalance(ctx, payerID)
		if err != nil {
			return ErrEnterpriseQuotaUnavailable.WithCause(err)
		}
		balance = &value
	}
	if s.balanceBelowEligibilityThreshold(*balance) {
		return ErrEnterpriseBalanceInsufficient
	}
	return nil
}

func (s *BillingCacheService) loadEnterpriseQuota(ctx context.Context, cache EnterpriseQuotaCache, memberID int64) error {
	reader, ok := s.userRepo.(enterpriseQuotaReader)
	if !ok {
		return ErrEnterpriseQuotaUnavailable
	}
	token := "load:" + uuid.NewString()
	won, err := cache.ReserveEnterpriseQuota(ctx, memberID, token, enterpriseQuotaLoadTTL, false)
	if err != nil || !won {
		return ErrEnterpriseQuotaUnavailable.WithCause(err)
	}
	// On failure, let the short lease expire rather than sending a burst of
	// requests straight through to the database.
	started := time.Now()
	loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), balanceLoadTimeout)
	defer cancel()
	state, err := reader.EnterpriseQuota(loadCtx, memberID)
	if err != nil {
		return ErrEnterpriseQuotaUnavailable.WithCause(err)
	}
	published, err := publishEnterpriseQuota(loadCtx, cache, memberID, token, state, started)
	if err != nil || !published {
		return ErrEnterpriseQuotaUnavailable.WithCause(err)
	}
	if state.Exceeded {
		return ErrEnterpriseQuotaExceeded
	}
	return nil
}

func (s *BillingCacheService) invalidateEnterpriseQuota(ctx context.Context, memberID int64) {
	cache, ok := s.cache.(EnterpriseQuotaCache)
	if !ok {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, cacheWriteTimeout)
	defer cancel()
	if err := cache.InvalidateEnterpriseQuota(writeCtx, memberID); err != nil {
		s.blockEnterpriseAdmission(memberID, err)
	}
}

func (s *BillingCacheService) blockEnterpriseAdmission(memberID int64, err error) {
	// The charge has committed. Block new admissions on this instance
	// until even the longest-lived old permission has expired.
	failure := time.Now()
	s.enterpriseQuotaFailures.Store(memberID, failure)
	time.AfterFunc(enterpriseQuotaTTL, func() {
		s.enterpriseQuotaFailures.CompareAndDelete(memberID, failure)
	})
	slog.Warn("enterprise quota invalidation failed", "member_id", memberID, "error", err)
}

// Media changes the payer's spendable balance. Only a reservation that
// exhausts an allowance or a refund needs to touch the member decision.
func (s *BillingCacheService) invalidateMediaFunds(ctx context.Context, payerID, userID int64, exceeded, refund bool) {
	if s == nil {
		return
	}
	if payerID == userID || (!exceeded && !refund) {
		_ = s.InvalidateUserBalance(ctx, payerID)
		return
	}
	cache, ok := s.cache.(interface {
		InvalidateEnterpriseMedia(context.Context, int64, int64, bool) error
	})
	if !ok {
		_ = s.InvalidateUserBalance(ctx, payerID)
		s.invalidateEnterpriseQuota(ctx, userID)
		return
	}
	if err := cache.InvalidateEnterpriseMedia(ctx, payerID, userID, refund); err != nil {
		if !refund {
			s.blockEnterpriseAdmission(userID, err)
		} else {
			slog.Warn("enterprise media refund cache invalidation failed", "member_id", userID, "error", err)
		}
	}
}
