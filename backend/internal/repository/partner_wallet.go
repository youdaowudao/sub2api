package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The scope comes from the authenticated owner. Generation does not debit
// stock. Each returned code has a database ID and a non-secret export batch.
func (r *redeemCodeRepository) issueBalanceCodes(ctx context.Context, ownerID int64, codes []service.RedeemCode) error {
	keys := make([]string, len(codes))
	for i, c := range codes {
		if c.Type != service.RedeemTypePartnerCredit || c.Value != codes[0].Value || c.Value <= 0 {
			return service.ErrInvalidPartnerFaceValue
		}
		keys[i] = c.Code
	}
	payload, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	const stmt = `WITH batch AS (
 SELECT id,nextval('partner_code_batch') AS batch_id FROM partner_sites s
 WHERE owner_id=$1 AND state='active'
 AND EXISTS(SELECT 1 FROM settings WHERE key=$5 AND (value::jsonb->'enabled')='true'::jsonb AND ` + partnerHasAddress + `)
 ), issued AS (
 INSERT INTO redeem_codes(partner_site_id,partner_batch_id,code,type,value,status,created_at)
 SELECT b.id,b.batch_id,k.code,$3,$4::numeric,'unused',now()
 FROM batch b CROSS JOIN jsonb_array_elements_text($2::jsonb) AS k(code)
 RETURNING id,code,partner_site_id,partner_batch_id,created_at
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,after_data,client_ip)
 SELECT partner_site_id,$1,'issue_balance_codes',jsonb_build_object('batch_id',partner_batch_id,'count',count(*),'amount',$4),NULLIF($6,'')::inet
 FROM issued GROUP BY partner_site_id,partner_batch_id
 ) SELECT jsonb_object_agg(code,jsonb_build_object('id',id,'at',created_at,'batch',partner_batch_id)) FROM issued`
	var raw []byte
	err = scanSingleRow(ctx, r.client, stmt, []any{ownerID, string(payload), service.RedeemTypePartnerCredit, codes[0].Value, service.SettingKeyPartnerPolicy, service.PartnerClientIP(ctx)}, &raw)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return service.ErrPartnerSiteNotFound
	}
	var result map[string]struct {
		ID    int64     `json:"id"`
		At    time.Time `json:"at"`
		Batch int64     `json:"batch"`
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		return err
	}
	for i := range codes {
		row, ok := result[codes[i].Code]
		if !ok {
			return service.ErrPartnerSiteNotFound
		}
		codes[i].ID, codes[i].CreatedAt, codes[i].BatchID = row.ID, row.At, row.Batch
	}
	return nil
}

func (r *partnerRepository) ListBalanceCodes(ctx context.Context, ownerID int64, batchID int64, offset, limit int) ([]service.PartnerBalanceCode, int64, error) {
	const q = `WITH visible AS (
 SELECT c.id,c.code,c.value,c.partner_batch_id AS batch_id,c.status,c.used_at,c.used_by,c.created_at
 FROM partner_sites s JOIN redeem_codes c ON s.id=c.partner_site_id
 WHERE s.owner_id=$1 AND c.type=$2 AND ($5::bigint=0 OR c.partner_batch_id=$5) AND (NOT $6::boolean OR (c.status='unused' AND (c.expires_at IS NULL OR c.expires_at>now())))
 ), page AS (SELECT * FROM visible ORDER BY id DESC LIMIT NULLIF($3,0) OFFSET $4)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),count(*) FROM visible`
	var result []service.PartnerBalanceCode
	total, err := r.readPartnerList(ctx, q, []any{ownerID, service.RedeemTypePartnerCredit, limit, offset, batchID, batchID > 0 && limit == 0}, &result)
	return result, total, err
}

func (r *partnerRepository) ListWalletEntries(ctx context.Context, ownerID int64, offset, limit int) ([]service.PartnerWalletEntry, int64, error) {
	const q = `WITH owned AS (SELECT id FROM partner_sites WHERE owner_id=$1),
 page AS (SELECT id,kind,code_id,payment_order_id,customer_id,source_id,reason,amount,balance_after,created_at FROM partner_wallet_entries
 WHERE site_id=(SELECT id FROM owned) ORDER BY id DESC LIMIT $2 OFFSET $3)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),
 (SELECT count(*) FROM partner_wallet_entries WHERE site_id=(SELECT id FROM owned))`
	var result []service.PartnerWalletEntry
	total, err := r.readPartnerList(ctx, q, []any{ownerID, limit, offset}, &result)
	return result, total, err
}

// Claim and settle in the caller's transaction. The amount comes from the
// claimed database row. A short wallet causes rollback, including the claim.
func (r *redeemCodeRepository) ApplyPartnerCode(ctx context.Context, c *service.RedeemCode, userID int64) error {
	tx := dbent.TxFromContext(ctx)
	if tx == nil {
		return errors.New("partner settlement requires a transaction")
	}
	siteID := service.PartnerSiteID(ctx)
	stock := c.Type == service.RedeemTypePartnerStock
	if (stock && siteID != 0) || (!stock && (c.Type != service.RedeemTypePartnerCredit || siteID <= 0)) {
		return service.ErrRedeemCodeNotFound
	}
	// A waiting statement keeps its original snapshot. Lock the account and
	// wallet first, then claim and settle against a fresh snapshot, as for
	// owner transfers. Recheck eligibility in case the site was paused.
	const target = `SELECT s.id FROM partner_sites s JOIN users u ON u.id=$1
 JOIN partner_wallets w ON w.site_id=s.id
 WHERE u.status='active' AND u.deleted_at IS NULL AND
 (($2::bigint=0 AND s.owner_id=$1 AND u.partner_site_id IS NULL AND s.state IN ('active','paused')) OR
 (s.id=$2 AND u.partner_site_id=s.id AND s.state='active'
 AND EXISTS(SELECT 1 FROM settings WHERE key=$3 AND (value::jsonb->'enabled')='true'::jsonb AND ` + partnerHasAddress + `)))`
	client := tx.Client()
	var lockedSite int64
	err := scanSingleRow(ctx, client, target+` FOR NO KEY UPDATE OF u,w`,
		[]any{userID, siteID, service.SettingKeyPartnerPolicy}, &lockedSite)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrRedeemCodeNotFound
	}
	if err != nil {
		return err
	}
	const q = `WITH target AS (` + target + ` AND s.id=$4
 ), claimed AS (
 UPDATE redeem_codes c SET status='used',used_at=clock_timestamp(),used_by=$1
 FROM target t WHERE c.id=$5 AND c.type=$6 AND c.status='unused' AND c.value=$7 AND c.value>0
 AND (c.expires_at IS NULL OR c.expires_at>clock_timestamp())
 AND c.partner_site_id IS NOT DISTINCT FROM NULLIF($2,0)
 RETURNING t.id AS site_id,c.id,c.value,c.used_at
 ), credited AS (
 UPDATE users u SET balance=u.balance+c.value,total_recharged=u.total_recharged+c.value,updated_at=now()
 FROM claimed c WHERE $2>0 AND u.id=$1 AND u.partner_site_id=c.site_id AND u.deleted_at IS NULL AND u.status='active'
 RETURNING u.id,u.balance+COALESCE(u.frozen_balance,0) AS funds
 ), moved AS (
 UPDATE partner_wallets w SET balance=w.balance+CASE WHEN $2=0 THEN c.value ELSE -c.value END
 FROM claimed c WHERE w.site_id=c.site_id AND ($2=0 OR (w.balance>=c.value AND EXISTS(SELECT 1 FROM credited)))
 RETURNING w.site_id,c.id,c.value,c.used_at,w.balance
 ), booked AS (
 INSERT INTO partner_wallet_entries(site_id,kind,code_id,actor_id,customer_id,amount,balance_after,created_at)
 SELECT site_id,$6,id,$1,CASE WHEN $2>0 THEN $1::bigint END,CASE WHEN $2=0 THEN value ELSE -value END,balance,used_at FROM moved
 RETURNING balance_after
 ) SELECT c.used_at,(SELECT balance_after FROM booked),
 CASE WHEN u.funds<c.value AND EXISTS(SELECT 1 FROM booked)
      THEN partner_collect_usage_debt(c.site_id,u.id,least(c.value,c.value-u.funds))
      ELSE 0 END
 FROM claimed c LEFT JOIN credited u ON true`
	var usedAt time.Time
	var balance sql.NullFloat64
	var collected float64
	err = scanSingleRow(ctx, client, q, []any{userID, siteID, service.SettingKeyPartnerPolicy, lockedSite, c.ID, c.Type, c.Value}, &usedAt, &balance, &collected)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrRedeemCodeNotFound
	}
	if err != nil {
		return err
	}
	if !balance.Valid {
		return service.ErrPartnerWalletShort
	}
	c.Status, c.UsedBy, c.UsedAt = service.StatusUsed, &userID, &usedAt
	c.WalletBalance = balance.Float64
	return nil
}
