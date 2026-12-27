package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *partnerRepository) Bindings(ctx context.Context) ([]service.ManagedBinding, error) {
	const q = `SELECT COALESCE(jsonb_agg(jsonb_build_object('id',s.id,'backup',d.hostname,'published',s.published,
 'pending',ARRAY(SELECT item.hostname FROM partner_domains item WHERE item.site_id=s.id AND NOT item.active AND NOT item.platform AND item.verified_for=s.domain_proof))),'[]'::jsonb)
    FROM partner_sites s JOIN partner_domains d ON d.site_id=s.id AND d.platform AND d.active
    WHERE s.published IS NOT NULL`
	var b []byte
	if err := scanSingleRow(ctx, r.client, q, nil, &b); err != nil {
		return nil, err
	}
	var rows []service.ManagedBinding
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// Proof belongs to the current draft. Never let verification of a stale tab
// publish new values typed in another tab.
func (r *partnerRepository) PreparePartnerDomains(ctx context.Context, owner int64, origins service.SiteAddresses, proof string) (int64, error) {
	var id int64
	addresses, err := json.Marshal(origins)
	if err != nil {
		return 0, err
	}
	err = scanSingleRow(ctx, r.client, `SELECT id FROM partner_sites
       WHERE owner_id=$1 AND domain_proof::text=$2 AND published IS NOT NULL`, []any{owner, proof}, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, service.ErrPartnerDomainChanged
	}
	if err != nil {
		return 0, err
	}
	// Hold only verified names during certificate issuance. An existing
	// production route must keep serving throughout a failed reconfiguration.
	const claim = `WITH names AS (
        SELECT substr(value,9) AS host FROM jsonb_array_elements_text(COALESCE(NULLIF($2::jsonb->'web','null'::jsonb),'[]'::jsonb))
        UNION SELECT substr(value,9) FROM jsonb_array_elements_text(COALESCE(NULLIF($2::jsonb->'api','null'::jsonb),'[]'::jsonb))
    ), claimed AS (
        INSERT INTO partner_domains(hostname,site_id,active,verified_for)
        SELECT host,$1,false,$3::uuid FROM names ORDER BY host
        ON CONFLICT(hostname) DO UPDATE SET site_id=excluded.site_id, verified_for=excluded.verified_for, probe=CASE WHEN partner_domains.active OR (partner_domains.site_id=excluded.site_id AND partner_domains.verified_for=excluded.verified_for) THEN partner_domains.probe ELSE gen_random_uuid() END
          WHERE NOT partner_domains.platform AND (NOT partner_domains.active OR partner_domains.site_id=excluded.site_id)
        RETURNING hostname
    ) SELECT (SELECT count(*) FROM names)=(SELECT count(*) FROM claimed)`
	err = r.InTransaction(ctx, func(ctx context.Context) error {
		c := clientFromContext(ctx, r.client)
		var matches bool
		if e := scanSingleRow(ctx, c, `SELECT domain_proof::text=$2 FROM partner_sites WHERE id=$1 AND owner_id=$3 FOR UPDATE`, []any{id, proof, owner}, &matches); e != nil {
			return e
		}
		if !matches {
			return service.ErrPartnerDomainChanged
		}
		if e := scanSingleRow(ctx, c, claim, []any{id, string(addresses), proof}, &matches); e != nil {
			return e
		}
		if !matches {
			return service.ErrPartnerDomainTaken
		}
		return nil
	})
	return id, err
}

func (r *partnerRepository) PublishPartnerDomains(ctx context.Context, owner int64, origins service.SiteAddresses, proof string, replacing bool) error {
	data, err := json.Marshal(origins)
	if err != nil {
		return err
	}
	// Activation of every verified name and retirement of obsolete custom
	// aliases share one commit. Keep the platform address for diagnostics.
	const sqlPublish = `WITH prev AS (
     SELECT id,published,domain_proof FROM partner_sites WHERE owner_id=$1 AND domain_proof::text=$2 AND published IS NOT NULL
       AND (NOT $5::boolean OR published=$3::jsonb OR domain_replaced_at IS NULL
            OR domain_replaced_at <= clock_timestamp()-interval '1 hour') FOR UPDATE
    ), names AS (
     SELECT substr(value,9) AS host FROM jsonb_array_elements_text(COALESCE(NULLIF($3::jsonb->'web','null'::jsonb),'[]'::jsonb))
     UNION SELECT substr(value,9) FROM jsonb_array_elements_text(COALESCE(NULLIF($3::jsonb->'api','null'::jsonb),'[]'::jsonb))
    ), confirmed AS (
     UPDATE partner_domains d SET active=true FROM prev p,names WHERE d.hostname=names.host AND d.site_id=p.id AND NOT d.platform AND (d.active OR d.verified_for=p.domain_proof) RETURNING hostname
    ), revoked AS (
     DELETE FROM partner_domains d USING prev p WHERE d.site_id=p.id AND NOT d.platform
       AND NOT EXISTS(SELECT 1 FROM names WHERE host=d.hostname)
    ), site AS (
     UPDATE partner_sites s SET published=$3::jsonb,updated_at=now(),
       domain_replaced_at=CASE WHEN $5 AND p.published IS DISTINCT FROM $3::jsonb
                               THEN clock_timestamp() ELSE s.domain_replaced_at END FROM prev p WHERE s.id=p.id
     RETURNING s.id,p.published
    ), history AS (
      INSERT INTO partner_events(site_id,actor_id,action,before_data,after_data,client_ip)
      SELECT id,$1,'domains',published,$3::jsonb,NULLIF($4,'')::inet FROM site WHERE published IS DISTINCT FROM $3::jsonb
    ) SELECT EXISTS(SELECT 1 FROM site) AND (SELECT count(*) FROM confirmed)=(SELECT count(*) FROM names)`
	return r.InTransaction(ctx, func(ctx context.Context) error {
		var applied bool
		if err := scanSingleRow(ctx, clientFromContext(ctx, r.client), sqlPublish, []any{owner, proof, string(data), service.PartnerClientIP(ctx), replacing}, &applied); err != nil {
			return err
		}
		if !applied {
			return service.ErrPartnerDomainChanged
		}
		return nil
	})
}

func (r *partnerRepository) PartnerCertificate(ctx context.Context, host string) (string, error) {
	var allowed string
	const q = `SELECT d.probe::text FROM partner_domains d JOIN partner_sites s ON s.id=d.site_id
     WHERE d.hostname=$1 AND NOT d.platform AND (d.active OR d.verified_for=s.domain_proof)`
	err := scanSingleRow(ctx, r.client, q, []any{host}, &allowed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return allowed, err
}

// The owner row is already locked by the opening transaction. Older preview
// sites keep their original ID, customers, pricing, wallet and audit history.
func (r *partnerRepository) AllocatePreview(ctx context.Context, id int64, a service.PartnerAllocation) (string, error) {
	reserved, err := json.Marshal(a.Reserved)
	if err != nil {
		return "", err
	}
	const q = `WITH managed AS (
      UPDATE partner_sites SET published='{}'::jsonb WHERE id=$1 AND published IS NULL RETURNING id
    ), old AS (
      DELETE FROM partner_domains d USING managed s WHERE d.site_id=s.id AND d.platform AND d.hostname='partner-'||s.id||'.localhost'
      RETURNING d.site_id
    ) SELECT partner_allocate_host(site_id,$2,$3,ARRAY(SELECT jsonb_array_elements_text($4::jsonb))) FROM old`
	var host string
	if err = scanSingleRow(ctx, clientFromContext(ctx, r.client), q, []any{id, a.Prefix, a.Suffix, string(reserved)}, &host); errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrPartnerDomainChanged
	}
	return host, err
}
