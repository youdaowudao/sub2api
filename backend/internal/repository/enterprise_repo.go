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

func (r *userRepository) OpenEnterprise(ctx context.Context, id int64, name, password string) error {
	raw, err := r.enterpriseRow(ctx, `SELECT password_hash FROM users WHERE id=$1 AND status='active' AND deleted_at IS NULL AND enterprise_id IS NULL`, id)
	hash := string(raw)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrEnterpriseForbidden
	}
	if err != nil {
		return err
	}
	if hash == "" {
		return service.ErrEnterpriseNoPassword
	}
	if !(&service.User{PasswordHash: hash}).CheckPassword(password) {
		return service.ErrEnterprisePassword
	}
	return r.WithUserProfileIdentityTx(ctx, func(tx context.Context) error {
		if err := r.enterpriseWrite(tx, `INSERT INTO enterprises(owner_id,name) VALUES ($1,$2) ON CONFLICT DO NOTHING`, id, name); err != nil {
			// A simultaneous conversion may already have established this company.
			if errors.Is(err, service.ErrEnterpriseForbidden) {
				return nil
			}
			return err
		}
		return r.enterpriseWrite(tx, `UPDATE users SET enterprise_id=id,enterprise_role='owner',updated_at=now()
   WHERE id=$1 AND enterprise_id IS NULL AND password_hash=$2 AND status='active' AND deleted_at IS NULL`, id, hash)
	})
}

func (r *userRepository) RenameEnterprise(ctx context.Context, actor service.EnterpriseIdentity, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return service.ErrEnterpriseConfig
	}
	return r.enterpriseWrite(ctx, `UPDATE enterprises SET name=$2 WHERE owner_id=$1
 AND EXISTS (SELECT 1 FROM users WHERE id=$1 AND enterprise_id=$1 AND enterprise_role='owner' AND status='active' AND deleted_at IS NULL)`, actor.UserID, name)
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

const enterpriseRemaining = `e.concurrency_limit - COALESCE((
 SELECT sum(COALESCE(NULLIF(m.concurrency,0), e.member_concurrency))
 FROM users u JOIN enterprise_members m ON m.user_id=u.id
 WHERE u.enterprise_id=e.owner_id AND u.deleted_at IS NULL AND u.id<>e.owner_id
 ),0)`

const enterprisePerson = `jsonb_build_object('id',u.id,'email',u.email,'role',u.enterprise_role,
 'status',u.status,'total_limit',m.total_limit,'daily_limit',m.daily_limit,
 'monthly_reset',COALESCE(m.monthly_reset,true),'concurrency',COALESCE(m.concurrency,0),
 'effective',CASE WHEN u.id=e.owner_id THEN remaining ELSE COALESCE(NULLIF(m.concurrency,0),e.member_concurrency) END,
 'group_ids',m.group_ids,'group_names',CASE WHEN m.group_ids IS NOT NULL THEN (
 SELECT jsonb_agg(g.name ORDER BY g.sort_order,g.id) FROM groups g WHERE g.id=ANY(m.group_ids) AND g.deleted_at IS NULL
 ) END)`

func (r *userRepository) EnterpriseSummary(ctx context.Context, actor service.EnterpriseIdentity) (*service.EnterpriseSummary, error) {
	query := `WITH company AS (
 SELECT e.*, ` + enterpriseRemaining + ` AS remaining FROM enterprises e WHERE e.owner_id=$1
 )
 SELECT jsonb_build_object('name',e.name,'created_at',e.created_at,'member_default',e.member_concurrency,
   'self',` + enterprisePerson + `) ||
   CASE WHEN u.enterprise_role IN ('owner','admin') THEN
    jsonb_build_object('owner_email',owner.email,'balance',owner.balance,'frozen',owner.frozen_balance,
    'concurrency_limit',e.concurrency_limit,'remaining',e.remaining,'counts',(
     SELECT jsonb_object_agg(role,n) FROM (
      SELECT enterprise_role role, count(*) n FROM users WHERE enterprise_id=e.owner_id AND deleted_at IS NULL GROUP BY enterprise_role
     ) totals))
   ELSE jsonb_build_object('group_facts',(SELECT COALESCE(jsonb_agg(jsonb_build_object(
   'id',g.id,'name',g.name,'platform',g.platform,'exclusive',g.is_exclusive,'subscription',g.subscription_type,
   'restricted',owner.restrict_public_groups,'allowed',` + groupAllowed + `,'subscribed',` + groupSubscribed + `) ORDER BY g.sort_order,g.id),'[]'::jsonb)
   FROM groups g WHERE g.deleted_at IS NULL AND g.status='active' AND (m.group_ids IS NULL OR g.id=ANY(m.group_ids)))) END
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
 SELECT u.id, ` + enterprisePerson + ` AS person FROM company e JOIN users u ON u.enterprise_id=e.owner_id
 LEFT JOIN enterprise_members m ON m.user_id=u.id
 WHERE u.deleted_at IS NULL AND ($3='' OR strpos(lower(u.email),lower($3))>0)
 AND ($4='' OR u.enterprise_role=$4) AND ($5='' OR u.status=$5)
 AND ($6::bigint=0 OR m.group_ids IS NULL OR $6=ANY(m.group_ids))
 )
 SELECT jsonb_build_object('name',name,'member_default',member_concurrency,'remaining',remaining,
 'total',(SELECT count(*) FROM filtered),
 'items',COALESCE((SELECT jsonb_agg(person ORDER BY id) FROM (SELECT * FROM filtered ORDER BY id LIMIT $7 OFFSET $8) p),'[]'::jsonb))
 FROM company`
	var members service.EnterpriseMembers
	err := r.enterpriseRead(ctx, &members, query, actor.CompanyID, actor.UserID, page.Email, page.Role, page.Status, page.Group, page.Size, (page.Page-1)*page.Size)
	if err != nil {
		return nil, err
	}
	return &members, nil
}

const groupAllowed = `EXISTS(SELECT 1 FROM user_allowed_groups ug WHERE ug.user_id=owner.id AND ug.group_id=g.id)`
const groupSubscribed = `EXISTS(SELECT 1 FROM user_subscriptions s WHERE s.user_id=owner.id AND s.group_id=g.id AND s.deleted_at IS NULL AND s.status='active' AND s.expires_at>now())`

type enterpriseGroupFact struct {
	service.EnterpriseGroup
	Exclusive, Restricted, Allowed, Subscribed bool
	Subscription                               string
}

func visibleEnterpriseGroups(facts []enterpriseGroupFact) []service.EnterpriseGroup {
	groups := make([]service.EnterpriseGroup, 0, len(facts))
	var owner service.User
	subscriptions := map[int64]bool{}
	for _, fact := range facts {
		owner.RestrictPublicGroups = fact.Restricted
		if fact.Allowed {
			owner.AllowedGroups = append(owner.AllowedGroups, fact.ID)
		}
		if fact.Subscribed {
			subscriptions[fact.ID] = true
		}
		group := service.Group{ID: fact.ID, IsExclusive: fact.Exclusive, SubscriptionType: fact.Subscription}
		if service.CanUserBindGroupFromSnapshot(&owner, &group, subscriptions) {
			groups = append(groups, fact.EnterpriseGroup)
		}
	}
	return groups
}

// Fetch only the facts used by the same binding rule as the Key editor.
func (r *userRepository) EnterpriseGroups(ctx context.Context, actor service.EnterpriseIdentity, ids []int64) ([]service.EnterpriseGroup, error) {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := exec.QueryContext(ctx, `SELECT g.id,g.name,g.platform,g.is_exclusive,g.subscription_type,owner.restrict_public_groups,
 `+groupAllowed+`,`+groupSubscribed+`
 FROM users owner JOIN users actor ON actor.enterprise_id=owner.id AND actor.id=$2 AND actor.deleted_at IS NULL AND actor.status='active'
 LEFT JOIN enterprise_members m ON m.user_id=actor.id
 JOIN groups g ON g.deleted_at IS NULL AND g.status='active'
 WHERE owner.id=$1 AND owner.deleted_at IS NULL AND owner.enterprise_role='owner'
 AND ($3::bigint[] IS NULL OR g.id=ANY($3))
 AND (actor.enterprise_role IN ('owner','admin') OR m.group_ids IS NULL OR g.id=ANY(m.group_ids))
 ORDER BY g.sort_order,g.id`, actor.CompanyID, actor.UserID, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var facts []enterpriseGroupFact
	for rows.Next() {
		var fact enterpriseGroupFact
		if err := rows.Scan(&fact.ID, &fact.Name, &fact.Platform, &fact.Exclusive, &fact.Subscription, &fact.Restricted, &fact.Allowed, &fact.Subscribed); err != nil {
			return nil, err
		}
		facts = append(facts, fact)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return visibleEnterpriseGroups(facts), nil
}

func (r *userRepository) SaveEnterpriseMember(ctx context.Context, actor service.EnterpriseIdentity, id int64, settings service.EnterpriseSettings) error {
	return r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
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
    SELECT m.user_id, ` + enterpriseRemaining + ` + COALESCE(NULLIF(m.concurrency,0),e.member_concurrency) >= COALESCE(NULLIF($6::int,0),e.member_concurrency) AS fits
    FROM enterprises e JOIN users u ON u.enterprise_id=e.owner_id JOIN enterprise_members m ON m.user_id=u.id
    WHERE e.owner_id=$1 AND u.id=$3 AND u.deleted_at IS NULL
    AND EXISTS (SELECT 1 FROM users a WHERE a.id=$2 AND a.enterprise_id=e.owner_id AND a.status='active' AND a.deleted_at IS NULL
     AND (a.enterprise_role='owner' OR (a.enterprise_role='admin' AND u.enterprise_role='member')))
   ), saved AS (
    UPDATE enterprise_members m SET total_limit=$4,daily_limit=$5,concurrency=$6,
     monthly_reset=COALESCE($7,true),group_ids=CASE WHEN $8 THEN $9::bigint[] ELSE m.group_ids END
    FROM target t WHERE t.user_id=m.user_id AND t.fits RETURNING m.user_id
   ) SELECT CASE WHEN EXISTS(SELECT 1 FROM saved) THEN 'saved' WHEN EXISTS(SELECT 1 FROM target) THEN 'capacity' ELSE 'denied' END`
		state, err := r.enterpriseRow(tx, query, actor.CompanyID, actor.UserID, id, settings.Total, settings.Daily, settings.Concurrency, settings.Monthly, settings.Groups != nil, pq.Array(ids))
		if err != nil {
			return err
		}
		switch string(state) {
		case "saved":
			return nil
		case "capacity":
			return service.ErrEnterpriseCapacity
		default:
			return service.ErrEnterpriseForbidden
		}
	})
}

func (r *userRepository) ChangeEnterpriseRole(ctx context.Context, actor service.EnterpriseIdentity, id int64, role string) error {
	if actor.Role != service.EnterpriseOwner || actor.UserID != actor.CompanyID || id == actor.UserID || (role != service.EnterpriseAdmin && role != service.EnterpriseMember) {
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
