package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *videoRelayRepository) GetByUser(ctx context.Context, id string, userID int64) (*service.VideoRelayTask, error) {
	return scanVideoRelayStorageTask(r.db.QueryRowContext(ctx, "SELECT "+videoRelayColumns+videoRelayStorageColumns+
		",clock_timestamp() FROM video_relay_tasks WHERE task_id=$1 AND user_id=$2", id, userID), false)
}

// Only the customer-safe fixed summary fields of reconciliation enter lists.
const videoRelayBillingListFields = `
    (billing_snapshot IS NOT NULL) AS dynamic_billing,
    billing_completion_observed_at,
    CASE WHEN jsonb_typeof(billing_reconciliation->'version')='number' AND billing_reconciliation->>'version'='1'
      AND jsonb_typeof(billing_reconciliation->'log_attempts')='number' AND billing_reconciliation->>'log_attempts' IN ('0','1','2','3')
      AND jsonb_typeof(billing_reconciliation->'summary'->'basis')='string'
        THEN billing_reconciliation->'summary'->>'basis' END AS billing_basis,
    CASE WHEN jsonb_typeof(billing_reconciliation->'version')='number' AND billing_reconciliation->>'version'='1'
      AND jsonb_typeof(billing_reconciliation->'log_attempts')='number' AND billing_reconciliation->>'log_attempts' IN ('0','1','2','3')
      AND billing_reconciliation->'summary'->'facts'->>'reference_quality'='verified'
      AND jsonb_typeof(billing_reconciliation->'summary'->'facts'->'reference_seconds')='string'
      AND billing_reconciliation->'summary'->'facts'->>'reference_seconds'=billing_reconciliation->'summary'->>'reference_seconds'
      AND jsonb_typeof(billing_reconciliation->'summary'->'reference_seconds')='string'
        THEN billing_reconciliation->'summary'->>'reference_seconds' END AS billing_reference_seconds
`

// videoRelayListSQL builds only fixed, parameterized predicates. The cursor
// lookup uses the same owner and key scope, but deliberately not the held
// predicate: a task settling between pages must not invalidate the cursor.
func videoRelayListSQL(f service.VideoRelayListFilter) (string, []any) {
	args := []any{f.UserID}
	bind := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	scope := "t.user_id=$1"
	if f.APIKeyID > 0 {
		scope += " AND t.api_key_id=" + bind(f.APIKeyID)
	}
	where := scope
	if f.Active {
		where += " AND t.billing_state='held'"
	}
	if f.TaskID != "" {
		where += " AND t.task_id=" + bind(f.TaskID)
	}
	anchor, cursorValid := "", "TRUE"
	if f.After != "" {
		anchor = "anchor AS MATERIALIZED (SELECT t.created_at,t.task_id FROM video_relay_tasks t WHERE " + scope + " AND t.task_id=" + bind(f.After) + "),"
		where += " AND (t.created_at,t.task_id)<(SELECT created_at,task_id FROM anchor)"
		cursorValid = "EXISTS (SELECT 1 FROM anchor)"
	}
	extra := ""
	extraSelect := ""
	extraJoin := ""
	if f.Web {
		extra = ", t.user_id,t.api_key_id,t.upstream_site_fingerprint,t.upstream_credential_fingerprint,(t.queued_payload IS NOT NULL) AS pending,t.storage_state,t.storage_size"
		extraSelect = `, COALESCE(p.api_key_id,0),COALESCE(k.name,''),(k.id IS NULL OR k.deleted_at IS NOT NULL),
			COALESCE(p.pending,false),
			CASE WHEN p.pending AND p.billing_state='held' AND p.sent_at IS NULL AND p.created_at>now()-interval '10 minutes' THEN
				(SELECT 1+count(*) FROM video_relay_tasks q WHERE q.upstream_site_fingerprint=p.upstream_site_fingerprint
				 AND q.upstream_credential_fingerprint=p.upstream_credential_fingerprint
				 AND q.queued_payload IS NOT NULL AND q.billing_state='held' AND q.sent_at IS NULL
				 AND q.created_at>now()-interval '10 minutes' AND (q.created_at,q.task_id)<(p.created_at,p.task_id))
			END,COALESCE(p.storage_state,''),COALESCE(p.storage_size,0),now()`
		extraJoin = " LEFT JOIN api_keys k ON k.id=p.api_key_id AND k.user_id=p.user_id"
	}
	limit := bind(f.Limit)
	query := `WITH ` + anchor + `page AS MATERIALIZED (
		SELECT t.task_id,t.model,t.status,t.billing_state,t.progress,t.created_at,t.settled_at,t.seconds,t.resolution,
		t.failure_reason,t.error_message,t.sent_at,t.upstream_task_id,t.upstream_request_id,t.hold_amount,t.charged_amount,` + videoRelayBillingListFields + ` ` + extra + `
		FROM video_relay_tasks t WHERE ` + where + `
		ORDER BY t.created_at DESC,t.task_id DESC LIMIT (` + limit + `::integer+1)
	), shown AS MATERIALIZED (
		SELECT * FROM page ORDER BY created_at DESC,task_id DESC LIMIT ` + limit + `::integer
	), meta AS (
		SELECT ` + cursorValid + ` AS valid,floor(EXTRACT(EPOCH FROM now()))::bigint AS server_time,
			EXISTS(SELECT 1 FROM page OFFSET ` + limit + `::integer) AS has_more
	)
	SELECT meta.valid,meta.server_time,meta.has_more,COALESCE(p.task_id,''),COALESCE(p.model,''),COALESCE(p.status,''),
		COALESCE(p.billing_state,''),COALESCE(p.progress,0),p.created_at,p.settled_at,COALESCE(p.seconds,0),
		COALESCE(p.resolution,''),COALESCE(p.failure_reason,''),COALESCE(p.error_message,''),p.sent_at,
		COALESCE(p.upstream_task_id,''),COALESCE(p.upstream_request_id,''),COALESCE(p.hold_amount::text,''),p.charged_amount::text,COALESCE(p.dynamic_billing,false),p.billing_completion_observed_at,p.billing_basis,p.billing_reference_seconds` + extraSelect + `
	FROM meta LEFT JOIN shown p ON TRUE` + extraJoin + ` ORDER BY p.created_at DESC,p.task_id DESC`
	return query, args
}

func (r *videoRelayRepository) ListVideoRelay(ctx context.Context, f service.VideoRelayListFilter) (service.VideoRelayListPage, error) {
	if f.UserID <= 0 || (!f.Web && f.APIKeyID <= 0) || f.APIKeyID < 0 || f.Limit < 1 || f.Limit > 100 {
		return service.VideoRelayListPage{}, errors.New("invalid video list scope")
	}
	query, args := videoRelayListSQL(f)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return service.VideoRelayListPage{}, err
	}
	defer func() { _ = rows.Close() }()
	page := service.VideoRelayListPage{Rows: make([]service.VideoRelayListRow, 0)}
	for rows.Next() {
		var row service.VideoRelayListRow
		t := &row.Task
		var valid bool
		var created sql.NullTime
		fields := []any{
			&valid, &page.ServerTime, &page.HasMore, &t.TaskID, &t.Model, &t.Status, &t.BillingState, &t.Progress, &created, &t.SettledAt,
			&t.Seconds, &t.Resolution, &t.FailureReason, &t.ErrorMessage, &t.SentAt, &t.UpstreamTaskID, &t.UpstreamRequestID, &t.HoldAmountText, &t.ChargedAmountText, &t.BillingSnapshotPresent, &t.BillingCompletionObservedAt, &t.BillingBasis, &t.BillingReferenceSeconds,
		}
		if f.Web {
			fields = append(fields, &t.APIKeyID, &row.KeyName, &row.KeyDeleted, &t.QueuePending, &row.QueuePosition, &t.StorageState, &t.StorageSize, &t.StorageReadAt)
		}
		if err := rows.Scan(fields...); err != nil {
			return service.VideoRelayListPage{}, err
		}
		if !valid {
			return service.VideoRelayListPage{}, service.ErrVideoRelayListCursor
		}
		if t.TaskID != "" {
			if err := t.SetVideoRelayAmountTexts(); err != nil {
				return service.VideoRelayListPage{}, err
			}
			row.Amount = t.HoldAmountText
			t.CreatedAt = created.Time
			page.Rows = append(page.Rows, row)
		}
	}
	return page, rows.Err()
}
