package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Groups use the main administrator's shared rate. Personal discounts on the
// owner account belong to that account only. New listings have no override row.
const partnerOfferPredicate = "g.deleted_at IS NULL AND g.status='active' AND g.subscription_type='standard'"

const partnerDefaultVisible = "COALESCE(g.partner_available, NOT g.is_exclusive)"

const partnerOwnerOffers = partnerOfferPredicate + ` AND COALESCE(
    (SELECT (value::jsonb->'group_offers'->>g.id::text)::boolean FROM settings WHERE key=$2),
    ` + partnerDefaultVisible + ")"

// Missing policies are disabled, just like the workstation. The same
// predicate runs on the write, even if the owner's page was already open.
const partnerCanPrice = `s.state = 'active'
	AND EXISTS (SELECT 1 FROM settings WHERE key=$2 AND (value::jsonb->'enabled')='true'::jsonb)`

func (r *partnerRepository) PartnerGroupCatalog(ctx context.Context, ownerID int64) (*service.PartnerGroupCatalog, error) {
	const query = `
	SELECT s.assistant_groups,COALESCE(jsonb_agg(jsonb_build_object(
		'group_id',g.id,'group_name',g.name,'platform',g.platform,'allow_image_generation',g.allow_image_generation,
     'image_rate_independent',g.image_rate_independent,'image_rate_multiplier',COALESCE(g.image_rate_multiplier,g.rate_multiplier),'purchase',g.rate_multiplier::text,
		'display_name',COALESCE(NULLIF(p.display_name,''),g.name),
		'description',COALESCE(p.description,g.description,''),
		'position',COALESCE(p.position,g.sort_order),'enabled',COALESCE(p.enabled,true),
		'mode',COALESCE(p.mode,'percent'),'amount',COALESCE(p.amount,0.2)::text,
		'reference_rate',COALESCE(p.reference_rate,g.rate_multiplier)::text,
		'revision',COALESCE(p.revision,0)
	) ORDER BY COALESCE(p.position,g.sort_order),g.id) FILTER (WHERE g.id IS NOT NULL),'[]'::jsonb)
	FROM partner_sites s
	LEFT JOIN groups g ON ` + partnerOwnerOffers + `
	LEFT JOIN partner_group_prices p ON p.site_id=s.id AND p.group_id=g.id
	WHERE s.owner_id=$1 AND ` + partnerCanPrice + ` GROUP BY s.id`
	var data, choices []byte
	err := scanSingleRow(ctx, clientFromContext(ctx, r.client), query, []any{ownerID, service.SettingKeyPartnerPolicy}, &choices, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return nil, err
	}
	catalog := &service.PartnerGroupCatalog{}
	if err = json.Unmarshal(choices, &catalog.AssistantGroups); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &catalog.Groups); err != nil {
		return nil, err
	}
	return catalog, nil
}

// All rows must still match the confirmed reference price AND the site revision.
// A concurrent insert/update can race a read. Check the resulting count and
// rollback the entire owner transaction on any mismatch, including its event.
func (r *partnerRepository) StorePartnerGroups(ctx context.Context, ownerID int64, rows []service.PartnerGroupRow, assistant ...*service.AssistantGroupEdit) error {
	var change *service.AssistantGroupEdit
	if len(assistant) > 0 {
		change = assistant[0]
	}
	prefs, err := json.Marshal(change)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	const query = `WITH target AS MATERIALIZED (
		SELECT s.id,s.assistant_groups FROM partner_sites s WHERE s.owner_id=$1 AND
   ($5::jsonb='null'::jsonb OR s.assistant_groups=$5::jsonb->'previous') AND ` + partnerCanPrice + ` FOR UPDATE OF s
	), preferences AS (
     UPDATE partner_sites s SET assistant_groups=$5::jsonb->'next'
     FROM target t WHERE s.id=t.id AND $5::jsonb<>'null'::jsonb
     RETURNING s.id
    ), input AS (
		SELECT * FROM jsonb_to_recordset($3::jsonb) AS item(group_id bigint,display_name text,description text,
			position integer,enabled boolean,mode text,amount numeric,reference_rate numeric,purchase numeric,revision bigint)
	), allowed AS MATERIALIZED (
		SELECT t.id AS site_id,i.*,to_jsonb(old) AS previous FROM target t CROSS JOIN input i
		JOIN groups g ON g.id=i.group_id AND g.rate_multiplier=i.purchase
		LEFT JOIN partner_group_prices old ON old.site_id=t.id AND old.group_id=g.id
		WHERE ` + partnerOwnerOffers + ` AND COALESCE(old.revision,0)=i.revision-1
		ORDER BY g.id FOR SHARE OF g
	), changed AS (
		INSERT INTO partner_group_prices AS p
			(site_id,group_id,display_name,description,position,enabled,mode,amount,reference_rate,revision)
		SELECT site_id,group_id,display_name,description,position,enabled,mode,amount,reference_rate,revision
		FROM allowed ORDER BY group_id
		ON CONFLICT (site_id,group_id) DO UPDATE SET display_name=excluded.display_name,
			description=excluded.description,position=excluded.position,enabled=excluded.enabled,
			mode=excluded.mode,amount=excluded.amount,reference_rate=excluded.reference_rate,
			revision=excluded.revision
		WHERE p.revision=excluded.revision-1
		RETURNING *
	 ), audit AS (
     SELECT t.id AS site_id, COALESCE(jsonb_agg(a.previous ORDER BY c.group_id)
        FILTER (WHERE c.group_id IS NOT NULL),'[]'::jsonb) AS old_rows,
       COALESCE(jsonb_agg(to_jsonb(c) ORDER BY c.group_id)
        FILTER (WHERE c.group_id IS NOT NULL),'[]'::jsonb) AS new_rows
     FROM target t LEFT JOIN changed c ON c.site_id=t.id
     LEFT JOIN allowed a ON a.site_id=c.site_id AND a.group_id=c.group_id
     WHERE EXISTS (SELECT 1 FROM preferences) OR c.group_id IS NOT NULL GROUP BY t.id
    ), logged AS (
        INSERT INTO partner_events(site_id,actor_id,action,before_data,after_data,client_ip)
        SELECT site_id,$1,'groups',jsonb_build_object('assistant',$5::jsonb->'previous','groups',old_rows),
         jsonb_build_object('assistant',$5::jsonb->'next','groups',new_rows),NULLIF($4,'')::inet FROM audit RETURNING id
    )
    SELECT count(*),COALESCE((SELECT id FROM logged),0) FROM changed`
	var revision int64
	var count int
	err = scanSingleRow(ctx, clientFromContext(ctx, r.client), query, []any{ownerID, service.SettingKeyPartnerPolicy, string(raw), service.PartnerClientIP(ctx), string(prefs)}, &count, &revision)
	if err != nil {
		return err
	}
	if count != len(rows) || (count == 0 && change == nil) || revision == 0 {
		return service.InvalidPartnerSetting("groups")
	}
	// Both the domain and the open connection use the committed event ID.
	for i := range rows {
		rows[i].CatalogEvent = revision
	}
	return nil
}
