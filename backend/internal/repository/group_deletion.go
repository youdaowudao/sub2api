package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

func (r *groupRepository) GetDeletionImpact(ctx context.Context, id int64) (*service.GroupDeletionImpact, error) {
	var impact service.GroupDeletionImpact
	err := scanSingleRow(ctx, r.sql, `SELECT g.platform, g.subscription_type,
		(SELECT COUNT(*) FROM api_keys k WHERE k.group_id = g.id AND k.deleted_at IS NULL)
		FROM groups g WHERE g.id = $1 AND g.deleted_at IS NULL`, []any{id},
		&impact.Platform, &impact.SubscriptionType, &impact.BoundKeyCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrGroupNotFound
	}
	if err != nil {
		return nil, err
	}
	return &impact, nil
}

// The source lock conflicts with binding guard KEY SHARE. The target can use
// NO KEY UPDATE, which freezes eligibility without blocking usage-log FKs.
func lockGroupForDeletion(ctx context.Context, exec sqlExecutor, id int64, source bool) (*service.Group, error) {
	query := `SELECT id, platform, status, subscription_type, is_exclusive
		FROM groups WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`
	if source {
		query = `/* group_delete_source_lock */ SELECT id, platform, status, subscription_type, is_exclusive
			FROM groups WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`
	}
	var g service.Group
	err := scanSingleRow(ctx, exec, query, []any{id}, &g.ID, &g.Platform, &g.Status, &g.SubscriptionType, &g.IsExclusive)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &g, nil
}

func (r *groupRepository) DeleteCascadeWithOptions(ctx context.Context, id int64, options service.GroupDeleteOptions, simpleMode bool) (*service.GroupDeletionResult, error) {
	if err := options.Validate(); err != nil {
		return nil, err
	}
	migrate := options.Mode == service.GroupDeleteMigrate
	if migrate && options.TargetGroupID == id {
		return nil, service.ErrGroupMigrationSameGroup
	}
	// This explicit operation owns the top-level transaction. Notifications
	// must not escape before an enclosing transaction has actually committed.
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	exec := tx.Client()
	var source, target *service.Group
	if migrate && options.TargetGroupID < id {
		target, err = lockGroupForDeletion(ctx, exec, options.TargetGroupID, false)
		if err != nil {
			return nil, err
		}
	}
	source, err = lockGroupForDeletion(ctx, exec, id, true)
	if err != nil {
		return nil, err
	}
	if source == nil {
		return nil, service.ErrGroupNotFound
	}
	if simpleMode && !service.IsGroupBindableInSimpleMode(source) {
		return nil, infraerrors.BadRequest("SIMPLE_MODE_GROUP_NOT_BINDABLE", "composite groups are not supported in simple mode")
	}
	if migrate {
		if source.SubscriptionType != service.SubscriptionTypeStandard {
			return nil, service.ErrGroupMigrationSourceUnsupported
		}
		if options.TargetGroupID > id {
			target, err = lockGroupForDeletion(ctx, exec, options.TargetGroupID, false)
			if err != nil {
				return nil, err
			}
		}
		if target == nil {
			return nil, service.ErrGroupMigrationTargetNotFound
		}
		if !target.IsActive() {
			return nil, service.ErrGroupMigrationTargetInactive
		}
		if target.SubscriptionType != service.SubscriptionTypeStandard {
			return nil, service.ErrGroupMigrationTargetUnsupported
		}
		if simpleMode && !service.IsGroupBindableInSimpleMode(target) {
			return nil, infraerrors.BadRequest("SIMPLE_MODE_GROUP_NOT_BINDABLE", "composite groups are not supported in simple mode")
		}
	}
	if simpleMode {
		if err := requireGroupWithoutAccounts(ctx, exec, id); err != nil {
			return nil, err
		}
	}
	result := &service.GroupDeletionResult{}
	switch options.Mode {
	case service.GroupDeleteEmpty:
		var hasKeys bool
		if err := scanSingleRow(ctx, exec, `SELECT EXISTS (SELECT 1 FROM api_keys WHERE group_id=$1 AND deleted_at IS NULL)`, []any{id}, &hasKeys); err != nil {
			return nil, err
		}
		if hasKeys {
			return nil, service.ErrGroupHasBoundKeys
		}
	case service.GroupDeleteWithoutMigration:
		result.AuthKeys, err = readGroupDeletionKeys(ctx, exec, `SELECT key FROM api_keys WHERE group_id=$1 AND deleted_at IS NULL`, id)
	case service.GroupDeleteMigrate:
		result.AuthKeys, result.MigratedKeys, err = migrateGroupKeys(ctx, exec, id, target)
	}
	if err != nil {
		return nil, err
	}
	result.AffectedSubscriptionUserIDs, err = deleteLockedGroup(ctx, exec, id, source.SubscriptionType)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	r.notifyGroupDeleted(ctx, id)
	return result, nil
}

func readGroupDeletionKeys(ctx context.Context, exec sqlExecutor, query string, args ...any) ([]string, error) {
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func migrateGroupKeys(ctx context.Context, exec sqlExecutor, sourceID int64, target *service.Group) ([]string, int64, error) {
	// Freeze the precise set and owners, not merely the preview count. NO KEY
	// UPDATE leaves usage-log FKs compatible while preventing Key changes.
	rows, err := exec.QueryContext(ctx, `/* group_delete_key_lock */ SELECT k.id, k.user_id, k.key,
		u.enterprise_id IS NOT NULL,
		CASE WHEN u.enterprise_id IS NULL THEN true
			ELSE owner.id IS NOT NULL AND (u.id=owner.id OR m.user_id IS NOT NULL)
				AND (m.group_ids IS NULL OR $2=ANY(m.group_ids))
				AND ((NOT $3 AND NOT owner.restrict_public_groups) OR EXISTS(
					SELECT 1 FROM user_allowed_groups ug WHERE ug.user_id=owner.id AND ug.group_id=$2))
		END
		FROM api_keys k JOIN users u ON u.id=k.user_id
		LEFT JOIN users owner ON owner.id=u.enterprise_id AND owner.deleted_at IS NULL
		LEFT JOIN enterprise_members m ON m.user_id=u.id
		WHERE k.group_id=$1 AND k.deleted_at IS NULL ORDER BY k.id FOR NO KEY UPDATE OF k`, sourceID, target.ID, target.IsExclusive)
	if err != nil {
		return nil, 0, err
	}
	var keys []string
	var owners []int64
	seen := make(map[int64]struct{})
	for rows.Next() {
		var id, userID int64
		var key string
		var enterprise, allowed bool
		if err := rows.Scan(&id, &userID, &key, &enterprise, &allowed); err != nil {
			_ = rows.Close()
			return nil, 0, err
		}
		if !allowed {
			_ = rows.Close()
			return nil, 0, service.ErrEnterpriseGroup
		}
		keys = append(keys, key)
		if _, ok := seen[userID]; !enterprise && !ok {
			seen[userID] = struct{}{}
			owners = append(owners, userID)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, 0, err
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	n := int64(len(keys))
	if n == 0 {
		return nil, 0, nil
	}
	granted, err := grantMigrationGroupAccess(ctx, exec, owners, target)
	if err != nil {
		return nil, 0, err
	}
	if len(granted) > 0 {
		additional, err := migrationGrantCacheKeys(ctx, exec, granted, target)
		if err != nil {
			return nil, 0, err
		}
		// The two sets refer to distinct groups and key strings are unique.
		keys = append(keys, additional...)
	}
	updated, err := exec.ExecContext(ctx, `UPDATE api_keys SET group_id=$2, updated_at=NOW()
		WHERE group_id=$1 AND deleted_at IS NULL`, sourceID, target.ID)
	if err != nil {
		return nil, 0, translateGroupBindingError(err)
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return nil, 0, err
	}
	if count != n {
		return nil, 0, fmt.Errorf("group migration affected %d keys, expected %d", count, n)
	}
	return keys, count, nil
}

func grantMigrationGroupAccess(ctx context.Context, exec sqlExecutor, owners []int64, target *service.Group) ([]int64, error) {
	rows, err := exec.QueryContext(ctx, `INSERT INTO user_allowed_groups(user_id, group_id)
		SELECT u.id,$2 FROM users u WHERE u.id=ANY($1) AND u.deleted_at IS NULL
			AND ($3 OR u.restrict_public_groups)
		ON CONFLICT(user_id,group_id) DO NOTHING RETURNING user_id`, pq.Array(owners), target.ID, target.IsExclusive)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var granted []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		granted = append(granted, id)
	}
	return granted, rows.Err()
}

func migrationGrantCacheKeys(ctx context.Context, exec sqlExecutor, granted []int64, target *service.Group) ([]string, error) {
	// Existing keys of the newly authorized users also need a fresh permission
	// snapshot. Existing permission triggers cover exclusive targets; the
	// public/restricted case needs the same persistent invalidation explicitly.
	query := `SELECT key FROM api_keys WHERE group_id=$1 AND user_id=ANY($2) AND deleted_at IS NULL`
	if !target.IsExclusive {
		query = `WITH affected AS MATERIALIZED (
			SELECT key FROM api_keys WHERE group_id=$1 AND user_id=ANY($2) AND deleted_at IS NULL
		), queued AS (
			INSERT INTO auth_cache_invalidation_outbox(cache_key)
			SELECT encode(sha256(convert_to(key,'UTF8')),'hex') FROM affected WHERE key<>'' RETURNING id
		) SELECT key FROM affected`
	}
	return readGroupDeletionKeys(ctx, exec, query, target.ID, pq.Array(granted))
}
