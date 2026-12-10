package service

import (
	"context"
	"strconv"
	"strings"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrInviterAccountAmbiguous    = infraerrors.Conflict("INVITER_ACCOUNT_AMBIGUOUS", "Multiple users match this email. Search by user ID.")
	ErrInviterChanged             = infraerrors.Conflict("INVITER_CHANGED", "The inviter has changed. Reload the current relationship.")
	ErrInviterUnavailable         = infraerrors.BadRequest("INVITER_UNAVAILABLE", "The selected inviter is unavailable.")
	ErrInviterSelf                = infraerrors.BadRequest("INVITER_SELF", "A user cannot be their own inviter.")
	ErrInviterRequiresUserRole    = infraerrors.BadRequest("INVITER_REQUIRES_USER_ROLE", "An inviter can only be set for a regular user.")
	ErrInvitedUserPasswordTooLong = infraerrors.BadRequest("INVITED_USER_PASSWORD_TOO_LONG", "The password must be at most 72 bytes.")
	ErrInvalidInviterInput        = infraerrors.BadRequest("INVALID_INVITER_INPUT", "Invalid inviter parameters.")
	ErrInviterChangeRolledBack    = infraerrors.InternalServer("INVITER_CHANGE_ROLLED_BACK", "The change was not saved. Try again.")
	ErrInviterNotConfirmed        = infraerrors.ServiceUnavailable("INVITER_CHANGE_NOT_CONFIRMED", "The save result could not be confirmed.")
)

type InviterAccount struct {
	ID       int64  `json:"id"`
	Email    string `json:"email"`
	Username string `json:"username"`
}

type InviterLookup struct {
	ID    int64
	Email string
	Code  string
}

type InviterChange struct {
	PreviousID int64
	Inviter    *InviterAccount
	Changed    bool
}

func (s *AffiliateService) LookupInviter(ctx context.Context, match, keyword string) (*InviterAccount, error) {
	if s == nil || s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	keyword = strings.TrimSpace(keyword)
	switch match {
	case "inviter_account":
		if strings.Contains(keyword, "@") {
			return s.repo.LookupInviter(ctx, InviterLookup{Email: keyword})
		}
		if strings.IndexFunc(keyword, func(ch rune) bool { return ch < '0' || ch > '9' }) >= 0 {
			return nil, nil
		}
		id, err := strconv.ParseInt(keyword, 10, 64)
		if err != nil || id <= 0 {
			return nil, nil
		}
		return s.repo.LookupInviter(ctx, InviterLookup{ID: id})
	case "inviter_code":
		code := strings.ToUpper(keyword)
		if !isValidAffiliateCodeFormat(code) {
			return nil, nil
		}
		return s.repo.LookupInviter(ctx, InviterLookup{Code: code})
	default:
		return nil, ErrInvalidInviterInput
	}
}

func (s *adminServiceImpl) GetUserInviter(ctx context.Context, userID int64) (*InviterAccount, error) {
	if s.affiliateInviters == nil || s.affiliateInviters.repo == nil {
		return nil, ErrServiceUnavailable
	}
	return s.affiliateInviters.repo.GetUserInviter(ctx, userID)
}

func (s *adminServiceImpl) SetUserInviter(ctx context.Context, userID, expectedID, inviterID int64) (*InviterChange, error) {
	if userID <= 0 || expectedID < 0 || inviterID < 0 {
		return nil, ErrInvalidInviterInput
	}
	if userID == inviterID {
		return nil, ErrInviterSelf
	}
	if s.affiliateInviters == nil || s.affiliateInviters.repo == nil {
		return nil, ErrInviterChangeRolledBack.WithCause(ErrServiceUnavailable)
	}
	return s.affiliateInviters.repo.SetUserInviter(ctx, userID, expectedID, inviterID)
}

func (s *adminServiceImpl) createUserWithInviter(ctx context.Context, user *User, inviterID int64) error {
	if s.entClient == nil || s.affiliateInviters == nil || s.affiliateInviters.repo == nil {
		return ErrInviterChangeRolledBack.WithCause(ErrServiceUnavailable)
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return ErrInviterChangeRolledBack.WithCause(err)
	}
	defer func() { _ = tx.Rollback() }()

	txCtx := dbent.NewTxContext(ctx, tx)
	if err := s.userRepo.Create(txCtx, user); err != nil {
		if infraerrors.Reason(err) != infraerrors.UnknownReason {
			return err
		}
		return ErrInviterChangeRolledBack.WithCause(err)
	}
	if _, err := s.SetUserInviter(txCtx, user.ID, 0, inviterID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return ErrInviterNotConfirmed.WithCause(err)
	}
	return nil
}
