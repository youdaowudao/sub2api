package repository

import (
	"context"
	"fmt"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *affiliateRepository) LookupInviter(ctx context.Context, lookup service.InviterLookup) (*service.InviterAccount, error) {
	const projection = "SELECT u.id, u.email, u.username, u.status FROM users u "
	const personal = "WHERE u.deleted_at IS NULL AND u.partner_site_id IS NULL AND u.enterprise_id IS NULL AND "
	var query string
	var arg any
	switch {
	case lookup.ID > 0:
		query = projection + personal + "u.id = $1"
		arg = lookup.ID
	case lookup.Email != "":
		query = projection + personal + "LOWER(TRIM(u.email)) = $1 LIMIT 2"
		arg = normalizeEmailLookupValue(lookup.Email)
	case lookup.Code != "":
		query = projection + "JOIN user_affiliates a ON a.user_id = u.id " + personal + "a.aff_code = $1"
		arg = lookup.Code
	default:
		return nil, service.ErrInvalidInviterInput
	}

	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, query, arg)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var inviter service.InviterAccount
	var status string
	if err := rows.Scan(&inviter.ID, &inviter.Email, &inviter.Username, &status); err != nil {
		return nil, err
	}
	if rows.Next() {
		return nil, service.ErrInviterAccountAmbiguous
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if status != service.StatusActive {
		return nil, nil
	}
	return &inviter, nil
}

func (r *affiliateRepository) GetUserInviter(ctx context.Context, userID int64) (*service.InviterAccount, error) {
	rows, err := clientFromContext(ctx, r.client).QueryContext(ctx, `
SELECT COALESCE(a.inviter_id, 0), COALESCE(inviter.email, ''), COALESCE(inviter.username, '')
FROM users u
LEFT JOIN user_affiliates a ON a.user_id = u.id
LEFT JOIN users inviter ON inviter.id = a.inviter_id AND inviter.deleted_at IS NULL AND inviter.partner_site_id IS NULL AND inviter.status = $3
WHERE u.id = $1 AND u.deleted_at IS NULL AND u.partner_site_id IS NULL AND u.role = $2 AND u.enterprise_id IS NULL`, userID, service.RoleUser, service.StatusActive)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrUserNotFound
	}
	var inviter service.InviterAccount
	if err := rows.Scan(&inviter.ID, &inviter.Email, &inviter.Username); err != nil {
		return nil, err
	}
	if inviter.ID == 0 {
		return nil, nil
	}
	return &inviter, nil
}

func (r *affiliateRepository) SetUserInviter(ctx context.Context, userID, expectedID, inviterID int64) (*service.InviterChange, error) {
	var result *service.InviterChange
	err := r.withTx(ctx, func(txCtx context.Context, client *dbent.Client) error {
		var err error
		result, err = setUserInviter(txCtx, client, userID, expectedID, inviterID)
		return err
	})
	if err == nil {
		return result, nil
	}
	if result != nil {
		// The database can commit even if its acknowledgment never reaches us.
		return nil, service.ErrInviterNotConfirmed.WithCause(err)
	}
	if infraerrors.Reason(err) != infraerrors.UnknownReason {
		return nil, err
	}
	return nil, service.ErrInviterChangeRolledBack.WithCause(err)
}

type inviterParticipant struct {
	service.InviterAccount
	role         string
	status       string
	enterprise   bool
	affiliate    bool
	currentOwner int64
}

func loadInviterParticipants(ctx context.Context, client *dbent.Client, userID, inviterID int64) (inviterParticipant, inviterParticipant, error) {
	var target, inviter inviterParticipant
	rows, err := client.QueryContext(ctx, `
SELECT u.id, u.email, u.username, u.role, u.status, u.enterprise_id IS NOT NULL, a.user_id IS NOT NULL, COALESCE(a.inviter_id, 0)
FROM users u
LEFT JOIN user_affiliates a ON a.user_id = u.id
WHERE u.id IN ($1, $2) AND u.deleted_at IS NULL AND u.partner_site_id IS NULL`, userID, inviterID)
	if err != nil {
		return target, inviter, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var account inviterParticipant
		if err := rows.Scan(&account.ID, &account.Email, &account.Username, &account.role,
			&account.status, &account.enterprise, &account.affiliate, &account.currentOwner); err != nil {
			return target, inviter, err
		}
		if account.ID == userID {
			target = account
		} else {
			inviter = account
		}
	}
	return target, inviter, rows.Err()
}

func setUserInviter(ctx context.Context, client *dbent.Client, userID, expectedID, inviterID int64) (*service.InviterChange, error) {
	target, inviter, err := loadInviterParticipants(ctx, client, userID, inviterID)
	if err != nil {
		return nil, err
	}
	if target.ID == 0 {
		return nil, service.ErrUserNotFound
	}
	if target.role != service.RoleUser || target.enterprise {
		return nil, service.ErrInviterRequiresUserRole
	}
	if target.currentOwner != inviterID && target.currentOwner != expectedID {
		return nil, service.ErrInviterChanged
	}
	result := &service.InviterChange{PreviousID: target.currentOwner}
	if inviterID != 0 {
		if inviter.status == service.StatusActive && !inviter.enterprise {
			result.Inviter = &inviter.InviterAccount
		} else if target.currentOwner == inviterID {
			result.Inviter = &service.InviterAccount{ID: inviterID}
		} else {
			return nil, service.ErrInviterUnavailable
		}
	}
	if target.currentOwner == inviterID {
		return result, nil
	}
	if !target.affiliate {
		if _, err := ensureUserAffiliateWithClient(ctx, client, userID); err != nil {
			return nil, err
		}
	}
	if inviterID != 0 && !inviter.affiliate {
		if _, err := ensureUserAffiliateWithClient(ctx, client, inviterID); err != nil {
			return nil, err
		}
	}

	updated, err := client.ExecContext(ctx, `
UPDATE user_affiliates
SET inviter_id = NULLIF($2::bigint, 0), updated_at = NOW()
WHERE user_id = $1 AND inviter_id IS NOT DISTINCT FROM NULLIF($3::bigint, 0)
  AND EXISTS (SELECT 1 FROM users WHERE id=$1 AND enterprise_id IS NULL AND deleted_at IS NULL)
  AND ($2::bigint=0 OR EXISTS (SELECT 1 FROM users WHERE id=$2 AND enterprise_id IS NULL AND deleted_at IS NULL))`, userID, inviterID, expectedID)
	if err != nil {
		return nil, fmt.Errorf("save inviter: %w", err)
	}
	affected, err := updated.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, service.ErrInviterChanged
	}
	_, err = client.ExecContext(ctx, `
UPDATE user_affiliates
SET aff_count = CASE WHEN user_id = $2 THEN aff_count + 1 ELSE GREATEST(aff_count - 1, 0) END,
	updated_at = NOW()
WHERE user_id IN ($1, $2)`, target.currentOwner, inviterID)
	if err != nil {
		return nil, fmt.Errorf("update invite counts: %w", err)
	}
	result.Changed = true
	return result, nil
}
