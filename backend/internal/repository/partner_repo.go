package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

type partnerRepository struct {
	client             *ent.Client
	defaultConcurrency int
}

func NewPartnerRepository(client *ent.Client, cfg *config.Config) service.PartnerRepository {
	return &partnerRepository{client: client, defaultConcurrency: cfg.Default.UserConcurrency}
}

func (r *partnerRepository) InTransaction(ctx context.Context, fn func(context.Context) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(ent.NewTxContext(ctx, tx)); err != nil {
		return err
	}
	return tx.Commit()
}

// The two blacklists deliberately do not appear here. Snapshot only the choices,
// never the owner's contact information, payment or provider credentials.
func (r *partnerRepository) OwnerSnapshot(ctx context.Context, ownerID int64, lock bool) (*service.PartnerSnapshot, error) {
	keys := []string{service.SettingKeyPartnerPolicy}
	suffix := ""
	if lock {
		keys = append(keys, service.SettingKeyRegistrationEnabled, service.SettingKeyEmailVerifyEnabled, service.SettingKeyPasswordResetEnabled,
			service.SettingKeyRegistrationEmailSuffixWhitelist, service.SettingKeyRegistrationEmailDomainQuotaEnabled,
			service.SettingKeyRegistrationOverseasVerifyEnabled, service.SettingKeyRegistrationOverseasEmailVerifyEnabled,
			service.SettingKeyRegistrationRepeatIPVerifyEnabled, service.SettingKeyInvitationCodeEnabled,
			service.SettingKeyAuthSourceDefaultEmailGrantOnSignup, service.SettingKeyAuthSourceDefaultEmailConcurrency,
			service.SettingKeyCaptchaScenePolicy, service.SettingKeyTotpEnabled, service.SettingKeyDefaultConcurrency, service.SettingKeyDefaultUserRPMLimit)
		suffix = " FOR UPDATE OF u"
	}
	filter, err := json.Marshal(keys)
	if err != nil {
		return nil, err
	}
	const query = `SELECT u.created_at,now(),coalesce(u.username,''),u.email,
 COALESCE((SELECT jsonb_object_agg(key,value) FROM settings WHERE key IN (SELECT jsonb_array_elements_text($2::jsonb))), '{}'::jsonb),
 COALESCE((to_jsonb(s)-'registration'-'owner_id'-'brand'-'assistant_groups') || jsonb_build_object('wallet_balance',COALESCE((SELECT balance FROM partner_wallets WHERE site_id=s.id),0),'site_brand',s.brand,'host',COALESCE(d.hostname,'')),'null'::jsonb)
 FROM users u LEFT JOIN partner_sites s ON s.owner_id=u.id
 LEFT JOIN partner_domains d ON d.site_id=s.id AND d.platform AND d.active
 WHERE u.id=$1 AND u.partner_site_id IS NULL AND u.deleted_at IS NULL AND u.status='active'
 AND (u.enterprise_id IS NULL OR (u.enterprise_id=u.id AND u.enterprise_role='owner'))`
	var result service.PartnerSnapshot
	var settings, site []byte
	err = scanSingleRow(ctx, clientFromContext(ctx, r.client), query+suffix, []any{ownerID, string(filter)}, &result.RegisteredAt, &result.AsOf, &result.UserName, &result.Mailbox, &settings, &site)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrUserNotFound
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(settings, &result.Settings); err != nil {
		return nil, err
	}
	if lock {
		if n, err := strconv.Atoi(result.Settings[service.SettingKeyDefaultConcurrency]); err != nil || n < 1 {
			result.Settings[service.SettingKeyDefaultConcurrency] = strconv.Itoa(r.defaultConcurrency)
		}
	}
	if err = json.Unmarshal(site, &result.Site); err != nil {
		return nil, err
	}
	return &result, nil
}

func readPartnerSite(ctx context.Context, client *ent.Client, q string, args ...any) (*service.PartnerSite, error) {
	var raw []byte
	if err := scanSingleRow(ctx, client, q, args, &raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, service.ErrPartnerSiteNotFound
		}
		return nil, err
	}
	var site service.PartnerSite
	if err := json.Unmarshal(raw, &site); err != nil {
		return nil, err
	}
	return &site, nil
}

func (r *partnerRepository) CreateSite(ctx context.Context, ownerID int64, reason string, defaults map[string]string, allocation ...service.PartnerAllocation) (*service.PartnerSite, error) {
	var a service.PartnerAllocation
	if len(allocation) > 0 {
		a = allocation[0]
	}
	reserved, err := json.Marshal(a.Reserved)
	if err != nil {
		return nil, err
	}
	metadata, err := json.Marshal(defaults)
	if err != nil {
		return nil, err
	}
	// The owner lock serializes the normal case. A concurrent transaction may
	// already have taken its snapshot before the lock was released. Only the
	// transaction that inserts the site writes its address and opening event.
	const query = `WITH candidate AS (
 SELECT nextval(pg_get_serial_sequence('partner_sites','id')) AS id
 ), site AS (
 INSERT INTO partner_sites(id,owner_id,opened_by,registration,published)
 SELECT id,$1,$2,$3::jsonb,CASE WHEN $6<>'' THEN '{}'::jsonb END FROM candidate
 ON CONFLICT(owner_id) DO UPDATE SET owner_id=EXCLUDED.owner_id
 RETURNING *
 ), account AS (
 INSERT INTO partner_wallets(site_id) SELECT id FROM site JOIN candidate USING(id)
 ), address AS (
 SELECT CASE WHEN $6='' THEN partner_allocate_host(site.id,'partner-'||site.id,'localhost',ARRAY[]::text[])
 ELSE partner_allocate_host(site.id,$5,$6,ARRAY(SELECT jsonb_array_elements_text(NULLIF($7::jsonb,'null'::jsonb)))) END AS hostname
 FROM site JOIN candidate USING(id)
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,after_data,client_ip)
 SELECT site.id,$1,'create',jsonb_build_object('opened_by',site.opened_by),NULLIF($4,'')::inet FROM site JOIN candidate USING(id)
 )
 SELECT (to_jsonb(site)-'owner_id'-'registration'-'brand'-'assistant_groups') ||
 jsonb_build_object('host',COALESCE((SELECT hostname FROM address),(SELECT hostname FROM partner_domains WHERE site_id=site.id AND platform)),'site_brand',site.brand)
 FROM site`
	return readPartnerSite(ctx, clientFromContext(ctx, r.client), query, ownerID, reason, string(metadata), service.PartnerClientIP(ctx), a.Prefix, a.Suffix, string(reserved))
}

func (r *partnerRepository) UpdateBrand(ctx context.Context, ownerID int64, name, logo string, brand *service.SiteBrand, online *bool, requested *service.SiteAddresses) (*service.PartnerSite, error) {
	pending, err := json.Marshal(requested)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(brand)
	if err != nil {
		return nil, err
	}
	const query = `WITH previous AS (
 SELECT id,name,logo,brand,online_payment,requested_addresses FROM partner_sites WHERE owner_id=$1 FOR UPDATE
 ), site AS (
 UPDATE partner_sites s SET name=$2,logo=$3,brand=$4::jsonb, online_payment=COALESCE($7::boolean,s.online_payment), domain_proof=CASE WHEN NULLIF($6::jsonb,'null'::jsonb) IS NOT NULL AND $6::jsonb IS DISTINCT FROM p.requested_addresses THEN gen_random_uuid() ELSE s.domain_proof END, requested_addresses=COALESCE(NULLIF($6::jsonb,'null'::jsonb),s.requested_addresses), updated_at=now()
 FROM previous p WHERE s.id=p.id
 RETURNING s.*,jsonb_build_object('name',p.name,'logo',p.logo,'brand',p.brand,'online_payment',p.online_payment,'addresses',p.requested_addresses) AS old
 ), drafts AS (
 DELETE FROM partner_domains d USING previous p WHERE d.site_id=p.id AND NOT d.platform AND NOT d.active
   AND NULLIF($6::jsonb,'null'::jsonb) IS NOT NULL AND $6::jsonb IS DISTINCT FROM p.requested_addresses
 ), event AS (
 INSERT INTO partner_events(site_id,actor_id,action,before_data,after_data,client_ip)
 SELECT id,$1,'brand',old,jsonb_build_object('name',name,'logo',logo,'brand',brand,'online_payment',online_payment,'addresses',requested_addresses),NULLIF($5,'')::inet FROM site
 WHERE old IS DISTINCT FROM jsonb_build_object('name',name,'logo',logo,'brand',brand,'online_payment',online_payment,'addresses',requested_addresses)
 )
 SELECT (to_jsonb(site)-'owner_id'-'registration'-'brand'-'assistant_groups'-'old') ||
 jsonb_build_object('host',COALESCE(d.hostname,''),'site_brand',site.brand)
 FROM site LEFT JOIN partner_domains d ON d.site_id=site.id AND d.platform AND d.active`
	return readPartnerSite(ctx, r.client, query, ownerID, name, logo, string(data), service.PartnerClientIP(ctx), string(pending), online)
}

// Reuse the policy snapshot already joined by the caller. Before domain
// registration all sites can use the local preview. In a registered directory
// removing the final binding pauses customer business independently of state.
const partnerHasAddress = `(
 s.published IS NOT NULL OR COALESCE(jsonb_array_length(NULLIF(value::jsonb->'verified_sites','null'::jsonb)),0)=0
 OR value::jsonb->'verified_sites' @> jsonb_build_array(jsonb_build_object('site_id',s.id::text)))`

func (r *partnerRepository) FindSiteByHost(ctx context.Context, host string) (*service.PartnerHost, error) {
	const query = `SELECT s.id,s.owner_id,u.email, s.name,s.logo,d.hostname,s.brand,s.registration,s.assistant_groups,
    s.online_payment,s.published,d.platform,
        s.state='active' AND d.active AND u.status='active' AND u.partner_site_id IS NULL AND u.deleted_at IS NULL,
        COALESCE((SELECT id FROM partner_events WHERE site_id=s.id AND action='groups' ORDER BY id DESC LIMIT 1),0),
        COALESCE((SELECT value FROM settings WHERE key=$2),'')
        FROM partner_domains d
        JOIN partner_sites s ON s.id=d.site_id
        JOIN users u ON u.id=s.owner_id
        WHERE d.hostname=COALESCE(
           CASE WHEN $3::bigint>0 THEN (SELECT hostname FROM partner_domains WHERE site_id=$3 AND platform AND active) END, $1)
           AND d.active`
	var internalID int64
	if strings.HasPrefix(host, "site:") {
		internalID, _ = strconv.ParseInt(strings.TrimPrefix(host, "site:"), 10, 64)
	}
	var site service.PartnerHost
	var brand, registration, assistant, published []byte
	var policy string
	var allowed, platform bool
	err := scanSingleRow(ctx, r.client, query, []any{host, service.SettingKeyPartnerPolicy, internalID}, &site.ID, &site.OwnerID, &site.OwnerEmail, &site.Name, &site.Logo, &site.Host, &brand, &registration, &assistant, &site.OnlinePayment, &published, &platform, &allowed, &site.PriceRevision, &policy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrPartnerSiteNotFound
	}
	if err != nil {
		return nil, err
	}
	policyValue := service.ParsePartnerPolicy(policy)
	if err = json.Unmarshal(assistant, &site.AssistantGroups); err != nil {
		return nil, err
	}
	if len(published) > 0 {
		if strings.HasSuffix(site.Host, ".localhost") && internalID == 0 {
			return nil, service.ErrPartnerSiteNotFound
		}

		var aliases service.SiteAddresses
		if err = json.Unmarshal(published, &aliases); err != nil {
			return nil, err
		}
		site.Managed = true
		if internalID != 0 {
			site.Host = ""
		}
		if internalID != 0 && len(aliases.Web) > 0 {
			site.Host = strings.TrimPrefix(aliases.Web[0], "https://")
		}
		// A custom API-only name must never gain page access.
		site.ToolProfile = service.PartnerProfile(site.ID, "", aliases)
		if platform && internalID == 0 {
			site.ToolProfile = service.PartnerProfile(site.ID, site.Host, aliases)
			site.Temporary = true
		}
	} else {
		for _, d := range policyValue.VerifiedSites {
			if d.SiteID == strconv.FormatInt(site.ID, 10) && (len(d.Web) > 0 || len(d.API) > 0) {
				site.ToolProfile = &service.ToolSite{SiteID: d.SiteID, WebOrigins: d.Web, APIOrigins: d.API}
				if len(d.Web) > 0 {
					site.ToolProfile.WebOrigin = d.Web[0]
				}
				if len(d.API) == 0 {
					site.ToolProfile.APIOrigins = []string{d.Web[0]}
				}
				site.ToolProfile.APIOrigin = site.ToolProfile.APIOrigins[0]
				break
			}
		}
	}
	site.GroupOffers = policyValue.GroupOffers
	site.Enabled = allowed && policyValue.Enabled && (len(policyValue.VerifiedSites) == 0 || site.ToolProfile != nil)
	site.OnlinePayment = site.OnlinePayment && policyValue.CollectionEnabled
	site.CollectionRate = policyValue.CollectionRate
	site.HelperScript = policyValue.Tools.ScriptURL()
	if err = json.Unmarshal(registration, &site.Registration); err != nil {
		return nil, err
	}
	if err = json.Unmarshal(brand, &site.Brand); err != nil {
		return nil, err
	}
	site.Brand, err = service.NormalizeSiteBrand(site.Brand)
	if err != nil {
		return nil, err
	}
	return &site, nil
}
