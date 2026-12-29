package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *partnerRepository) Directory(ctx context.Context, q service.PartnerDirectoryQuery) (*service.PartnerDirectory, error) {
	const stmt = `WITH matches AS (
 SELECT s.id,s.owner_id,u.email,s.name,s.state,s.owner_paused,s.admin_paused,s.pause_reason,s.created_at,s.requested_addresses,d.hostname AS host,
 (SELECT count(*) FROM users c WHERE c.partner_site_id=s.id AND c.deleted_at IS NULL) AS customers
 FROM partner_sites s JOIN users u ON u.id=s.owner_id AND u.partner_site_id IS NULL
 LEFT JOIN partner_domains d ON d.site_id=s.id AND d.platform AND d.active
 WHERE $1='' OR strpos(lower(s.name),lower($1))>0 OR strpos(lower(u.email),lower($1))>0
 OR strpos(lower(d.hostname),lower($1))>0 OR s.id::text=$1
 ), page AS (SELECT * FROM matches ORDER BY id DESC LIMIT $2 OFFSET $3)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),
 count(*),count(*) FILTER(WHERE state='active'),COALESCE(sum(customers),0) FROM matches`
	var result service.PartnerDirectory
	var data []byte
	err := scanSingleRow(ctx, r.client, stmt, []any{q.Search, q.Limit, q.Offset}, &data, &result.Total, &result.Running, &result.Customers)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &result.Sites); err != nil {
		return nil, err
	}
	return &result, nil
}

func (r *partnerRepository) SetState(ctx context.Context, scope service.PartnerScope, active bool, reason string) (service.PartnerOperation, error) {
	// Lock the site before computing both flags. Even while the other party
	// holds the site, a change to this actor's own flag must be persisted.
	const stmt = `WITH previous AS (
 SELECT id,state,owner_paused,admin_paused,pause_reason FROM partner_sites
 WHERE ($1::boolean AND id=$2) OR (NOT $1 AND owner_id=$3) FOR UPDATE
 ), desired AS (
 SELECT p.*,CASE WHEN $1 THEN owner_paused ELSE NOT $4::boolean END AS own,
             CASE WHEN $1 THEN NOT $4::boolean ELSE admin_paused END AS platform
 FROM previous p
 ), changed AS (
 UPDATE partner_sites s SET owner_paused=d.own,admin_paused=d.platform,
 state=CASE WHEN d.own OR d.platform THEN 'paused' ELSE 'active' END,
 pause_reason=CASE WHEN NOT $1 THEN d.pause_reason WHEN $4 THEN '' ELSE $5 END,updated_at=now()
 FROM desired d WHERE s.id=d.id AND (d.owner_paused,d.admin_paused) IS DISTINCT FROM (d.own,d.platform)
 RETURNING s.id,s.state,s.owner_paused,s.admin_paused,s.pause_reason,d.state AS previous_state
 ), audit AS (
 INSERT INTO partner_events(site_id,actor_id,action,reason,before_data,after_data,client_ip)
 SELECT id,$3,CASE WHEN $1 THEN '' ELSE 'owner_' END || CASE WHEN $4 THEN 'resume' ELSE 'pause' END,
 $5,jsonb_build_object('state',previous_state),jsonb_build_object('state',state,'owner_paused',owner_paused,'admin_paused',admin_paused),NULLIF($6,'')::inet FROM changed
 )
 SELECT id,state,owner_paused,admin_paused,pause_reason FROM changed
 UNION ALL SELECT * FROM previous WHERE NOT EXISTS (SELECT 1 FROM changed)`
	var row service.PartnerOperation
	err := scanSingleRow(ctx, r.client, stmt, []any{scope.Admin, scope.SiteID, scope.ActorID, active, reason, service.PartnerClientIP(ctx)},
		&row.SiteID, &row.State, &row.OwnerPaused, &row.AdminPaused, &row.PauseReason)
	if errors.Is(err, sql.ErrNoRows) {
		return row, service.ErrPartnerSiteNotFound
	}
	return row, err
}

func (r *partnerRepository) ReadEvents(ctx context.Context, scope service.PartnerScope, offset, limit int) ([]service.PartnerEvent, int64, error) {
	const stmt = `WITH visible AS (
 SELECT e.id,e.site_id,e.actor_id,e.action,e.before_data AS "before",e.after_data AS "after",e.reason,host(e.client_ip) AS ip,e.created_at
 FROM partner_events e JOIN partner_sites s ON s.id=e.site_id
 WHERE ($1::boolean OR s.owner_id=$2) AND ($3::bigint=0 OR e.site_id=$3)
 ), page AS (SELECT * FROM visible ORDER BY id DESC LIMIT $4 OFFSET $5)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),count(*) FROM visible`
	var result []service.PartnerEvent
	total, err := r.readPartnerList(ctx, stmt, []any{scope.Admin, scope.ActorID, scope.SiteID, limit, offset}, &result)
	return result, total, err
}

func (r *partnerRepository) readPartnerList(ctx context.Context, stmt string, params []any, dest any) (int64, error) {
	var total int64
	var raw []byte
	if err := scanSingleRow(ctx, r.client, stmt, params, &raw, &total); err != nil {
		return 0, err
	}
	return total, json.Unmarshal(raw, dest)
}

const partnerVisibleCustomers = `WITH visible AS (
 SELECT c.id,s.id AS site_id,c.email,c.username,c.status,c.balance,c.concurrency,c.rpm_limit AS rpm,c.created_at,COALESCE(c.partner_disabled_reason,'') AS reason
 FROM users c JOIN partner_sites s ON s.id=c.partner_site_id
 WHERE c.deleted_at IS NULL AND ($1::boolean OR s.owner_id=$2) AND ($3::bigint=0 OR s.id=$3)`

func (r *partnerRepository) ListCustomers(ctx context.Context, scope service.PartnerScope, search string, offset, limit int) ([]service.PartnerCustomer, int64, error) {
	const stmt = partnerVisibleCustomers + `
 AND ($4='' OR strpos(lower(c.email),lower($4))>0 OR strpos(lower(coalesce(c.username,'')),lower($4))>0 OR c.id::text=$4)
 ), page AS (SELECT * FROM visible ORDER BY id DESC LIMIT $5 OFFSET $6)
 SELECT COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY id DESC) FROM page),'[]'::jsonb),count(*) FROM visible`
	var result []service.PartnerCustomer
	total, err := r.readPartnerList(ctx, stmt, []any{scope.Admin, scope.ActorID, scope.SiteID, search, limit, offset}, &result)
	return result, total, err
}

func (r *partnerRepository) SetCustomerState(ctx context.Context, scope service.PartnerScope, userID int64, active bool, reason string) error {
	const stmt = `WITH previous AS (
 SELECT u.id,u.status,s.id AS site_id FROM users u JOIN partner_sites s ON s.id=u.partner_site_id
 WHERE u.id=$1 AND u.deleted_at IS NULL AND ($2::boolean OR s.owner_id=$3) AND s.id=$4 FOR UPDATE OF u
 ), changed AS (
 UPDATE users u SET status=$5,partner_disabled_reason=CASE WHEN $5='active' THEN NULL ELSE $6 END,updated_at=now()
 FROM previous p WHERE p.id=u.id AND u.partner_site_id=p.site_id AND p.status IS DISTINCT FROM $5 RETURNING u.id,p.status AS previous_status,p.site_id
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,reason,before_data,after_data,client_ip)
 SELECT site_id,$3,CASE WHEN $5='active' THEN 'enable_customer' ELSE 'disable_customer' END,$6,
 jsonb_build_object('customer_id',id,'status',previous_status),jsonb_build_object('customer_id',id,'status',$5::text),NULLIF($7,'')::inet
 FROM changed
 ) SELECT id FROM previous`
	status := service.StatusDisabled
	if active {
		status = service.StatusActive
	}
	var id int64
	err := scanSingleRow(ctx, r.client, stmt, []any{userID, scope.Admin, scope.ActorID, scope.SiteID, status, reason, service.PartnerClientIP(ctx)}, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUserNotFound
	}
	return err
}

func (r *partnerRepository) ReadRegistration(ctx context.Context, ownerID int64) (map[string]string, error) {
	var raw []byte
	err := scanSingleRow(ctx, r.client, "SELECT registration FROM partner_sites WHERE owner_id=$1", []any{ownerID}, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	if err = json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *partnerRepository) UpdateRegistration(ctx context.Context, ownerID int64, settings map[string]string) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	// Return the merged snapshot in the same statement. Record changes to
	// switches without persisting sender addresses, private lists or ciphertext in the log.
	const stmt = `WITH previous AS (
 SELECT id,registration FROM partner_sites WHERE owner_id=$1 FOR UPDATE
 ), changed AS (
 UPDATE partner_sites s SET registration=p.registration || $2::jsonb,updated_at=now()
 FROM previous p WHERE p.id=s.id AND p.registration IS DISTINCT FROM (p.registration || $2::jsonb)
 RETURNING s.id,p.registration AS old,s.registration AS fresh
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,before_data,after_data,client_ip)
 SELECT id,$1,'registration',(SELECT jsonb_object_agg(key,value) FROM jsonb_each_text(old) WHERE value IN ('true','false') AND key = ANY($3::text[])),
    (SELECT jsonb_object_agg(key,value) FROM jsonb_each_text(fresh) WHERE value IN ('true','false') AND key = ANY($3::text[])),NULLIF($4,'')::inet FROM changed
 ) SELECT registration || $2::jsonb FROM previous`
	var saved []byte
	err = scanSingleRow(ctx, r.client, stmt, []any{ownerID, string(raw), "{registration_enabled,email_verify_enabled,password_reset_enabled,invitation_code_enabled,registration_email_domain_quota_enabled,registration_overseas_verify_enabled,registration_overseas_email_verify_enabled,registration_repeat_ip_verify_enabled,turnstile_enabled,tencent_captcha_enabled,aliyun_captcha_enabled}", service.PartnerClientIP(ctx)}, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(saved, &settings)
}
