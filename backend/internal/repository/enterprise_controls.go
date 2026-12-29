package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *userRepository) EnterpriseLoginRequired(ctx context.Context, company int64) (bool, error) {
	var required bool
	err := r.enterpriseRead(ctx, &required, `SELECT to_jsonb(login_required) FROM enterprises WHERE owner_id=$1`, company)
	return required, err
}

// A personal account can still have a company with a login policy from a
// previous opening. Read that policy together with the current credentials.
func (r *userRepository) EnterpriseSwitchAccount(ctx context.Context, id int64) (*service.User, error) {
	exec, err := r.userProfileIdentitySQL(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := exec.QueryContext(ctx, `SELECT u.email,u.password_hash,u.status,u.token_version,
 u.totp_enabled,u.totp_enabled_at,COALESCE(u.enterprise_id,0),COALESCE(u.enterprise_role,''),
 COALESCE(e.login_required,false)
 FROM users u LEFT JOIN enterprises e ON e.owner_id=u.id WHERE u.id=$1 AND u.deleted_at IS NULL`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrEnterpriseForbidden
	}
	user := &service.User{ID: id}
	err = rows.Scan(&user.Email, &user.PasswordHash, &user.Status, &user.TokenVersion, &user.TotpEnabled,
		&user.TotpEnabledAt, &user.EnterpriseID, &user.EnterpriseRole, &user.EnterpriseLoginRequired)
	return user, err
}

func (r *userRepository) SetEnterpriseLoginRequired(ctx context.Context, owner int64, required bool) error {
	return r.withEnterpriseLock(ctx, owner, func(tx context.Context) error {
		return r.enterpriseWrite(tx, `WITH policy AS (
			UPDATE enterprises e SET login_required=$2 WHERE owner_id=$1 AND login_required IS DISTINCT FROM $2
			AND EXISTS(SELECT 1 FROM users u WHERE u.id=e.owner_id AND u.enterprise_role='owner' AND u.status='active' AND u.deleted_at IS NULL)
			RETURNING owner_id
		) UPDATE users SET token_version=token_version+CASE WHEN $2 THEN 1 ELSE 0 END
		WHERE enterprise_id IN (SELECT owner_id FROM policy) AND deleted_at IS NULL`, owner, required)
	})
}

func (r *userRepository) EnterpriseControls(ctx context.Context, id int64) (*service.EnterpriseControls, error) {
	var controls service.EnterpriseControls
	err := r.enterpriseRead(ctx, &controls, `SELECT jsonb_build_object('name',e.name,
		'bank_credit_percent',COALESCE((SELECT NULLIF(value,'') FROM settings WHERE key=$2),'80')::numeric,
		'profiles',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',p.id,'revision',p.revision,
            'title',p.title,'tax_id',p.tax_id,'email',p.email) ORDER BY p.slot)
            FROM enterprise_invoice_profiles p WHERE p.company_id=e.owner_id),'[]'::jsonb),
        'company_disabled',e.company_disabled,'owner_api_disabled',e.owner_api_disabled,
		'concurrency_limit',e.concurrency_limit,'member_default',e.member_concurrency,
		'remaining',`+enterpriseRemaining+`)
		FROM enterprises e JOIN users u ON u.id=e.owner_id
		WHERE e.owner_id=$1 AND u.enterprise_role='owner' AND u.deleted_at IS NULL`, id, service.SettingKeyEnterpriseBankCreditPercent)
	return &controls, err
}

func (r *userRepository) SaveEnterpriseControls(ctx context.Context, id int64, change service.EnterpriseControlChange) error {
	if change.Limit != nil && *change.Limit <= 0 || change.MemberDefault != nil && *change.MemberDefault <= 0 {
		return service.ErrEnterpriseConfig
	}
	if change.Limit == nil && change.MemberDefault == nil && change.CompanyDisabled == nil && change.OwnerAPIDisabled == nil {
		return service.ErrEnterpriseConfig
	}
	return r.withEnterpriseLock(ctx, id, func(tx context.Context) error {
		// Use the proposed defaults for all members, including suspended members.
		// A status-only change does not need to sum allocations.
		const query = `WITH proposed AS (
			SELECT e.owner_id,COALESCE($2::int,e.concurrency_limit) AS concurrency_limit,
				COALESCE($3::int,e.member_concurrency) AS member_concurrency,
				COALESCE($4::boolean,e.company_disabled) AS company_disabled,
				COALESCE($5::boolean,e.owner_api_disabled) AS owner_api_disabled
			FROM enterprises e JOIN users u ON u.id=e.owner_id
			WHERE e.owner_id=$1 AND u.enterprise_role='owner' AND u.deleted_at IS NULL
		), checked AS (
			SELECT e.*,CASE WHEN $2::int IS NOT NULL OR $3::int IS NOT NULL THEN -(` + enterpriseRemaining + `) ELSE 0 END AS shortage
			FROM proposed e
		), saved AS (
			UPDATE enterprises e SET concurrency_limit=c.concurrency_limit,member_concurrency=c.member_concurrency,
				company_disabled=c.company_disabled,owner_api_disabled=c.owner_api_disabled
			FROM checked c WHERE e.owner_id=c.owner_id AND c.shortage<=0 RETURNING e.owner_id
		) SELECT to_jsonb(shortage) FROM checked`
		var shortage int64
		err := r.enterpriseRead(tx, &shortage, query, id, change.Limit, change.MemberDefault, change.CompanyDisabled, change.OwnerAPIDisabled)
		if err != nil {
			return err
		}
		if shortage > 0 {
			return service.EnterpriseCapacityShortage(shortage)
		}
		return nil
	})
}

func (r *userRepository) SetEnterpriseMemberSuspended(ctx context.Context, actor service.EnterpriseIdentity, id int64, suspend bool) error {
	if !actor.CanManageMember(id) {
		return service.ErrEnterpriseForbidden
	}
	return r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		// Lock the user before
		// reading the marker so a concurrent ban cannot be undone by a stale read.
		_, err := r.enterpriseRow(tx, `SELECT u.id::text FROM users u WHERE u.id=$3 AND u.enterprise_id=$1
			AND u.deleted_at IS NULL AND u.role<>'admin' AND EXISTS(`+enterpriseManagesMember+`)
			FOR UPDATE OF u`, actor.CompanyID, actor.UserID, id)
		if errors.Is(err, sql.ErrNoRows) {
			return service.ErrEnterpriseForbidden
		}
		if err != nil {
			return err
		}
		var siteDisabled bool
		err = r.enterpriseRead(tx, &siteDisabled, `UPDATE enterprise_members m SET suspended_by_company=$2,site_disabled=$2 AND u.status='disabled'
			FROM users u, enterprise_members original WHERE m.user_id=$1 AND u.id=m.user_id AND original.user_id=m.user_id
			AND (($2 AND NOT m.suspended_by_company AND u.status IN ('active','disabled')) OR (NOT $2 AND u.status='disabled' AND m.suspended_by_company))
			RETURNING to_jsonb(original.site_disabled OR ($2 AND u.status='disabled'))`, id, suspend)
		if err != nil || siteDisabled {
			return err
		}
		return r.enterpriseWrite(tx, `UPDATE users SET status=CASE WHEN $2 THEN 'disabled' ELSE 'active' END,
			token_version=token_version+CASE WHEN $2 THEN 1 ELSE 0 END,updated_at=now()
		WHERE id=$1`, id, suspend)
	})
}
