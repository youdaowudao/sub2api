package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Each branch returns the same minimal projection. A materialized matched-user
// set supplies both the total and the page in one statement, including empty pages.
const registeredIPUsers = `
WITH records AS (
 SELECT l.id, l.actor_user_id, l.created_at, ` + auditRegistrationEmail + ` AS registration_email
 FROM audit_logs l
 WHERE l.client_ip IN ($1,$2) AND l.action='auth.register' AND l.method='POST'
 AND l.path='/api/v1/auth/register' AND l.status_code >= 200 AND l.status_code < 300
), matches AS (
 SELECT u.id AS user_id, u.email, u.created_at, u.status,
 COUNT(*) OVER (PARTITION BY records.id) AS match_count
 FROM records JOIN users u ON u.deleted_at IS NULL
 AND LOWER(BTRIM(u.email))=LOWER(BTRIM(records.registration_email))
 AND records.created_at >= u.created_at
 AND (records.actor_user_id IS NULL OR records.actor_user_id=u.id)
 WHERE BTRIM(records.registration_email) <> ''
), matched_users AS MATERIALIZED (
 SELECT DISTINCT user_id, email, created_at, status, NULL::timestamptz AS last_used_at, NULL::bigint AS usage_count
 FROM matches WHERE match_count=1
)`

const usedIPUsers = `
WITH usage_by_user AS (
 SELECT user_id, MAX(created_at) AS last_used_at, COUNT(*) AS usage_count
 FROM usage_logs WHERE ip_address IN ($1,$2) AND created_at >= $3 AND created_at < $4
 GROUP BY user_id
), matched_users AS MATERIALIZED (
 SELECT u.id AS user_id, u.email, NULL::timestamptz AS created_at, NULL::text AS status,
 logs.last_used_at, logs.usage_count
 FROM usage_by_user logs JOIN users u ON u.id=logs.user_id AND u.deleted_at IS NULL
)`

func buildIPRelatedUsersQuery(f service.IPRelatedUsersFilter) (string, []any, error) {
	var base, order string
	args := []any{f.IP, f.CanonicalIP}
	switch f.Kind {
	case "registered":
		base, order = registeredIPUsers, "created_at DESC, user_id DESC"
	case "used":
		base, order = usedIPUsers, "last_used_at DESC, user_id DESC"
		args = append(args, f.UsageStart, f.UsageEnd)
	default:
		return "", nil, fmt.Errorf("unknown IP related users query kind")
	}
	limit, offset := len(args)+1, len(args)+2
	args = append(args, f.PageSize, (f.Page-1)*f.PageSize)
	query := base + fmt.Sprintf(`, page_rows AS (
 SELECT * FROM matched_users ORDER BY %s LIMIT $%d OFFSET $%d
)
SELECT total.total, page_rows.user_id, page_rows.email, page_rows.created_at, page_rows.status,
 page_rows.last_used_at, page_rows.usage_count
FROM (SELECT COUNT(*) AS total FROM matched_users) total
LEFT JOIN page_rows ON TRUE ORDER BY %s`, order, limit, offset, order)
	return query, args, nil
}

func (r *auditLogRepository) ListIPRelatedUsers(ctx context.Context, f service.IPRelatedUsersFilter) (*service.IPRelatedUsersPage, error) {
	query, args, err := buildIPRelatedUsersQuery(f)
	if err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query related IP users: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := &service.IPRelatedUsersPage{Items: make([]service.IPRelatedUser, 0)}
	for rows.Next() {
		var id, count sql.NullInt64
		var email, status sql.NullString
		var created, lastUsed sql.NullTime
		if err = rows.Scan(&result.Total, &id, &email, &created, &status, &lastUsed, &count); err != nil {
			return nil, err
		}
		if !id.Valid {
			continue
		}
		item := service.IPRelatedUser{UserID: id.Int64, Email: email.String, Status: status.String}
		if created.Valid {
			item.CreatedAt = &created.Time
		}
		if lastUsed.Valid {
			item.LastUsedAt = &lastUsed.Time
		}
		if count.Valid {
			item.UsageCount = &count.Int64
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
