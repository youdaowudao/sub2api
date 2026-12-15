package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Use the original task group and current account membership in the SAME rule.
// Values are parameters; the task alias is supplied only by repository code.
func scopedVideoTaskPredicate(ctx context.Context, alias, permission string, args *[]any) string {
	p := adminaccess.RestrictedFromContext(ctx)
	if p == nil {
		return "FALSE"
	}
	terms := []string{}
	original := []string{}
	for _, r := range service.VideoTaskOperationRules(ctx, permission) {
		if r.GroupFull() {
			*args = append(*args, pq.Array(r.GroupIDs))
			group := fmt.Sprintf("%s.group_id=ANY($%d)", alias, len(*args))
			if permission == "video_tasks.charge_check" {
				terms = append(terms, group)
			} else {
				original = append(original, group)
			}
			continue
		}
		if len(r.AccountTypes) == 0 || !r.AllGroups && len(r.GroupIDs) == 0 {
			continue
		}
		*args = append(*args, pq.Array(r.AccountTypes))
		clause := fmt.Sprintf("a.type=ANY($%d)", len(*args))
		if len(r.Platforms) > 0 {
			*args = append(*args, pq.Array(r.Platforms))
			clause += fmt.Sprintf(" AND a.platform=ANY($%d)", len(*args))
		}
		if !r.AllGroups {
			*args = append(*args, pq.Array(r.GroupIDs))
			clause += fmt.Sprintf(" AND %s.group_id=ANY($%d)", alias, len(*args))
		}
		terms = append(terms, "("+clause+")")
	}
	if len(terms) > 0 {
		original = append(original, "EXISTS (SELECT 1 FROM accounts a JOIN account_groups ag ON ag.account_id=a.id JOIN groups g ON g.id=ag.group_id WHERE a.id="+alias+".account_id AND ag.group_id="+alias+".group_id AND a.deleted_at IS NULL AND g.deleted_at IS NULL AND ("+strings.Join(terms, " OR ")+"))")
	}
	if len(original) == 0 {
		return "FALSE"
	}
	return "(" + strings.Join(original, " OR ") + ")"
}

const videoRelayScopedChargeEligibleSQL = `( ` + videoRelayRefundRiskSQL + ` OR (sent_at IS NOT NULL AND (billing_state='charged' OR (billing_state='refunded' AND failure_reason='upstream_failed'))))`

func scopedVideoChargeFilter(ctx context.Context, args *[]any) string {
	if adminaccess.RestrictedFromContext(ctx) == nil {
		return videoRelayRefundRiskSQL
	}
	extra := videoRelayScopedChargeEligibleSQL + " AND " + scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", args)
	if adminaccess.GlobalVideo(ctx) {
		return "(" + videoRelayRefundRiskSQL + " OR (" + extra + "))"
	}
	return extra
}
func scopedVideoTaskSelect(chargeScope, diagnostic string) string {
	return `SELECT t.task_id,t.account_id,t.group_id,t.model,t.upstream_model,t.seconds,t.resolution,
 t.upstream_task_id,t.upstream_request_id,t.status,t.billing_state,` + videoRelayAdminDisplayStatusSQL + `,t.progress,t.hold_amount::text,t.charged_amount::text,t.created_at,t.settled_at,t.sent_at,t.failure_reason,t.error_message,t.upstream_cost,
 COALESCE((SELECT a.name FROM accounts a WHERE a.id=t.account_id),''),COALESCE((SELECT g.name FROM groups g WHERE g.id=t.group_id),''),
 t.upstream_status_ids,` + videoRelayRefundRiskSQL + `,CASE WHEN NOT $2 AND ` + videoRelayScopedChargeEligibleSQL + ` AND ` + videoRelayChargeEvidenceCompatibleSQL + ` THEN upstream_charge_check ELSE NULL END,
 t.storage_state,t.storage_due_at,t.storage_size,t.storage_attempts,t.storage_error,COALESCE(t.storage_version<>'',false),
 ` + videoRelayAdminRetentionSQL + `, ` + videoRelayAdminExpiredSQL + `, ` + videoRelayBillingListFields + `,
 CASE WHEN NOT $2 AND ` + videoRelaySettlementSummaryValidSQL + ` THEN billing_reconciliation END,
 CASE WHEN NOT $2 AND ` + videoRelayManualReviewValidSQL + ` THEN billing_review END,
 CASE WHEN NOT $2 THEN ` + videoRelayBillingCheckStateSQL + ` ELSE 'not_due' END,
 COALESCE(NOT $2 AND ` + videoRelayNetEligibleSQL + ` AND ` + chargeScope + `,false),
 t.upstream_cost::text, CASE WHEN NOT $2 THEN ` + videoRelayBillingFlagsSQL + ` ELSE '[]'::jsonb END
, ` + diagnostic + ` FROM video_relay_tasks t`
}

func (r *videoRelayRepository) GetScopedVideoTask(ctx context.Context, taskID string, hideCharge bool) (*service.ScopedVideoTaskRow, error) {
	args := []any{taskID, hideCharge}
	scope := scopedVideoTaskPredicate(ctx, "t", "video_tasks.read", &args)
	chargeScope := scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", &args)
	return scanScopedVideoTaskRow(r.db.QueryRowContext(ctx, scopedVideoTaskSelect(chargeScope, "NULL::text")+" WHERE t.task_id=$1 AND "+scope, args...), hideCharge)
}

func scanScopedVideoTaskRow(scanner scannable, hideCharge bool) (*service.ScopedVideoTaskRow, error) {
	row := &service.ScopedVideoTaskRow{}
	task := &service.VideoRelayTask{}
	var statusIDs, evidence, reviewRaw, checkFlags []byte
	var checkState string
	var canNetReview bool
	var risk bool
	var storageError *string
	var diagnostic sql.NullString
	err := scanner.Scan(&row.TaskID, &row.AccountID, &row.GroupID, &row.Model, &row.UpstreamModel, &row.Seconds, &row.Resolution,
		&task.UpstreamTaskID, &task.UpstreamRequestID, &task.Status, &task.BillingState, &row.Status, &row.Progress, &task.HoldAmountText, &task.ChargedAmountText, &row.CreatedAt, &row.SettledAt, &task.SentAt, &task.FailureReason, &task.ErrorMessage, &row.UpstreamCost, &row.AccountName, &row.GroupName, &statusIDs, &risk, &evidence, &row.StorageState, &row.StorageDueAt, &row.StorageSize, &row.StorageAttempts, &storageError, &row.StorageVersioned, &row.RetentionExpiresAt, &row.StorageExpired, &task.BillingSnapshotPresent, &task.BillingCompletionObservedAt, &task.BillingBasis, &task.BillingReferenceSeconds, &task.BillingReconciliationRaw, &reviewRaw, &checkState, &canNetReview, &task.UpstreamCostText, &checkFlags, &diagnostic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrVideoRelayNotFound
	}
	if err != nil {
		return nil, err
	}
	if diagnostic.Valid {
		row.HasUpstreamDiagnostic = true
		row.UpstreamDiagnostic = service.DecodeVideoRelayUpstreamDiagnostic(diagnostic.String)
		row.UpstreamDiagnosticUnreadable = row.UpstreamDiagnostic == nil
	}
	row.SentAt = task.SentAt
	row.BillingState = task.BillingState
	row.GenerationStatus = task.Status
	if err := task.SetVideoRelayAmountTexts(); err != nil {
		return nil, err
	}
	row.HoldAmount = task.HoldAmount
	row.Billing = service.VideoRelayCustomerBilling(task)
	if !hideCharge {
		task.UpstreamCost = row.UpstreamCost
		task.UpstreamModel, task.Resolution, task.Seconds, task.SettledAt = row.UpstreamModel, row.Resolution, row.Seconds, row.SettledAt
		review := service.DecodeVideoRelayBillingReviewProjection(reviewRaw)
		row.BillingCheck = service.BuildVideoRelayBillingCheck(task, review, checkState, checkFlags, true, canNetReview)
	}
	if row.Billing.ChargedAmount != nil {
		row.ChargedAmount, _ = strconv.ParseFloat(*row.Billing.ChargedAmount, 64)
	}
	if row.Billing.RefundedAmount != nil {
		row.RefundedAmount, _ = strconv.ParseFloat(*row.Billing.RefundedAmount, 64)
	}
	if task.BillingState == service.VideoRelayRefunded {
		row.FailureMessage = service.VideoRelayTaskFailureMessage(task)
	}
	switch task.FailureReason {
	case service.VideoRelayNotSent, service.VideoRelayUpstreamRejected, service.VideoRelayUpstreamFailed, service.VideoRelayUnconfirmed, service.VideoRelayTrackingExpired, service.VideoRelayAccountDeleted, service.VideoRelayAPIKeyDeleted, service.VideoRelayUserDeleted:
		row.FailureReason = task.FailureReason
	}
	row.ChargeIdentifierAvailable = task.ChargeIdentifierAvailable()
	if service.ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) {
		row.UpstreamTaskID = task.UpstreamTaskID
	}
	if len(statusIDs) > 0 {
		var ids service.VideoRelayStatusIDs
		if err = json.Unmarshal(statusIDs, &ids); err != nil {
			return nil, err
		}
		valid := func(h *service.VideoRelayStatusIDHistory) bool {
			return h != nil && service.ValidVideoRelayUpstreamTaskID(h.First) && service.ValidVideoRelayUpstreamTaskID(h.Latest)
		}
		if !valid(ids.ID) {
			ids.ID = nil
		}
		if !valid(ids.TaskID) {
			ids.TaskID = nil
		}
		if ids.ID != nil || ids.TaskID != nil {
			row.UpstreamStatusIDs = &ids
		}
	}
	row.Risk = risk
	if hideCharge {
		row.UpstreamCost = nil
	} else {
		checked, e := decodeVideoRelayChargeEvidence(evidence)
		if e != nil {
			return nil, e
		}
		row.UpstreamChargeCheck = checked.Summary()
		if checked != nil && checked.Quota == "0" {
			row.Risk = false
		}
		row.ChargeCheckReason = service.ScopedChargeCheckReason(row.UpstreamChargeCheck)
	}
	if storageError != nil && *storageError != "" {
		switch *storageError {
		case "version_unknown", "cleanup_failed", "object_conflict", "config_unavailable", "target_changed", "disabled", "retry_exhausted", "head_failed", "upload_failed", "route_unavailable", "slot_busy", "media_invalid", "too_large", "local_io":
			row.StorageError = *storageError
		default:
			row.StorageError = "storage_unavailable"
		}
	}
	return row, nil
}

// Pagination uses only the explicit ordinary account grant and the existing
// scoped projection/scanner. No full administrator DTO or per-task lookup.
func (r *videoRelayRepository) ListScopedVideoTasks(ctx context.Context, f service.VideoRelayAdminFilter, offset, limit int) ([]service.ScopedVideoTaskRow, int64, error) {
	args := []any{f.TaskID, f.HideChargeCheck}
	permission := adminaccess.AccountFullPermission
	diagnostic := "NULL::text"
	if f.IncludeUpstreamDiagnostic {
		if !service.ValidVideoRelayTaskID(f.TaskID) || offset != 0 || limit != 20 {
			return nil, 0, service.ErrVideoRelayNotFound
		}
		permission = adminaccess.GroupFullPermission
		diagnostic = "t.upstream_diagnostic"
	}
	scope := scopedVideoTaskPredicate(ctx, "t", permission, &args)
	where := " WHERE ($1::text='' OR t.task_id=$1) AND " + scope
	add := func(expr string, v any) { args = append(args, v); where += " AND " + fmt.Sprintf(expr, len(args)) }
	if f.AccountID > 0 {
		add("t.account_id=$%d", f.AccountID)
	}
	if f.GroupID > 0 {
		add("t.group_id=$%d", f.GroupID)
	}
	if f.Model != "" {
		add("t.model=$%d", f.Model)
	}
	if f.Status != "" {
		add("("+videoRelayAdminDisplayStatusSQL+")=$%d", f.Status)
	}
	if f.BillingState != "" {
		add("t.billing_state=$%d", f.BillingState)
	}
	if f.FailureReason != "" {
		add("t.failure_reason=$%d", f.FailureReason)
	}
	if f.StartAt != nil {
		add("t.created_at >= $%d", *f.StartAt)
	}
	if f.EndAt != nil {
		add("t.created_at < $%d", *f.EndAt)
	}
	if f.SendState == "pending" {
		where += " AND " + videoTaskPendingSQL
	}
	if f.RiskOnly {
		where += " AND " + videoRelayRefundRiskSQL
		if !f.HideChargeCheck {
			where += " AND NOT COALESCE((upstream_charge_check->>'quota'='0') AND " + videoRelayChargeEvidenceCompatibleSQL + ",false)"
		}
	}
	if f.BillingCheck != "" {
		args = append(args, f.BillingCheck)
		n := len(args)
		where += fmt.Sprintf(" AND ((%s)=$%d OR (%s) ? $%d)", videoRelayBillingCheckStateSQL, n, videoRelayBillingFlagsSQL, n)
	}
	// $2 is part of the projection even when COUNT does not need the visibility flag.
	where += " AND ($2::boolean OR NOT $2::boolean)"
	selectArgs := append([]any{}, args...)
	charge := scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", &selectArgs)
	pagination := fmt.Sprintf(" ORDER BY t.created_at DESC,t.task_id DESC LIMIT $%d OFFSET $%d", len(selectArgs)+1, len(selectArgs)+2)
	queryArgs := append(selectArgs, limit, offset)
	rows, err := r.db.QueryContext(ctx, scopedVideoTaskSelect(charge, diagnostic)+where+pagination, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]service.ScopedVideoTaskRow, 0, limit)
	for rows.Next() {
		row, err := scanScopedVideoTaskRow(rows, f.HideChargeCheck)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *row)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(out) < limit && (offset == 0 || len(out) > 0) {
		return out, int64(offset + len(out)), nil
	}
	if err = rows.Close(); err != nil {
		return nil, 0, err
	}
	var total int64
	err = r.db.QueryRowContext(ctx, "SELECT count(*) FROM video_relay_tasks t"+where, args...).Scan(&total)
	return out, total, err
}
