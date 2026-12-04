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
	for _, r := range p.Policy.RulesFor(permission) {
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
	if len(terms) == 0 {
		return "FALSE"
	}
	return "EXISTS (SELECT 1 FROM accounts a JOIN account_groups ag ON ag.account_id=a.id JOIN groups g ON g.id=ag.group_id WHERE a.id=" + alias + ".account_id AND ag.group_id=" + alias + ".group_id AND a.deleted_at IS NULL AND g.deleted_at IS NULL AND (" + strings.Join(terms, " OR ") + "))"
}

const videoRelayScopedChargeEligibleSQL = `( ` + videoRelayRefundRiskSQL + ` OR (sent_at IS NOT NULL AND (billing_state='charged' OR (billing_state='refunded' AND failure_reason='upstream_failed'))))`

func scopedVideoChargeFilter(ctx context.Context, args *[]any) string {
	if adminaccess.RestrictedFromContext(ctx) == nil {
		return videoRelayRefundRiskSQL
	}
	return videoRelayScopedChargeEligibleSQL + " AND " + scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", args)
}
func (r *videoRelayRepository) GetScopedVideoTask(ctx context.Context, taskID string, hideCharge bool) (*service.ScopedVideoTaskRow, error) {
	args := []any{taskID, hideCharge}
	scope := scopedVideoTaskPredicate(ctx, "t", "video_tasks.read", &args)
	chargeScope := scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", &args)
	row := &service.ScopedVideoTaskRow{}
	task := &service.VideoRelayTask{}
	var statusIDs, evidence, reviewRaw, checkFlags []byte
	var checkState string
	var canNetReview bool
	var risk bool
	var storageError *string
	err := r.db.QueryRowContext(ctx, `SELECT t.task_id,t.account_id,t.group_id,t.model,t.upstream_model,t.seconds,t.resolution,
 t.upstream_task_id,t.upstream_request_id,t.status,t.billing_state,`+videoRelayAdminDisplayStatusSQL+`,t.progress,t.hold_amount::text,t.charged_amount::text,t.created_at,t.settled_at,t.sent_at,t.failure_reason,t.error_message,t.upstream_cost,
 COALESCE((SELECT a.name FROM accounts a WHERE a.id=t.account_id),''),COALESCE((SELECT g.name FROM groups g WHERE g.id=t.group_id),''),
 t.upstream_status_ids,`+videoRelayRefundRiskSQL+`,CASE WHEN NOT $2 AND `+videoRelayScopedChargeEligibleSQL+` AND `+videoRelayChargeEvidenceCompatibleSQL+` THEN upstream_charge_check ELSE NULL END,
 t.storage_state,t.storage_due_at,t.storage_size,t.storage_attempts,t.storage_error,COALESCE(t.storage_version<>'',false),
 `+videoRelayAdminRetentionSQL+`, `+videoRelayAdminExpiredSQL+`, `+videoRelayBillingListFields+`,
 CASE WHEN NOT $2 AND `+videoRelaySettlementSummaryValidSQL+` THEN billing_reconciliation END,
 CASE WHEN NOT $2 AND `+videoRelayManualReviewValidSQL+` THEN billing_review END,
 CASE WHEN NOT $2 THEN `+videoRelayBillingCheckStateSQL+` ELSE 'not_due' END,
 COALESCE(NOT $2 AND `+videoRelayNetEligibleSQL+` AND `+chargeScope+`,false),
 t.upstream_cost::text, CASE WHEN NOT $2 THEN `+videoRelayBillingFlagsSQL+` ELSE '[]'::jsonb END
 FROM video_relay_tasks t WHERE t.task_id=$1 AND `+scope, args...).Scan(&row.TaskID, &row.AccountID, &row.GroupID, &row.Model, &row.UpstreamModel, &row.Seconds, &row.Resolution,
		&task.UpstreamTaskID, &task.UpstreamRequestID, &task.Status, &task.BillingState, &row.Status, &row.Progress, &task.HoldAmountText, &task.ChargedAmountText, &row.CreatedAt, &row.SettledAt, &task.SentAt, &task.FailureReason, &task.ErrorMessage, &row.UpstreamCost, &row.AccountName, &row.GroupName, &statusIDs, &risk, &evidence, &row.StorageState, &row.StorageDueAt, &row.StorageSize, &row.StorageAttempts, &storageError, &row.StorageVersioned, &row.RetentionExpiresAt, &row.StorageExpired, &task.BillingSnapshotPresent, &task.BillingCompletionObservedAt, &task.BillingBasis, &task.BillingReferenceSeconds, &task.BillingReconciliationRaw, &reviewRaw, &checkState, &canNetReview, &task.UpstreamCostText, &checkFlags)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrVideoRelayNotFound
	}
	if err != nil {
		return nil, err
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
