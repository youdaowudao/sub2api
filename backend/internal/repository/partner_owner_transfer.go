package repository

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Match SumPositiveBalanceByUser, including administrator credits. A refund
// request has not debited the user yet. A held refund is already in balance.
const partnerOwnerFunds = `WITH funds AS (
 SELECT s.id AS site_id,u.id AS owner_id,u.balance,
 s.state='active' AND EXISTS(SELECT 1 FROM settings WHERE key=$2 AND value::jsonb->'enabled'='true'::jsonb) AS operating,
 COALESCE((SELECT sum(value) FROM redeem_codes WHERE used_by=u.id AND type IN ('balance','admin_balance') AND value>0),0) AS recharged,
 COALESCE((SELECT sum(refund_amount) FROM payment_orders WHERE user_id=u.id AND order_type='balance' AND status='REFUND_REQUESTED'),0) AS pending,
 e.id AS receipt,e.amount
 FROM users u JOIN partner_sites s ON s.owner_id=u.id
 LEFT JOIN partner_wallet_entries e ON e.actor_id=u.id AND e.kind='owner_transfer'
 WHERE u.id=$1 AND u.deleted_at IS NULL AND u.status='active' AND u.partner_site_id IS NULL
 ), eligible AS (
 SELECT *,CASE WHEN receipt IS NULL AND operating THEN greatest(0,least(recharged,balance-pending)) ELSE 0 END AS available FROM funds
 )`

func (r *partnerRepository) OwnerTransfer(ctx context.Context, ownerID int64) (*service.PartnerOwnerTransfer, error) {
	const q = partnerOwnerFunds + `
 SELECT site_id,balance,available,pending,operating,COALESCE(receipt,0),COALESCE(amount,0),(SELECT balance FROM partner_wallets WHERE site_id=eligible.site_id)
 FROM eligible`
	var result service.PartnerOwnerTransfer
	err := scanSingleRow(ctx, clientFromContext(ctx, r.client), q, []any{ownerID, service.SettingKeyPartnerPolicy},
		&result.SiteID, &result.Personal, &result.Available, &result.Pending, &result.Enabled, &result.EntryID, &result.Amount, &result.Wallet)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *partnerRepository) TransferToWallet(ctx context.Context, ownerID, expectedSite int64, amount float64) (*service.PartnerOwnerTransfer, error) {
	var result service.PartnerOwnerTransfer
	err := r.InTransaction(ctx, func(ctx context.Context) error {
		client := clientFromContext(ctx, r.client)
		// Read the receipt and refund snapshot in the NEXT statement after any
		// concurrent debit or first transfer has released the owner lock.
		var locked int64
		err := scanSingleRow(ctx, client, `SELECT s.id FROM users u JOIN partner_sites s ON s.owner_id=u.id
 WHERE u.id=$1 AND s.id=$2 AND u.partner_site_id IS NULL AND u.deleted_at IS NULL FOR UPDATE OF u`, []any{ownerID, expectedSite}, &locked)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrPartnerSiteNotFound
		}
		if err != nil {
			return err
		}
		const post = partnerOwnerFunds + `, debited AS (
 UPDATE users u SET balance=u.balance-$3::numeric,updated_at=now()
 FROM eligible a WHERE u.id=a.owner_id AND a.site_id=$4 AND $3::numeric>0 AND $3::numeric<=a.available
 RETURNING a.site_id,u.id,u.balance
 ), moved AS (
 UPDATE partner_wallets w SET balance=w.balance+$3::numeric
 FROM debited d WHERE w.site_id=d.site_id
 RETURNING w.site_id,w.balance,d.balance AS personal,d.id
 ), posted AS (
 INSERT INTO partner_wallet_entries(site_id,actor_id,kind,amount,balance_after)
 SELECT site_id,id,'owner_transfer',$3::numeric,balance FROM moved
 RETURNING id,amount,balance_after
 )
 SELECT a.site_id,a.operating,COALESCE(a.receipt,p.id,0),COALESCE(a.amount,p.amount,0),a.receipt IS NOT NULL,
 COALESCE((SELECT personal FROM moved),a.balance),
 COALESCE(p.balance_after,(SELECT balance FROM partner_wallets WHERE site_id=a.site_id)),a.pending
 FROM eligible a LEFT JOIN posted p ON true WHERE a.site_id=$4`
		err = scanSingleRow(ctx, client, post, []any{ownerID, service.SettingKeyPartnerPolicy, strconv.FormatFloat(amount, 'f', -1, 64), locked},
			&result.SiteID, &result.Enabled, &result.EntryID, &result.Amount, &result.Replayed, &result.Personal, &result.Wallet, &result.Pending)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrPartnerSiteNotFound
		}
		if err != nil {
			return err
		}
		if result.EntryID == 0 {
			if !result.Enabled {
				return service.ErrPartnerOwnerPaused
			}
			return service.ErrPartnerOwnerLimit
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}
