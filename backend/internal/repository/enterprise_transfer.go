package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/ent/apikey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

var _ service.EnterpriseTransferRepository = (*userRepository)(nil)

// This query runs again after taking both locks. The company total includes
// former members: closing an account cannot restore capacity to transfer money.
func (r *userRepository) PreviewEnterpriseTransfer(ctx context.Context, userID int64, code string) (*service.EnterpriseTransferPreview, error) {
	var data struct {
		service.EnterpriseTransferPreview
		Settings  map[string]string
		Previous  decimal.Decimal
		SiteOwner bool `json:"site_owner"`
	}
	err := r.enterpriseRead(ctx, &data, `SELECT jsonb_build_object(
        'company_id',e.owner_id,'company',e.name,'email',u.email,
        'balance',u.balance,'frozen',u.frozen_balance,
        'site_owner',EXISTS(SELECT 1 FROM partner_sites s WHERE s.owner_id=u.id),
        'settings',(SELECT jsonb_object_agg(key,value) FROM settings WHERE key IN ($3,$4)),
        'previous',(SELECT COALESCE(sum(member.transfer_amount),0) FROM users staff
            JOIN enterprise_members member ON member.user_id=staff.id WHERE staff.enterprise_id=e.owner_id),
        'wait_seconds',(SELECT COALESCE(ceil(extract(epoch FROM max(o.created_at)+interval '30 minutes'-clock_timestamp())),0)
            FROM payment_orders o WHERE o.user_id=u.id AND o.order_type='balance'
            AND o.created_at>clock_timestamp()-interval '30 minutes'
            AND NOT EXISTS (SELECT 1 FROM redeem_codes rc WHERE rc.code=o.recharge_code AND rc.used_by=u.id AND rc.status='used')),
        'subscription_until',(SELECT max(s.expires_at) FROM user_subscriptions s WHERE s.user_id=u.id
            AND s.deleted_at IS NULL AND s.status='active' AND s.expires_at>clock_timestamp()),
        'rebate',COALESCE(affiliate.aff_quota,0),'frozen_rebate',COALESCE(affiliate.aff_frozen_quota,0))
        FROM enterprise_invitations i JOIN enterprises e ON e.owner_id=i.enterprise_id `+enterpriseLinkJoins+`
        JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL AND owner.status='active'
        JOIN users u ON u.id=$1 AND u.enterprise_id IS NULL AND u.role='user' AND u.status='active' AND u.deleted_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM enterprises own WHERE own.owner_id=u.id)
        LEFT JOIN user_affiliates affiliate ON affiliate.user_id=u.id
        WHERE i.link_code=$2 AND `+enterpriseLinkValid, userID, code,
		service.SettingKeyEnterpriseTransferPersonalLimit, service.SettingKeyEnterpriseTransferCompanyLimit)
	if errors.Is(err, service.ErrEnterpriseForbidden) {
		return nil, service.ErrEnterpriseInvitation
	}
	if err != nil {
		return nil, err
	}
	if data.SiteOwner {
		return nil, service.ErrEnterpriseTransferSite
	}
	data.Calculate(data.Settings, data.Previous)
	return &data.EnterpriseTransferPreview, nil
}

func (r *userRepository) TransferEnterpriseUser(ctx context.Context, old *service.User, code string, confirmed service.EnterpriseTransferPreview, create func(context.Context, *service.User) error) (int64, []string, error) {
	var keys []string
	var memberID int64
	err := r.withEnterpriseLock(ctx, confirmed.CompanyID, func(tx context.Context) error {
		// The ordering here is important: a new order takes a shared lock on
		// the old user. Read orders in a separate statement after the wait.
		_, err := r.enterpriseRow(tx, `SELECT id::text FROM users WHERE id=$1 AND email=$2 AND password_hash=$3
            AND token_version=$4 AND role='user' AND status='active' AND enterprise_id IS NULL AND deleted_at IS NULL FOR UPDATE`,
			old.ID, old.Email, old.PasswordHash, old.TokenVersion)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrEnterpriseTransferChanged
		}
		if err != nil {
			return err
		}
		current, err := r.PreviewEnterpriseTransfer(tx, old.ID, code)
		if err != nil {
			return err
		}
		if err := current.Check(confirmed); err != nil {
			return err
		}

		client := clientFromContext(tx, r.client)
		// Capture the previous keys for the normal post-commit invalidation.
		// The tombstones also release the unique key values on soft deletion.
		keys, err = client.APIKey.Query().Where(apikey.UserIDEQ(old.ID), apikey.DeletedAtIsNil()).Select(apikey.FieldKey).Strings(tx)
		if err != nil {
			return err
		}
		if len(keys) != 0 {
			if err := r.enterpriseWrite(tx, `UPDATE api_keys SET key='__deleted__'||id||'__'||extract(epoch FROM clock_timestamp())::text,
                deleted_at=now(),updated_at=now() WHERE user_id=$1 AND deleted_at IS NULL`, old.ID); err != nil {
				return err
			}
		}
		if current.Amount.IsPositive() {
			if err := r.enterpriseWrite(tx, `UPDATE users SET balance=balance-$2 WHERE id=$1 AND deleted_at IS NULL AND balance>=$2`,
				old.ID, current.Amount); err != nil {
				return err
			}
		}
		if err := r.deleteUser(tx, client, old.ID); err != nil {
			return err
		}
		member := &service.User{
			Email: old.Email, Username: old.Username, PasswordHash: old.PasswordHash,
			Role: service.RoleUser, Status: service.StatusActive, EnterpriseID: current.CompanyID,
			EnterpriseRole: service.EnterpriseMember, BalanceNotifyEnabled: true,
		}
		if err := create(tx, member); err != nil {
			return err
		}
		if err := r.claimEnterpriseInvitation(tx, current.CompanyID, code, member.ID, current.Amount); err != nil {
			return err
		}
		memberID = member.ID
		if current.Amount.IsZero() {
			return nil
		}
		// Do not alter total_recharged, the owner's check-in tier or the
		// amount eligible for invoicing. Lock the company wallet last.
		return r.enterpriseWrite(tx, `UPDATE users SET balance=balance+$2,updated_at=now()
            WHERE id=$1 AND enterprise_id=id AND enterprise_role='owner' AND deleted_at IS NULL`, current.CompanyID, current.Amount)
	})
	if err != nil {
		return 0, nil, err
	}
	return memberID, keys, nil
}
