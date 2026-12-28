package repository

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

const enterpriseLinkValid = `i.revoked_at IS NULL AND i.expires_at>clock_timestamp() AND i.used<i.max_uses
 AND inviter.enterprise_id=i.enterprise_id AND inviter.enterprise_role IN ('owner','admin')
 AND inviter.deleted_at IS NULL AND inviter.status='active' AND i.invite_version=COALESCE(m.invite_version,0)`

const enterpriseLinkJoins = `JOIN users inviter ON inviter.id=i.inviter_id
 LEFT JOIN enterprise_members m ON m.user_id=inviter.id`

func (r *userRepository) CheckEnterpriseInvitation(ctx context.Context, code string) (int64, string, error) {
	var item struct {
		ID   int64
		Name string
	}
	err := r.enterpriseRead(ctx, &item, `SELECT jsonb_build_object('id',e.owner_id,'name',e.name) FROM enterprise_invitations i
 JOIN enterprises e ON e.owner_id=i.enterprise_id `+enterpriseLinkJoins+`
 JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL AND owner.status='active'
 WHERE i.link_code=$1 AND `+enterpriseLinkValid, code)
	if errors.Is(err, service.ErrEnterpriseForbidden) {
		return 0, "", service.ErrEnterpriseInvitation
	}
	return item.ID, item.Name, err
}

func (r *userRepository) EnterpriseInvitations(ctx context.Context, actor service.EnterpriseIdentity, page service.EnterprisePage) (*service.EnterpriseInvitations, error) {
	query := `WITH company AS (
 SELECT * FROM enterprises WHERE owner_id=$1 AND EXISTS (` + enterpriseManagers + `)
 ), invitations AS (
 SELECT i.id,jsonb_build_object('id',i.id,'max_uses',i.max_uses,'used',i.used,'expires_at',i.expires_at,
  'can_revoke',($2=i.enterprise_id OR i.inviter_id<>i.enterprise_id),
  'state',CASE WHEN i.revoked_at IS NOT NULL THEN 'revoked' WHEN i.expires_at<=clock_timestamp() THEN 'expired'
   WHEN i.used>=i.max_uses THEN 'full' WHEN ` + enterpriseLinkValid + ` THEN 'active' ELSE 'invalid' END,
  'code',CASE WHEN ` + enterpriseLinkValid + ` THEN i.link_code END) AS link
 FROM enterprise_invitations i JOIN company c ON i.enterprise_id=c.owner_id ` + enterpriseLinkJoins + `
 ), links AS (
 SELECT * FROM invitations WHERE $5='' OR (link->>'state'='active')=($5='active')
 )
 SELECT jsonb_build_object('defaults',CASE WHEN invite_uses IS NOT NULL THEN jsonb_build_object('uses',invite_uses,'hours',invite_hours) END,
 'total',(SELECT count(*) FROM links),
 'items',COALESCE((SELECT jsonb_agg(link ORDER BY id DESC) FROM (SELECT * FROM links ORDER BY id DESC LIMIT $3 OFFSET $4) p),'[]'::jsonb)) FROM company`
	var links service.EnterpriseInvitations
	err := r.enterpriseRead(ctx, &links, query, actor.CompanyID, actor.UserID, page.Size, (page.Page-1)*page.Size, page.Status)
	if err != nil {
		return nil, err
	}
	return &links, nil
}

func (r *userRepository) SaveEnterpriseDefaults(ctx context.Context, actor service.EnterpriseIdentity, settings service.EnterpriseInvitationSettings) error {
	return r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		return r.enterpriseWrite(tx, `UPDATE enterprises SET invite_uses=$3,invite_hours=$4 WHERE owner_id=$1 AND EXISTS (`+enterpriseManagers+`)`, actor.CompanyID, actor.UserID, settings.Uses, settings.Hours)
	})
}

func (r *userRepository) CreateEnterpriseInvitation(ctx context.Context, actor service.EnterpriseIdentity, settings service.EnterpriseInvitationSettings, code string) (*service.EnterpriseInvitation, error) {
	var link service.EnterpriseInvitation
	err := r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		return r.enterpriseRead(tx, &link, `INSERT INTO enterprise_invitations(enterprise_id,inviter_id,invite_version,link_code,max_uses,expires_at)
   SELECT $1,$2,COALESCE(m.invite_version,0),$3,$4,clock_timestamp()+$5::bigint*interval '1 hour'
   FROM users u LEFT JOIN enterprise_members m ON m.user_id=u.id WHERE u.id=$2 AND EXISTS (`+enterpriseManagers+`)
   RETURNING jsonb_build_object('id',id,'code',link_code,'max_uses',max_uses,'used',used,'expires_at',expires_at,'state','active','can_revoke',true)`, actor.CompanyID, actor.UserID, code, settings.Uses, settings.Hours)
	})
	if err != nil {
		return nil, err
	}
	return &link, nil
}

func (r *userRepository) RevokeEnterpriseInvitation(ctx context.Context, actor service.EnterpriseIdentity, id int64) error {
	return r.withEnterpriseLock(ctx, actor.CompanyID, func(tx context.Context) error {
		return r.enterpriseWrite(tx, `UPDATE enterprise_invitations SET revoked_at=COALESCE(revoked_at,clock_timestamp())
  WHERE enterprise_id=$1 AND id=$3 AND ($2=enterprise_id OR inviter_id<>enterprise_id)
  AND EXISTS (`+enterpriseManagers+`)`, actor.CompanyID, actor.UserID, id)
	})
}

// The caller has locked the enterprise and inserted the user in the same
// transaction. Failing either check rolls back both the account and the slot.
func (r *userRepository) ClaimEnterpriseInvitation(ctx context.Context, company int64, code string, user int64) error {
	return r.claimEnterpriseInvitation(ctx, company, code, user, decimal.Zero)
}

func (r *userRepository) claimEnterpriseInvitation(ctx context.Context, company int64, code string, user int64, amount decimal.Decimal) error {
	query := `WITH eligible AS (
 SELECT i.id,` + enterpriseRemaining + ` >= COALESCE(NULLIF(e.new_member_concurrency,0),e.member_concurrency) AS fits,
   COALESCE(e.member_daily_limit,` + siteMemberDaily + `) AS daily_limit,
   COALESCE(e.member_total_limit,` + siteMemberTotal + `) AS total_limit,
   e.member_monthly_reset,e.new_member_concurrency,e.member_group_ids
 FROM enterprise_invitations i JOIN enterprises e ON i.enterprise_id=e.owner_id ` + enterpriseLinkJoins + `
 JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL AND owner.status='active'
 WHERE i.enterprise_id=$1 AND i.link_code=$2 AND ` + enterpriseLinkValid + `
 ), taken AS (
 UPDATE enterprise_invitations i SET used=used+1 FROM eligible x WHERE i.id=x.id AND x.fits
 RETURNING x.daily_limit,x.total_limit,x.member_monthly_reset,x.new_member_concurrency,x.member_group_ids
 ), joined AS (
 INSERT INTO enterprise_members(user_id,transfer_amount,daily_limit,total_limit,monthly_reset,concurrency,group_ids)
 SELECT $3,$4,daily_limit,total_limit,member_monthly_reset,new_member_concurrency,member_group_ids FROM taken RETURNING user_id
 ) SELECT CASE WHEN EXISTS(SELECT 1 FROM joined) THEN 'joined' WHEN EXISTS(SELECT 1 FROM eligible) THEN 'capacity' ELSE 'invalid' END`
	state, err := r.enterpriseRow(ctx, query, company, code, user, amount)
	if err != nil {
		return err
	}
	switch string(state) {
	case "joined":
		return nil
	case "capacity":
		return service.ErrEnterpriseCapacity
	default:
		return service.ErrEnterpriseInvitation
	}
}
