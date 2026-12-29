package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *partnerRepository) ListCustomerReceipts(ctx context.Context, ownerID, customerID int64, offset, limit int) ([]service.PartnerCustomerReceipt, int64, error) {
	// Only actual debits to this wallet can be recovered by this owner.
	const query = `WITH source AS (
 SELECT e.id,e.code_id,e.created_at,-e.amount AS original,e.recovered,
 GREATEST(0,LEAST(-e.amount-e.recovered,u.balance)) AS available
 FROM partner_sites s JOIN users u ON u.partner_site_id=s.id
 JOIN partner_wallet_entries e ON e.site_id=s.id AND e.customer_id=u.id
 WHERE s.owner_id=$1 AND u.id=$2 AND u.deleted_at IS NULL
 AND e.kind IN ($3,$4) AND e.amount<0
 ), page AS (SELECT * FROM source ORDER BY id DESC LIMIT $5 OFFSET $6)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),count(*) FROM source`
	var result []service.PartnerCustomerReceipt
	total, err := r.readPartnerList(ctx, query, []any{ownerID, customerID, service.RedeemTypePartnerCredit, service.PartnerCustomerFund, limit, offset}, &result)
	return result, total, err
}

func (r *partnerRepository) MoveCustomerMoney(ctx context.Context, ownerID, customerID int64, op service.PartnerCustomerTransfer) (*service.PartnerTransferResult, error) {
	var out service.PartnerTransferResult
	err := r.InTransaction(ctx, func(ctx context.Context) error {
		client := clientFromContext(ctx, r.client)
		// Lock in redemption order: customer, original credit (if any), wallet.
		// Take the request snapshot after waiting for an earlier submit to finish.
		const lock = `SELECT s.id, s.state='active' AND EXISTS (
 SELECT 1 FROM settings WHERE key=$3 AND value::jsonb->'enabled'='true'::jsonb AND ` + partnerHasAddress + `
 ) AS operating FROM partner_sites s JOIN users u ON s.id=u.partner_site_id
 WHERE s.owner_id=$1 AND u.id=$2 AND u.deleted_at IS NULL
 FOR UPDATE OF u`
		var site int64
		var operating bool
		returning := op.Action == service.PartnerCustomerReturn
		err := scanSingleRow(ctx, client, lock, []any{ownerID, customerID, service.SettingKeyPartnerPolicy}, &site, &operating)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrUserNotFound
		}
		if err != nil {
			return err
		}

		const stmt = `WITH prior AS (
 SELECT id,customer_id,actor_id,kind,source_id,amount,reason
 FROM partner_wallet_entries WHERE site_id=$1 AND request_id=$3
 ), source AS (
 UPDATE partner_wallet_entries e SET recovered=recovered+$4::numeric
 WHERE $10::boolean AND e.site_id=$1 AND e.id=$5 AND e.customer_id=$2 AND e.kind IN ('partner_credit','customer_fund')
 AND e.amount<0 AND -e.amount-e.recovered >= $4 AND NOT EXISTS(SELECT 1 FROM prior)
 RETURNING e.id
 ), adjusted AS (
 UPDATE users u SET balance=balance+CASE WHEN $5::bigint=0 THEN $4::numeric ELSE -$4::numeric END,
 total_recharged=total_recharged+CASE WHEN $5=0 THEN $4::numeric ELSE 0 END,updated_at=now()
 WHERE $10 AND u.id=$2 AND u.partner_site_id=$1 AND u.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM prior)
 AND ($5=0 OR (balance >= $4 AND EXISTS(SELECT 1 FROM source)))
 RETURNING u.id,u.balance,COALESCE(u.frozen_balance,0) AS held
 ), moved AS (
 UPDATE partner_wallets w SET balance=w.balance+CASE WHEN $5=0 THEN -$4::numeric ELSE $4::numeric END
 FROM adjusted a WHERE w.site_id=$1 AND ($5>0 OR w.balance>=$4)
 RETURNING w.balance,a.balance AS customer_after
 ), posted AS (
 INSERT INTO partner_wallet_entries(site_id,kind,actor_id,customer_id,request_id,source_id,amount,balance_after,customer_after,reason)
 SELECT $1,$6,$7,$2,$3,NULLIF($5,0),CASE WHEN $5=0 THEN -$4::numeric ELSE $4::numeric END,
 balance,customer_after,$8 FROM moved
 RETURNING id,amount,balance_after,customer_after
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,reason,before_data,after_data,client_ip)
 SELECT $1,$7,$6,$8,jsonb_build_object('customer_id',$2,'balance',customer_after+amount,'wallet',balance_after-amount),
 jsonb_build_object('customer_id',$2,'balance',customer_after,'wallet',balance_after,'receipt',id,'source',NULLIF($5,0)),NULLIF($9,'')::inet FROM posted
 )
 SELECT id,balance_after,customer_after,false,true,
 CASE WHEN amount<0 AND customer_after+amount+held<0
      THEN partner_collect_usage_debt($1,$2,least(-amount,-customer_after-amount-held))
      ELSE 0 END
 FROM posted CROSS JOIN (SELECT held FROM adjusted) AS funds
 UNION ALL
 -- Return the original receipt ID with the current balances, so retrying
 -- an earlier operation cannot overwrite later activity on the owner dashboard.
 SELECT id,(SELECT balance FROM partner_wallets WHERE site_id=$1),
 (SELECT balance FROM users WHERE id=$2 AND partner_site_id=$1),true,
 (customer_id=$2 AND actor_id=$7 AND kind=$6 AND reason=$8 AND COALESCE(source_id,0)=$5 AND
 amount=CASE WHEN $5=0 THEN -$4::numeric ELSE $4::numeric END),0
 FROM prior`
		var matches bool
		var collected float64
		err = scanSingleRow(ctx, client, stmt, []any{site, customerID, op.RequestID, op.Amount, op.SourceID, op.Action, ownerID, op.Reason, service.PartnerClientIP(ctx), operating || returning}, &out.ID, &out.WalletBalance, &out.CustomerBalance, &out.Replayed, &matches, &collected)
		if errors.Is(err, sql.ErrNoRows) {
			if !operating && !returning {
				return service.ErrPartnerTransferPaused
			}
			if returning {
				return service.ErrPartnerRecoveryLimit
			}
			return service.ErrPartnerInventoryShort
		}
		if err != nil {
			return err
		}
		if !matches {
			return service.ErrPartnerRequestMismatch
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
