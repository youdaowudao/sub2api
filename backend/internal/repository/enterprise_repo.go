package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

var _ service.EnterpriseRepository = (*userRepository)(nil)

func (r *userRepository) enterpriseRow(ctx context.Context, query string, args ...any) ([]byte, error) {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, sql.ErrNoRows
	}
	var data []byte
	if err := rows.Scan(&data); err != nil {
		return nil, err
	}
	return data, nil
}

func (r *userRepository) enterpriseWrite(ctx context.Context, query string, args ...any) error {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return err
	}
	result, err := exec.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return service.ErrEnterpriseForbidden
	}
	return nil
}

// Reopening keeps the original company, including its name, settings and
// opening date. Only the intervening time spent as an individual is excluded.
func (r *userRepository) OpenEnterprise(ctx context.Context, id int64, name, password, shortName string) (service.EnterpriseOpening, error) {
	var opening service.EnterpriseOpening
	verified := service.VerifiedEnterpriseSwitch(ctx, id)
	var hash string
	var err error
	if verified != nil {
		hash = verified.PasswordHash
	} else {
		raw, err := r.enterpriseRow(ctx, `SELECT password_hash FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL AND enterprise_id IS NULL`, id)
		if errors.Is(err, sql.ErrNoRows) {
			return opening, service.ErrEnterpriseForbidden
		}
		if err != nil {
			return opening, err
		}
		hash = string(raw)
		if hash == "" {
			return opening, service.ErrEnterpriseNoPassword
		}
		if !(&service.User{PasswordHash: hash}).CheckPassword(password) {
			return opening, service.ErrEnterprisePassword
		}
	}
	err = r.WithUserProfileIdentityTx(ctx, func(tx context.Context) error {
		err := r.enterpriseRead(tx, &opening, `INSERT INTO enterprises(owner_id,name,concurrency_limit,member_concurrency,personal_notify_enabled,short_name)
 SELECT u.id,$2,COALESCE((SELECT value::int FROM settings WHERE key='enterprise_concurrency' AND value ~ '^[1-9][0-9]*$'),500),
 COALESCE((SELECT value::int FROM settings WHERE key='enterprise_member_concurrency' AND value ~ '^[1-9][0-9]*$'),50),
 u.balance_notify_enabled,NULLIF($3,'') FROM users u WHERE u.id=$1 AND u.enterprise_id IS NULL AND u.deleted_at IS NULL
 ON CONFLICT(owner_id) DO UPDATE SET
 personal_periods=enterprises.personal_periods-tstzmultirange(tstzrange(clock_timestamp(),NULL)),
 personal_notify_enabled=EXCLUDED.personal_notify_enabled
 WHERE upper_inf(enterprises.personal_periods)
 RETURNING jsonb_build_object('name',name,'short_name',short_name,'login_required',login_required,'balance_notify_enabled',company_notify_enabled)`, id, name, strings.TrimSpace(shortName))
		if err != nil {
			return err
		}
		if verified != nil && opening.LoginRequired != verified.EnterpriseLoginRequired {
			return service.ErrEnterpriseVerificationExpired
		}
		// A personal login must not bypass an existing company login policy.
		return r.enterpriseWrite(tx, `UPDATE users SET enterprise_id=id,enterprise_role='owner',balance_notify_enabled=$4,
 token_version=token_version+CASE WHEN $3 THEN 1 ELSE 0 END,updated_at=now()
 WHERE id=$1 AND enterprise_id IS NULL AND password_hash=$2 AND status='active' AND deleted_at IS NULL
 AND ($5::bigint IS NULL OR (token_version=$5 AND totp_enabled=$6))`, id, hash, opening.LoginRequired, opening.NotifyEnabled,
			switchVersion(verified), verified != nil && verified.TotpEnabled)
	})
	return opening, err
}

func switchVersion(user *service.User) any {
	if user == nil {
		return nil
	}
	return user.TokenVersion
}

func (r *userRepository) RestorePersonal(ctx context.Context, id int64) (bool, error) {
	var notify bool
	verified := service.VerifiedEnterpriseSwitch(ctx, id)
	var hash, policy, totp, version any
	if verified != nil {
		hash, policy, totp, version = verified.PasswordHash, verified.EnterpriseLoginRequired, verified.TotpEnabled, verified.TokenVersion
	}
	err := r.withEnterpriseLock(ctx, id, func(tx context.Context) error {
		// Recheck after taking the company lock. Registration, invoice submission
		// and bank registration all take a conflicting lock on this same row.
		var state struct {
			Restricted bool   `json:"restricted"`
			Members    bool   `json:"members"`
			Pending    string `json:"pending"`
			Notify     bool   `json:"notify"`
		}
		err := r.enterpriseRead(tx, &state, `SELECT jsonb_build_object(
 'restricted',e.company_disabled OR e.owner_api_disabled,
 'members',EXISTS(SELECT 1 FROM users m WHERE m.enterprise_id=e.owner_id AND m.id<>e.owner_id AND m.deleted_at IS NULL),
 'pending',CASE WHEN EXISTS(SELECT 1 FROM payment_orders o WHERE o.user_id=e.owner_id
   AND o.payment_type='enterprise_bank' AND o.status IN ('PAID','RECHARGING','FAILED')) THEN 'bank'
   ELSE (SELECT i.source FROM enterprise_invoices i WHERE i.company_id=e.owner_id AND i.status='pending'
            ORDER BY (i.source='bank') DESC LIMIT 1) END,
 'notify',COALESCE(e.personal_notify_enabled,u.balance_notify_enabled))
 FROM enterprises e JOIN users u ON u.id=e.owner_id
 WHERE e.owner_id=$1 AND u.enterprise_id=u.id AND u.enterprise_role='owner'
 AND u.status='active' AND u.deleted_at IS NULL AND NOT upper_inf(e.personal_periods)
 AND ($2::text IS NULL OR (u.password_hash=$2 AND e.login_required=$3 AND u.totp_enabled=$4 AND u.token_version=$5))
 FOR UPDATE OF u`, id, hash, policy, totp, version)
		if errors.Is(err, service.ErrEnterpriseForbidden) && verified != nil {
			return service.ErrEnterpriseVerificationExpired
		}
		if err != nil {
			return err
		}
		switch {
		case state.Restricted:
			return service.ErrEnterpriseRestricted
		case state.Members:
			return service.ErrEnterpriseHasMembers
		case state.Pending == "bank":
			return service.ErrEnterprisePendingBank
		case state.Pending != "":
			return service.ErrEnterprisePendingInvoice
		}
		notify = state.Notify
		if err := r.enterpriseWrite(tx, `UPDATE enterprises e SET personal_periods=
 e.personal_periods+tstzmultirange(tstzrange(clock_timestamp(),NULL)),company_notify_enabled=u.balance_notify_enabled
 FROM users u WHERE e.owner_id=$1 AND u.id=e.owner_id`, id); err != nil {
			return err
		}
		// Migration 285 only enqueues a change to a non-null enterprise ID.
		if err := r.enterpriseWrite(tx, `WITH switched AS (
 UPDATE users SET enterprise_id=NULL,enterprise_role=NULL,balance_notify_enabled=$2,updated_at=now()
 WHERE id=$1 AND enterprise_id=id AND enterprise_role='owner' RETURNING id
 ), invalidated AS (
 INSERT INTO auth_cache_invalidation_outbox(cache_key)
 SELECT encode(sha256(convert_to(k.key,'UTF8')),'hex') FROM switched s JOIN api_keys k ON k.user_id=s.id
 WHERE k.deleted_at IS NULL AND k.key<>''
 )
 SELECT id FROM switched`, id, notify); err != nil {
			return err
		}
		exec, err := r.userProfileIdentitySQL(tx)
		if err != nil {
			return err
		}
		_, err = exec.ExecContext(tx, `UPDATE enterprise_invitations SET revoked_at=clock_timestamp()
 WHERE enterprise_id=$1 AND revoked_at IS NULL AND expires_at>clock_timestamp() AND used<max_uses`, id)
		return err
	})
	return notify, err
}

func (r *userRepository) RenameEnterprise(ctx context.Context, actor service.EnterpriseIdentity, name string, shortName *string) error {
	if !actor.Manager() {
		return service.ErrEnterpriseForbidden
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return service.ErrEnterpriseConfig
	}
	// A name-only request from an older client retains the existing short name.
	var updated *string
	if shortName != nil {
		trimmed := strings.TrimSpace(*shortName)
		updated = &trimmed
	}
	return r.enterpriseWrite(ctx, `UPDATE enterprises SET name=$3,short_name=CASE WHEN $4::text IS NULL THEN short_name ELSE NULLIF($4,'') END
 WHERE owner_id=$1 AND EXISTS (`+enterpriseManagers+`)`, actor.CompanyID, actor.UserID, name, updated)
}

// Lock just the company. At READ COMMITTED the next statement must re-read
// roles and remaining allocations after a competing transaction has committed.
func (r *userRepository) LockEnterprise(ctx context.Context, company int64) error {
	_, err := r.enterpriseRow(ctx, `SELECT owner_id::text FROM enterprises WHERE owner_id=$1 FOR UPDATE`, company)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrEnterpriseInvitation
	}
	return err
}

func (r *userRepository) withEnterpriseLock(ctx context.Context, company int64, fn func(context.Context) error) error {
	return r.WithUserProfileIdentityTx(ctx, func(tx context.Context) error {
		if err := r.LockEnterprise(tx, company); err != nil {
			return err
		}
		return fn(tx)
	})
}

const enterpriseManagers = `SELECT 1 FROM users a WHERE a.id=$2 AND a.enterprise_id=$1
 AND a.enterprise_role IN ('owner','admin') AND a.status='active' AND a.deleted_at IS NULL`

// The target is an invited account. Only the owner can manage other administrators.
const enterpriseManagesMember = enterpriseManagers + ` AND u.enterprise_role IN ('admin','member')
 AND (a.enterprise_role='owner' OR u.enterprise_role='member')`

const enterpriseAllocated = `COALESCE((
 SELECT sum(COALESCE(NULLIF(m.concurrency,0), e.member_concurrency))
 FROM users u JOIN enterprise_members m ON m.user_id=u.id
 WHERE u.enterprise_id=e.owner_id AND u.deleted_at IS NULL AND u.id<>e.owner_id
 ),0)`

const enterpriseRemaining = `e.concurrency_limit - ` + enterpriseAllocated

// Read the site limits in the existing members and enrollment queries. The
// effective values are copied at enrollment, never looked up on a model call.
const siteMemberAmount = ` AND value ~ '^[0-9]{1,12}([.][0-9]{1,8})?$')`
const siteMemberDaily = `COALESCE((SELECT value::numeric FROM settings WHERE key='` + service.SettingKeyEnterpriseMemberDailyLimit + `'` + siteMemberAmount + `,100)`
const siteMemberTotal = `COALESCE((SELECT value::numeric FROM settings WHERE key='` + service.SettingKeyEnterpriseMemberTotalLimit + `'` + siteMemberAmount + `,3000)`

const enterprisePerson = `jsonb_build_object('id',u.id,'email',u.email,'role',u.enterprise_role,
 'suspended_by_company',COALESCE(m.suspended_by_company,false),
 'site_disabled',u.status='disabled' AND (m.site_disabled OR NOT COALESCE(m.suspended_by_company,false)),
 'status',u.status,'total_limit',m.total_limit,'daily_limit',m.daily_limit,
 'daily_used',` + enterpriseDailyUsed + `,'total_used',` + enterpriseTotalUsed + `,'held',COALESCE(m.held,0),
 'monthly_reset',COALESCE(m.monthly_reset,true),'concurrency',COALESCE(m.concurrency,0),
 'effective',CASE WHEN u.id=e.owner_id THEN remaining ELSE COALESCE(NULLIF(m.concurrency,0),e.member_concurrency) END,
 'group_ids',m.group_ids,'group_names',CASE WHEN m.group_ids IS NOT NULL THEN (
 SELECT jsonb_agg(g.name ORDER BY g.sort_order,g.id) FROM groups g WHERE g.id=ANY(m.group_ids) AND g.deleted_at IS NULL
 ) END)`

func (r *userRepository) EnterpriseSummary(ctx context.Context, actor service.EnterpriseIdentity) (*service.EnterpriseSummary, error) {
	query := `WITH company AS (
 SELECT e.*, ` + enterpriseRemaining + ` AS remaining FROM enterprises e WHERE e.owner_id=$1
 )
 SELECT jsonb_build_object('name',e.name,'short_name',e.short_name,'created_at',e.created_at,'member_default',e.member_concurrency,
   'company_disabled',e.company_disabled,'owner_api_disabled',u.id=e.owner_id AND e.owner_api_disabled,
   'login_required',e.login_required,
   'self',` + enterprisePerson + `) ||
   CASE WHEN u.enterprise_role IN ('owner','admin') THEN
    jsonb_build_object('owner_email',owner.email,'balance',owner.balance,'frozen',owner.frozen_balance,
    'allocated',COALESCE((SELECT sum(GREATEST(m.total_limit-(` + enterpriseTotalUsed + `)-m.held,0))
     FROM enterprise_members m JOIN users member ON member.id=m.user_id
     WHERE member.enterprise_id=e.owner_id AND member.deleted_at IS NULL AND m.total_limit IS NOT NULL),0),
    'without_limit',(SELECT count(*) FROM enterprise_members m JOIN users member ON member.id=m.user_id
     WHERE member.enterprise_id=e.owner_id AND member.deleted_at IS NULL AND m.total_limit IS NULL),
    'concurrency_limit',e.concurrency_limit,'remaining',e.remaining,'counts',(
     SELECT jsonb_object_agg(role,n) FROM (
      SELECT enterprise_role role, count(*) n FROM users WHERE enterprise_id=e.owner_id AND deleted_at IS NULL GROUP BY enterprise_role
     ) totals))
   ELSE jsonb_build_object('group_facts',(SELECT COALESCE(jsonb_agg(jsonb_build_object(
   'id',g.id,'name',g.name,'platform',g.platform,'exclusive',g.is_exclusive,
   'restricted',owner.restrict_public_groups,'allowed',` + groupAllowed + `) ORDER BY g.sort_order,g.id),'[]'::jsonb)
   FROM groups g WHERE g.deleted_at IS NULL AND g.status='active' AND g.subscription_type<>'subscription'
   AND (m.group_ids IS NULL OR g.id=ANY(m.group_ids)))) END
 FROM company e JOIN users u ON u.enterprise_id=e.owner_id AND u.id=$2
 JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL
 LEFT JOIN enterprise_members m ON m.user_id=u.id
 WHERE u.deleted_at IS NULL AND u.status='active'`
	var result struct {
		service.EnterpriseSummary
		Facts []enterpriseGroupFact `json:"group_facts"`
	}
	if err := r.enterpriseRead(ctx, &result, query, actor.CompanyID, actor.UserID); err != nil {
		return nil, err
	}
	if result.Self.Role == service.EnterpriseMember {
		result.Groups = visibleEnterpriseGroups(result.Facts)
	}
	return &result.EnterpriseSummary, nil
}

func (r *userRepository) enterpriseRead(ctx context.Context, dst any, query string, args ...any) error {
	data, err := r.enterpriseRow(ctx, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrEnterpriseForbidden
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (r *userRepository) EnterpriseMembers(ctx context.Context, actor service.EnterpriseIdentity, page service.EnterprisePage) (*service.EnterpriseMembers, error) {
	query := `WITH company AS (
 SELECT e.*,` + enterpriseRemaining + ` AS remaining FROM enterprises e WHERE owner_id=$1 AND EXISTS (` + enterpriseManagers + `)
 ), filtered AS (
 SELECT u.id, CASE u.enterprise_role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END AS rank,
 ` + enterprisePerson + ` AS person FROM company e JOIN users u ON u.enterprise_id=e.owner_id
 LEFT JOIN enterprise_members m ON m.user_id=u.id
 WHERE u.deleted_at IS NULL AND ($3='' OR strpos(lower(u.email),lower($3))>0)
 AND ($4='' OR u.enterprise_role=$4) AND ($5='' OR u.status=$5)
 AND ($6::bigint=0 OR m.group_ids IS NULL OR $6=ANY(m.group_ids))
 )
 SELECT jsonb_build_object('name',name,'member_default',member_concurrency,'remaining',remaining,
 'concurrency_limit',concurrency_limit,'site_daily_limit',` + siteMemberDaily + `,'site_total_limit',` + siteMemberTotal + `,
 'member_defaults',jsonb_build_object('daily_limit',member_daily_limit,'total_limit',member_total_limit,
    'monthly_reset',member_monthly_reset,'concurrency',new_member_concurrency,'group_ids',member_group_ids),
 'company_disabled',company_disabled,'owner_api_disabled',owner_id=$2 AND owner_api_disabled,
 'total',(SELECT count(*) FROM filtered),
 'items',COALESCE((SELECT jsonb_agg(person ORDER BY rank,id) FROM (SELECT * FROM filtered ORDER BY rank,id LIMIT $7 OFFSET $8) p),'[]'::jsonb))
 FROM company`
	var members service.EnterpriseMembers
	err := r.enterpriseRead(ctx, &members, query, actor.CompanyID, actor.UserID, page.Email, page.Role, page.Status, page.Group, page.Size, (page.Page-1)*page.Size)
	if err != nil {
		return nil, err
	}
	return &members, nil
}

const groupAllowed = `EXISTS(SELECT 1 FROM user_allowed_groups ug WHERE ug.user_id=owner.id AND ug.group_id=g.id)`

func (r *userRepository) SaveEnterpriseMemberDefaults(ctx context.Context, actor service.EnterpriseIdentity, defaults service.EnterpriseMemberDefaults) error {
	if !actor.Manager() {
		return service.ErrEnterpriseForbidden
	}
	if !defaults.Valid() {
		return service.ErrEnterpriseConfig
	}
	// The update locks the same company row as enrollment. Validate every
	// explicitly selected group against the owner's current access in this write.
	const query = `WITH saved AS (
 UPDATE enterprises e SET member_daily_limit=$3,member_total_limit=$4,member_monthly_reset=$5,
   new_member_concurrency=$6,member_group_ids=$7
 WHERE e.owner_id=$1 AND NOT upper_inf(e.personal_periods) AND EXISTS (` + enterpriseManagers + `)
   AND $6<=e.concurrency_limit
   AND NOT EXISTS (
     SELECT 1 FROM unnest($7::bigint[]) AS requested(id)
     WHERE NOT EXISTS (
       SELECT 1 FROM groups g JOIN users owner ON owner.id=e.owner_id
       WHERE g.id=requested.id AND g.deleted_at IS NULL AND g.status='active' AND g.subscription_type<>'subscription'
         AND ((NOT g.is_exclusive AND NOT owner.restrict_public_groups) OR ` + groupAllowed + `)))
 RETURNING owner_id
 ) SELECT CASE WHEN EXISTS(SELECT 1 FROM saved) THEN 'saved'
   WHEN NOT EXISTS(` + enterpriseManagers + `) THEN 'forbidden'
   WHEN $6>(SELECT concurrency_limit FROM enterprises WHERE owner_id=$1) THEN 'capacity'
   ELSE 'group' END`
	state, err := r.enterpriseRow(ctx, query, actor.CompanyID, actor.UserID, defaults.Daily, defaults.Total,
		defaults.Monthly, defaults.Concurrency, pq.Array(defaults.Groups))
	if err != nil {
		return err
	}
	switch string(state) {
	case "saved":
		return nil
	case "capacity":
		return service.ErrEnterpriseCapacity
	case "group":
		return service.ErrEnterpriseGroup
	default:
		return service.ErrEnterpriseForbidden
	}
}

type enterpriseGroupFact struct {
	service.EnterpriseGroup
	Exclusive, Restricted, Allowed bool
}

func visibleEnterpriseGroups(facts []enterpriseGroupFact) []service.EnterpriseGroup {
	groups := make([]service.EnterpriseGroup, 0, len(facts))
	var owner service.User
	for _, fact := range facts {
		owner.RestrictPublicGroups = fact.Restricted
		if fact.Allowed {
			owner.AllowedGroups = append(owner.AllowedGroups, fact.ID)
		}
		if owner.CanBindGroup(fact.ID, fact.Exclusive) {
			groups = append(groups, fact.EnterpriseGroup)
		}
	}
	return groups
}

func (r *userRepository) EnterpriseGroups(ctx context.Context, actor service.EnterpriseIdentity, ids []int64) ([]service.EnterpriseGroup, error) {
	return r.enterpriseGroups(ctx, actor, ids, false)
}

// A manager can assign company groups, but can only use and see prices for
// their own permitted groups. Resolve those prices in the same query.
func (r *userRepository) EnterpriseMemberGroups(ctx context.Context, memberID, companyID int64) ([]service.EnterpriseGroup, error) {
	return r.enterpriseGroups(ctx, service.EnterpriseIdentity{UserID: memberID, CompanyID: companyID}, nil, true)
}

func (r *userRepository) enterpriseGroups(ctx context.Context, actor service.EnterpriseIdentity, ids []int64, forMember bool) ([]service.EnterpriseGroup, error) {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return nil, err
	}
	price := "NULL::numeric"
	if forMember {
		price = `(SELECT rate_multiplier FROM user_group_rate_multipliers WHERE user_id=owner.id AND group_id=g.id)`
	}
	rows, err := exec.QueryContext(ctx, `SELECT g.id,g.name,g.platform,g.is_exclusive,owner.restrict_public_groups,
 `+groupAllowed+`,`+price+`
 FROM users owner JOIN users actor ON actor.enterprise_id=owner.id AND actor.id=$2 AND actor.deleted_at IS NULL AND actor.status='active'
 LEFT JOIN enterprise_members m ON m.user_id=actor.id
 JOIN groups g ON g.deleted_at IS NULL AND g.status='active' AND g.subscription_type<>'subscription'
 WHERE owner.id=$1 AND owner.deleted_at IS NULL AND owner.enterprise_role='owner'
 AND ($3::bigint[] IS NULL OR g.id=ANY($3))
 AND (NOT $4::boolean OR m.user_id IS NOT NULL)
 AND ((NOT $4::boolean AND actor.enterprise_role IN ('owner','admin')) OR m.group_ids IS NULL OR g.id=ANY(m.group_ids))
 ORDER BY g.sort_order,g.id`, actor.CompanyID, actor.UserID, pq.Array(ids), forMember)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var facts []enterpriseGroupFact
	for rows.Next() {
		var fact enterpriseGroupFact
		if err := rows.Scan(&fact.ID, &fact.Name, &fact.Platform, &fact.Exclusive, &fact.Restricted, &fact.Allowed, &fact.Rate); err != nil {
			return nil, err
		}
		facts = append(facts, fact)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return visibleEnterpriseGroups(facts), nil
}

func (r *userRepository) SaveEnterpriseMember(ctx context.Context, actor service.EnterpriseIdentity, id int64, settings service.EnterpriseSettings, beforeCommit func(context.Context, service.EnterpriseQuotaState) error) (*service.EnterpriseSpending, error) {
	if !actor.CanManageMember(id) {
		return nil, service.ErrEnterpriseForbidden
	}
	var spending *service.EnterpriseSpending
	err := r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		var ids []int64
		if settings.Groups != nil {
			ids = *settings.Groups
			if len(ids) > 0 {
				groups, err := r.EnterpriseGroups(tx, actor, ids)
				if err != nil {
					return err
				}
				if len(groups) != len(ids) {
					return service.ErrEnterpriseGroup
				}
			}
		}
		query := `WITH target AS (
    SELECT m.user_id, COALESCE(NULLIF($6::int,0),e.member_concurrency) - (` + enterpriseRemaining + ` + COALESCE(NULLIF(m.concurrency,0),e.member_concurrency)) AS shortage,
     (m.daily_limit IS DISTINCT FROM $5::numeric(20,8) OR m.total_limit IS DISTINCT FROM $4::numeric(20,8)
       OR ($4::numeric IS NOT NULL AND m.monthly_reset IS DISTINCT FROM COALESCE($7,true))) AS quota_changed
    FROM enterprises e JOIN users u ON u.enterprise_id=e.owner_id JOIN enterprise_members m ON m.user_id=u.id
    WHERE e.owner_id=$1 AND u.id=$3 AND u.deleted_at IS NULL
    AND EXISTS (` + enterpriseManagesMember + `)
   ), saved AS (
    UPDATE enterprise_members m SET total_limit=$4,daily_limit=$5,concurrency=$6,
     daily_used=CASE WHEN $5::numeric IS NULL OR m.daily_limit IS NULL THEN 0 ELSE ` + enterpriseDailyUsed + ` END,
     daily_start=statement_timestamp()::date,
     total_used=CASE WHEN NOT m.monthly_reset THEN m.total_used
       WHEN $4::numeric IS NULL OR m.total_limit IS NULL THEN 0 ELSE ` + enterpriseTotalUsed + ` END,
     total_start=date_trunc('month',statement_timestamp())::date,
     monthly_reset=CASE WHEN $4::numeric IS NULL THEN m.monthly_reset ELSE COALESCE($7,true) END,
     group_ids=CASE WHEN $8 THEN $9::bigint[] ELSE m.group_ids END
    FROM target t WHERE t.user_id=m.user_id AND t.shortage<=0
    RETURNING t.quota_changed, ` + enterpriseQuotaJSON + ` AS quota, ` + enterpriseSpendingJSON + ` AS spending
   ) SELECT jsonb_build_object('spending',(SELECT spending FROM saved),
    'quota',(SELECT quota FROM saved WHERE quota_changed),'shortage',(SELECT shortage FROM target))`
		var result struct {
			Quota    *service.EnterpriseQuotaState `json:"quota"`
			Spending *service.EnterpriseSpending   `json:"spending"`
			Shortage int64                         `json:"shortage"`
		}
		if err := r.enterpriseRead(tx, &result, query, actor.CompanyID, actor.UserID, id, settings.Total, settings.Daily, settings.Concurrency, settings.Monthly, settings.Groups != nil, pq.Array(ids)); err != nil {
			return err
		}
		spending = result.Spending
		if result.Quota != nil {
			return beforeCommit(tx, *result.Quota)
		}
		if spending != nil {
			return nil
		}
		if result.Shortage > 0 {
			return service.EnterpriseCapacityShortage(result.Shortage)
		}
		return service.ErrEnterpriseForbidden
	})
	return spending, err
}

func (r *userRepository) ChangeEnterpriseRole(ctx context.Context, actor service.EnterpriseIdentity, id int64, role string) error {
	if !actor.Owner() || !actor.CanManageMember(id) || (role != service.EnterpriseAdmin && role != service.EnterpriseMember) {
		return service.ErrEnterpriseForbidden
	}
	return r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		return r.enterpriseWrite(tx, `WITH changed AS (
    UPDATE users SET enterprise_role=$3,updated_at=now()
    WHERE id=$2 AND enterprise_id=$1 AND deleted_at IS NULL AND enterprise_role IN ('admin','member')
    AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND enterprise_id=$1 AND enterprise_role='owner' AND status='active' AND deleted_at IS NULL)
    RETURNING id
   ) UPDATE enterprise_members SET invite_version=invite_version+CASE WHEN $3='member' THEN 1 ELSE 0 END
    WHERE user_id IN (SELECT id FROM changed)`, actor.UserID, id, role)
	})
}
