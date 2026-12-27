package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/Wei-Shaw/sub2api/ent/predicate"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func redeemSiteScope(ctx context.Context) predicate.RedeemCode {
	return func(sel *entsql.Selector) {
		if host := service.PartnerFromContext(ctx); host != nil {
			sel.Where(entsql.EQ(sel.C("partner_site_id"), host.ID))
		} else if sel.Dialect() != dialect.SQLite {
			sel.Where(entsql.IsNull(sel.C("partner_site_id")))
		}
	}
}

func (r *redeemCodeRepository) createPartnerInvitations(ctx context.Context, ownerID int64, codes []service.RedeemCode) error {
	batch := make([]string, 0, len(codes))
	for _, code := range codes {
		if code.Type != service.RedeemTypeInvitation || code.Value != 0 {
			return service.ErrInvitationCodeInvalid
		}
		batch = append(batch, code.Code)
	}
	payload, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	const statement = `WITH issued AS (
 INSERT INTO redeem_codes(partner_site_id,code,type,value,status,created_at)
 SELECT s.id,k.code,$3,0,$4,clock_timestamp()
 FROM partner_sites s CROSS JOIN jsonb_array_elements_text($2::jsonb) AS k(code) WHERE s.owner_id=$1
 RETURNING id,code,created_at,partner_site_id
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,after_data,client_ip)
 SELECT partner_site_id,$1,'issue_invitations',jsonb_build_object('ids',jsonb_agg(id),'count',count(*)),NULLIF($5,'')::inet FROM issued GROUP BY partner_site_id
 ) SELECT jsonb_object_agg(code,jsonb_build_object('id',id,'at',created_at)) FROM issued`
	var raw []byte
	err = scanSingleRow(ctx, r.client, statement, []any{ownerID, string(payload), service.RedeemTypeInvitation, service.StatusUnused, service.PartnerClientIP(ctx)}, &raw)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return service.ErrPartnerSiteNotFound
	}
	var ids map[string]struct {
		ID int64     `json:"id"`
		At time.Time `json:"at"`
	}
	if err = json.Unmarshal(raw, &ids); err != nil {
		return err
	}
	if len(ids) != len(codes) {
		return service.ErrPartnerSiteNotFound
	}
	for i := range codes {
		value := ids[codes[i].Code]
		codes[i].ID = value.ID
		codes[i].CreatedAt = value.At
	}
	return nil
}

func (r *partnerRepository) ListInvitations(ctx context.Context, ownerID int64, offset, limit int) ([]service.PartnerInvitation, int64, error) {
	const query = `WITH available AS (
 SELECT c.id,c.code,c.status,c.created_at,c.used_at,c.used_by FROM redeem_codes c
 JOIN partner_sites s ON c.partner_site_id=s.id WHERE s.owner_id=$1 AND c.type=$2
 ), page_rows AS (SELECT * FROM available ORDER BY id DESC LIMIT NULLIF($3,0) OFFSET $4)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page_rows) ORDER BY id DESC) FROM page_rows),'[]'::jsonb),count(*) FROM available`
	var codes []service.PartnerInvitation
	total, err := r.readPartnerList(ctx, query, []any{ownerID, service.RedeemTypeInvitation, limit, offset}, &codes)
	return codes, total, err
}

// Keep issued codes for audit. A submission with a foreign ID cannot cancel
// any local code. Concurrent registration and expiration compete on the same row.
func (r *partnerRepository) VoidInvitations(ctx context.Context, ownerID int64, ids []int64) (int64, error) {
	return r.voidPartnerCodes(ctx, ownerID, ids, service.RedeemTypeInvitation, "void_invitations")
}

func (r *partnerRepository) VoidBalanceCodes(ctx context.Context, ownerID int64, ids []int64) (int64, error) {
	return r.voidPartnerCodes(ctx, ownerID, ids, service.RedeemTypePartnerCredit, "void_balance_codes")
}
func (r *partnerRepository) voidPartnerCodes(ctx context.Context, ownerID int64, ids []int64, kind, action string) (int64, error) {
	payload, err := json.Marshal(ids)
	if err != nil {
		return 0, err
	}
	const query = `WITH requested AS (
 SELECT DISTINCT value::bigint AS id FROM jsonb_array_elements_text($2::jsonb)
 ), matching AS (
 SELECT c.id,c.status,c.partner_site_id FROM redeem_codes c JOIN requested USING(id)
 JOIN partner_sites s ON s.id=c.partner_site_id WHERE s.owner_id=$1 AND c.type=$3
 ORDER BY c.id FOR UPDATE OF c
 ), changed AS (
 UPDATE redeem_codes c SET status=$5,expires_at=now()
 FROM matching m WHERE m.id=c.id AND m.status=$4 AND c.status=$4
 AND (SELECT count(*) FROM requested)=(SELECT count(*) FROM matching)
 RETURNING c.partner_site_id,c.id
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,after_data,client_ip)
 SELECT partner_site_id,$1,$7,jsonb_build_object('ids',jsonb_agg(id),'count',count(*)),NULLIF($6,'')::inet FROM changed GROUP BY partner_site_id
 ) SELECT count(*) FROM changed HAVING (SELECT count(*) FROM requested)=(SELECT count(*) FROM matching)`
	var count int64
	err = scanSingleRow(ctx, r.client, query, []any{ownerID, string(payload), kind, service.StatusUnused, service.StatusExpired, service.PartnerClientIP(ctx), action}, &count)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrRedeemCodeNotFound
	}
	return count, err
}
