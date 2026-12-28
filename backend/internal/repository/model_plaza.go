package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// ListPlazaModels replaces the account count query only for the public plaza.
// Project model settings on the database side. Route and account rows are
// independent so a group with N accounts and M routes returns N+M rows.
func (r *groupRepository) ListPlazaModels(ctx context.Context, ids []int64) (map[int64][]service.Account, map[int64][]service.CompositeModelRoute, error) {
	accounts := make(map[int64][]service.Account)
	routes := make(map[int64][]service.CompositeModelRoute)
	if len(ids) == 0 {
		return accounts, routes, nil
	}
	rows, err := r.sql.QueryContext(ctx, `SELECT DISTINCT ag.group_id, a.platform, a.type,
  jsonb_build_object(
    'is_shadow', a.parent_account_id IS NOT NULL,
    'privacy_mode', a.extra->'privacy_mode',
    'model_mapping', a.credentials->'model_mapping',
    'oauth_type', a.credentials->'oauth_type',
    'mixed_scheduling', a.extra->'mixed_scheduling',
    'openai_passthrough', a.extra->'openai_passthrough',
    'openai_oauth_passthrough', a.extra->'openai_oauth_passthrough',
    'openai_passthrough_model_filter', a.extra->'openai_passthrough_model_filter',
    'allowed_models', a.extra->'allowed_models'
  ), NULL::jsonb
 FROM account_groups ag JOIN accounts a ON a.id=ag.account_id
 WHERE ag.group_id=ANY($1) AND a.deleted_at IS NULL AND a.status='active' AND a.schedulable
   AND (a.expires_at IS NULL OR a.expires_at>NOW() OR NOT a.auto_pause_on_expired)
 UNION ALL
 SELECT group_id, target_platform, '', NULL::jsonb,
  jsonb_build_object('id',id,'public_model',public_model,'match_type',match_type,
    'target_platform',target_platform,'upstream_model',upstream_model,'endpoint',endpoint,'priority',priority,'enabled',enabled)
 FROM composite_model_routes WHERE group_id=ANY($1) AND enabled AND deleted_at IS NULL`, pq.Array(ids))
	if err != nil {
		return nil, nil, fmt.Errorf("read plaza model settings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var gid int64
		var a service.Account
		var settings, routeJSON []byte
		if err := rows.Scan(&gid, &a.Platform, &a.Type, &settings, &routeJSON); err != nil {
			return nil, nil, err
		}
		if routeJSON != nil {
			var route service.CompositeModelRoute
			if err := json.Unmarshal(routeJSON, &route); err != nil {
				return nil, nil, err
			}
			route.GroupID = gid
			routes[gid] = append(routes[gid], route)
			continue
		}
		if err := json.Unmarshal(settings, &a.Extra); err != nil {
			return nil, nil, err
		}
		for k, v := range a.Extra {
			if v == nil {
				delete(a.Extra, k)
			}
		}
		if shadow, _ := a.Extra["is_shadow"].(bool); shadow {
			// The retirement rule needs only presence, never the parent ID.
			a.ParentAccountID = new(int64)
		}
		delete(a.Extra, "is_shadow")
		a.Credentials = map[string]any{"model_mapping": a.Extra["model_mapping"], "oauth_type": a.Extra["oauth_type"]}
		delete(a.Extra, "model_mapping")
		delete(a.Extra, "oauth_type")
		accounts[gid] = append(accounts[gid], a)
	}
	return accounts, routes, rows.Err()
}
