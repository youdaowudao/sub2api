package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *userRepository) LoadEnterpriseKeyAccess(ctx context.Context, actor *service.User) error {
	return loadEnterpriseKeyAccess(ctx, r.sql, actor)
}

// Replaces the allowed-group read on the Key paths, including ungrouped
// keys. Only an owner's own Key needs the company's remaining concurrency.
func loadEnterpriseKeyAccess(ctx context.Context, exec sqlExecutor, actor *service.User) error {
	const query = `SELECT CASE WHEN u.enterprise_id IS NULL THEN 'null'::jsonb ELSE jsonb_build_object(
		'enterprise_id',u.enterprise_id, 'valid',owner.id IS NOT NULL AND (u.id=e.owner_id OR m.user_id IS NOT NULL),
		'api_restricted',e.company_disabled OR (u.id=e.owner_id AND e.owner_api_disabled),
		'concurrency',CASE WHEN u.id=e.owner_id THEN ` + enterpriseRemaining + `
			ELSE COALESCE(NULLIF(m.concurrency,0),e.member_concurrency) END,
		'company_groups',ARRAY(SELECT ug.group_id FROM user_allowed_groups ug WHERE ug.user_id=e.owner_id ORDER BY ug.group_id),
		'restricted',owner.restrict_public_groups,'member_groups',m.group_ids) END
		FROM users u LEFT JOIN enterprises e ON e.owner_id=u.enterprise_id
		LEFT JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL
		LEFT JOIN enterprise_members m ON m.user_id=u.id
		WHERE u.id=$1 AND u.deleted_at IS NULL`
	var raw []byte
	err := scanSingleRow(ctx, exec, query, []any{actor.ID}, &raw)
	if err == sql.ErrNoRows {
		return service.ErrEnterpriseForbidden
	}
	if err != nil {
		return err
	}
	var access struct {
		service.EnterpriseKeyAccess
		EnterpriseID  int64 `json:"enterprise_id"`
		Valid         bool  `json:"valid"`
		Concurrency   int   `json:"concurrency"`
		APIRestricted bool  `json:"api_restricted"`
	}
	if err := json.Unmarshal(raw, &access); err != nil {
		return err
	}
	if actor.EnterpriseID == 0 && access.EnterpriseID == 0 {
		return nil
	}
	if !access.Valid || (actor.EnterpriseID != 0 && actor.EnterpriseID != access.EnterpriseID) {
		return service.ErrEnterpriseForbidden
	}
	actor.EnterpriseID = access.EnterpriseID
	actor.Concurrency = access.Concurrency
	actor.EnterpriseAPIRestricted = access.APIRestricted
	if actor.IsEnterpriseMember() {
		actor.EnterpriseKeyAccess = &access.EnterpriseKeyAccess
	} else {
		actor.AllowedGroups = access.CompanyGroups
		actor.RestrictPublicGroups = access.Restricted
	}
	return nil
}
