package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const videoRelayTrackingEligibleSQL = `(billing_state='held' OR (
	billing_state='refunded' AND sent_at IS NOT NULL AND settled_at IS NOT NULL
	AND failure_reason IN ('unconfirmed_unresolvable', 'api_key_deleted', 'user_deleted')
	AND NOT ` + videoRelayTrustedTaskIDSQL + `))`

// A held task carries the source check from the same statement that assigns
// its lease. Actual settlement still checks the sources under their row locks.
const videoRelayTrackingRemovalSQL = `
	CASE
		WHEN video_relay_tasks.billing_state <> 'held' THEN ''
		WHEN NOT EXISTS (SELECT 1 FROM users u WHERE u.id=COALESCE(video_relay_tasks.payer_id,video_relay_tasks.user_id) AND u.deleted_at IS NULL) THEN 'user_deleted'
		WHEN video_relay_tasks.payer_id<>video_relay_tasks.user_id AND video_relay_tasks.sent_at IS NOT NULL
			THEN CASE WHEN NOT EXISTS (SELECT 1 FROM accounts a WHERE a.id=video_relay_tasks.account_id AND a.deleted_at IS NULL) THEN 'account_deleted' ELSE '' END
		WHEN NOT EXISTS (SELECT 1 FROM users u WHERE u.id=video_relay_tasks.user_id AND u.deleted_at IS NULL) THEN 'user_deleted'
		WHEN NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.id=video_relay_tasks.api_key_id AND k.deleted_at IS NULL) THEN 'api_key_deleted'
		WHEN NOT EXISTS (SELECT 1 FROM accounts a WHERE a.id=video_relay_tasks.account_id AND a.deleted_at IS NULL) THEN 'account_deleted'
		ELSE ''
	END`

func (r *videoRelayRepository) ClaimDue(ctx context.Context) (*service.VideoRelayTask, error) {
	var sourceRemoval string
	task, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, `
		UPDATE video_relay_tasks
		SET next_check_at=clock_timestamp()+interval '2 minutes'
		WHERE task_id=(
			SELECT task_id FROM video_relay_tasks
			WHERE next_check_at IS NOT NULL AND next_check_at <= statement_timestamp()
				AND queued_payload IS NULL AND `+videoRelayTrackingEligibleSQL+`
			ORDER BY next_check_at,task_id
			LIMIT 1 FOR UPDATE SKIP LOCKED
		) RETURNING `+videoRelayColumns+`,`+videoRelayTrackingRemovalSQL), &sourceRemoval)
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task.TrackingSourceRemoval = sourceRemoval
	task.TrackingLease = task.NextCheckAt
	task.TrackingStartedAt = task.NextCheckAt.Add(-service.VideoRelayTrackingLease)
	return task, nil
}

func lockObservedVideoRelayTask(ctx context.Context, tx *sql.Tx, expected *service.VideoRelayTask) (*service.VideoRelayTask, time.Time, error) {
	var now time.Time
	var pending bool
	current, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		WITH locked AS MATERIALIZED (
			SELECT `+videoRelayColumns+`, queued_payload IS NOT NULL FROM video_relay_tasks WHERE task_id=$1 FOR UPDATE
		)
		SELECT locked.*,clock_timestamp() FROM locked`, expected.TaskID), &pending, &now)
	if err != nil {
		return nil, time.Time{}, err
	}
	current.QueuePending = pending
	if expected.TrackingLease != nil {
		if current.NextCheckAt == nil || !current.NextCheckAt.Equal(*expected.TrackingLease) ||
			!now.Before(*expected.TrackingLease) {
			return current, now, service.ErrVideoRelayLeaseLost
		}
		current.TrackingLease = expected.TrackingLease
		current.TrackingStartedAt = expected.TrackingStartedAt
	}
	return current, now, nil
}

func (r *videoRelayRepository) FinishClaim(ctx context.Context, claim *service.VideoRelayTask, finish service.VideoRelayTrackingFinish) (*service.VideoRelayTask, error) {
	if claim.TrackingLease == nil {
		return nil, service.ErrVideoRelayLeaseLost
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	current, now, err := lockObservedVideoRelayTask(ctx, tx, claim)
	if err != nil {
		return current, err
	}
	next := service.VideoRelayNextCheck(current, claim.TrackingStartedAt, now, finish.Retry)
	var reconciliation any
	if current.BillingPending() {
		if finish.Reconciliation != nil && (!bytes.Equal(current.BillingSnapshotRaw, claim.BillingSnapshotRaw) || !bytes.Equal(current.BillingReconciliationRaw, claim.BillingReconciliationRaw)) {
			return current, service.ErrVideoRelayLeaseLost
		}
		raw, e := service.MergeVideoRelayReconcileFinish(current, finish.Reconciliation)
		if e != nil {
			return current, e
		}
		if finish.Reconciliation != nil {
			reconciliation = string(raw)
		}
		delay := 30 * time.Second
		if state, e := current.ReadReconciliation(); e == nil && state.LogAttempts >= 2 {
			delay = 60 * time.Second
		}
		target := now.Add(delay)
		deadline := current.BillingCompletionObservedAt.Add(service.VideoRelayBillingWindow)
		if deadline.Before(target) {
			target = deadline
		}
		if !target.After(now) {
			target = now
		}
		next = &target
	}
	if current.CanTrackRefund() && finish.AccountRemoved {
		next = nil
	}
	var id, taskID any
	if current.BillingState == service.VideoRelayHeld && !current.BillingPending() &&
		current.UpstreamTaskID == claim.UpstreamTaskID && service.ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) &&
		(finish.Status == service.VideoRelayStatusQueued || finish.Status == service.VideoRelayStatusInProgress) {
		current.Status, current.Progress = finish.Status, finish.Progress
		id, taskID = videoRelayStatusIDArgs(current.UpstreamTaskID, finish.StatusIDObservation)
	}
	var diagnostic any
	if current.BillingState == service.VideoRelayHeld && current.BillingCompletionObservedAt == nil &&
		current.UpstreamTaskID == claim.UpstreamTaskID && finish.UpstreamDiagnostic != "" {
		diagnostic = finish.UpstreamDiagnostic
	}
	// Keep the original lease in the UPDATE predicate as well. A delayed
	// statement can't commit progress after its lease expires.
	updated, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks
		SET upstream_diagnostic=COALESCE($9::text,upstream_diagnostic),next_check_at=$2,status=$3,progress=$4,billing_reconciliation=COALESCE($8::jsonb,billing_reconciliation),
			upstream_status_ids=`+videoRelayMergeStatusIDsSQL("$6", "$7")+`,
			updated_at=CASE WHEN status<>$3 OR progress<>$4 THEN clock_timestamp() ELSE updated_at END
		WHERE task_id=$1 AND next_check_at=$5 AND next_check_at>clock_timestamp()
		RETURNING `+videoRelayColumns, current.TaskID, next, current.Status, current.Progress, claim.TrackingLease, id, taskID, reconciliation, diagnostic))
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return current, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		return current, err
	}
	if err := tx.Commit(); err != nil {
		return current, err
	}
	return updated, nil
}

func lockVideoRelayBillingSources(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask, readChargeFields bool) (service.VideoRelayBillingSources, string, error) {
	var sources service.VideoRelayBillingSources
	sources.User.ID = task.UserID
	if task.IsEnterpriseMember() {
		sources.User.EnterpriseID = task.PayerID
	}
	sources.Key.ID = task.APIKeyID
	sources.Account.ID = task.AccountID

	var deleted bool
	var notifyEmails string
	userFields := `deleted_at IS NOT NULL`
	userDest := []any{&deleted}
	if readChargeFields && !task.IsEnterpriseMember() {
		userFields += `,COALESCE(enterprise_id,0),email,COALESCE(username,''),balance,total_recharged,balance_notify_enabled,
			balance_notify_threshold_type,balance_notify_threshold,balance_notify_extra_emails`
		userDest = append(userDest, &sources.User.EnterpriseID, &sources.User.Email, &sources.User.Username, &sources.User.Balance,
			&sources.User.TotalRecharged, &sources.User.BalanceNotifyEnabled, &sources.User.BalanceNotifyThresholdType,
			&sources.User.BalanceNotifyThreshold, &notifyEmails)
	}
	// Company payments already serialize on the wallet. A brief wait here
	// avoids postponing a completed video for an entire tracking interval.
	walletLock := " FOR NO KEY UPDATE NOWAIT"
	if task.IsEnterpriseMember() {
		walletLock = " FOR NO KEY UPDATE"
	}
	err := tx.QueryRowContext(ctx, `SELECT `+userFields+`
		FROM users WHERE id=$1`+walletLock, task.BalancePayerID()).Scan(userDest...)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return sources, "", service.ErrUserNotFound
	case err != nil:
		return sources, "", err
	case deleted:
		return sources, service.VideoRelayUserDeleted, nil
	}
	if readChargeFields && !task.IsEnterpriseMember() {
		sources.User.BalanceNotifyExtraEmails = service.ParseNotifyEmails(notifyEmails)
	}

	keyFields := `deleted_at IS NOT NULL,user_id`
	keyDest := []any{&deleted, &sources.Key.UserID}
	if readChargeFields {
		keyFields += `,quota,rate_limit_5h,rate_limit_1d,rate_limit_7d`
		keyDest = append(keyDest, &sources.Key.Quota, &sources.Key.RateLimit5h,
			&sources.Key.RateLimit1d, &sources.Key.RateLimit7d)
	}
	err = tx.QueryRowContext(ctx, `SELECT `+keyFields+`
		FROM api_keys WHERE id=$1 FOR NO KEY UPDATE NOWAIT`, task.APIKeyID).Scan(keyDest...)
	switch {
	case errors.Is(err, sql.ErrNoRows), err == nil && deleted:
		if task.IsEnterpriseMember() && task.SentAt != nil {
			sources.KeyDeleted = true
			sources.Key.UserID = task.UserID
		} else {
			return sources, service.VideoRelayAPIKeyDeleted, nil
		}
	case err != nil:
		return sources, "", err
	}
	if sources.Key.UserID != task.UserID {
		return sources, "", errors.New("video task original key owner mismatch")
	}

	var extra []byte
	accountFields := `deleted_at IS NOT NULL`
	accountDest := []any{&deleted}
	if readChargeFields {
		accountFields += `,name,platform,type,rate_multiplier,extra`
		accountDest = append(accountDest, &sources.Account.Name, &sources.Account.Platform,
			&sources.Account.Type, &sources.Account.RateMultiplier, &extra)
	}
	err = tx.QueryRowContext(ctx, `SELECT `+accountFields+`
		FROM accounts WHERE id=$1 FOR NO KEY UPDATE NOWAIT`, task.AccountID).Scan(accountDest...)
	switch {
	case errors.Is(err, sql.ErrNoRows), err == nil && deleted:
		return sources, service.VideoRelayAccountDeleted, nil
	case err != nil:
		return sources, "", err
	}
	if len(extra) > 0 {
		err = json.Unmarshal(extra, &sources.Account.Extra)
	}
	return sources, "", err
}

func refundDeletedVideoRelayUser(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask) (*float64, error) {
	if task.HoldAmount <= 0 {
		return nil, nil
	}
	var hold any = task.HoldAmount
	if task.HasDynamicBilling() {
		hold = task.HoldAmountText
	}
	var balance float64
	err := tx.QueryRowContext(ctx, `
		UPDATE users SET balance=balance+$1,frozen_balance=frozen_balance-$1,updated_at=NOW()
		WHERE id=$2 AND deleted_at IS NOT NULL AND frozen_balance >= $1
		RETURNING balance`, hold, task.UserID).Scan(&balance)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("deleted video user has insufficient frozen funds")
	}
	if err != nil {
		return nil, err
	}
	return &balance, nil
}

// A later tracking update may supply a contradictory reliable number. The
// management projection ignores stale evidence without changing tracking or
// rewriting the old stored record. Count and rows use exactly the same risk.
const videoRelayChargeEvidenceCompatibleSQL = `
	(upstream_request_id='' OR (octet_length(upstream_request_id)<=128
		AND position(chr(65533) in upstream_request_id)=0))
	AND (
		(upstream_request_id<>'' AND upstream_request_id=upstream_charge_check->>'request_id')
		OR (` + videoRelayTrustedTaskIDSQL + ` AND upstream_task_id=upstream_charge_check->>'task_id')
	)
	AND (upstream_request_id='' OR COALESCE(upstream_charge_check->>'request_id','')=''
		OR upstream_request_id=upstream_charge_check->>'request_id')
	AND (NOT ` + videoRelayTrustedTaskIDSQL + ` OR COALESCE(upstream_charge_check->>'task_id','')=''
		OR upstream_task_id=upstream_charge_check->>'task_id')`

const videoRelayAdminDisplayStatusSQL = `CASE
 WHEN billing_state='charged' THEN 'completed'
 WHEN billing_state='refunded' THEN 'failed'
 WHEN sent_at IS NOT NULL AND NOT ` + videoRelayTrustedTaskIDSQL + ` THEN 'confirmation'
 ELSE 'processing' END`
const videoRelayAdminRetentionSQL = `CASE WHEN storage_state IS NOT NULL AND settled_at IS NOT NULL THEN floor(EXTRACT(EPOCH FROM settled_at+interval '168 hours'))::bigint END`
const videoRelayAdminExpiredSQL = `COALESCE(storage_state IS NOT NULL AND settled_at+interval '168 hours'<=now(),false)`

const videoTaskPendingSQL = "billing_state='held' AND status='submitting' AND sent_at IS NULL AND upstream_task_id='' AND upstream_request_id=''"

var videoRelayAdminProjectionSQL = `
	WITH observed AS (
		SELECT task_id,user_id,group_id,account_id,model,upstream_model,seconds,resolution,hold_amount,charged_amount,upstream_cost,` + videoRelayBillingListFields + `,
            progress,api_key_id,sent_at,updated_at,status AS generation_status,error_message,failure_reason AS raw_failure_reason,
            upstream_diagnostic IS NOT NULL AS has_upstream_diagnostic, /* diagnostic_projection */
            CASE WHEN NOT $5 AND ` + videoRelaySettlementSummaryValidSQL + ` THEN billing_reconciliation END AS billing_evidence,
            CASE WHEN NOT $5 AND ` + videoRelayManualReviewValidSQL + ` THEN billing_review END AS billing_review,
            CASE WHEN NOT $5 THEN ` + videoRelayBillingCheckStateSQL + ` ELSE 'not_due' END AS check_state,
            CASE WHEN NOT $5 THEN ` + videoRelayBillingFlagsSQL + ` ELSE '[]'::jsonb END AS check_flags,
            COALESCE((NOT $5 AND ` + videoRelayNetEligibleSQL + `),false) AS can_net_review,
            upstream_task_id AS raw_task_id,upstream_request_id, (queued_payload IS NOT NULL) AS queue_pending,
            (queued_payload IS NOT NULL AND created_at>now()-interval '10 minutes') AS queue_active,
			` + videoRelayAdminDisplayStatusSQL + ` AS display_status,
			billing_state,
			CASE WHEN failure_reason IN ('not_sent','upstream_rejected','upstream_failed','unconfirmed_unresolvable',
				'tracking_expired','account_deleted','api_key_deleted','user_deleted') THEN failure_reason ELSE '' END AS failure_reason,
			CASE WHEN ` + videoRelayTrustedTaskIDSQL + ` THEN upstream_task_id ELSE '' END AS upstream_task_id,
			upstream_status_ids,created_at,settled_at,storage_state,storage_due_at,storage_size,storage_attempts,storage_error,
			COALESCE(storage_version<>'',false) AS storage_versioned,
			` + videoRelayAdminRetentionSQL + ` AS retention_expires_at,
			` + videoRelayAdminExpiredSQL + ` AS storage_expired,
			` + videoRelayRefundRiskSQL + ` AS original_risk,
			CASE WHEN NOT $5 AND /* evidence_scope */ AND ` + videoRelayChargeEvidenceCompatibleSQL + `
				THEN upstream_charge_check ELSE NULL END AS charge_check
		FROM video_relay_tasks WHERE ($1::bigint=0 OR user_id=$1) AND ($2='' OR task_id=$2)`

const videoRelayAdminProjectionEndSQL = `
	), projected AS (
		SELECT observed.*,original_risk AND NOT COALESCE(charge_check->>'quota'='0',false) AS risk FROM observed
	)
`

const videoRelayAdminFilterSQL = ` WHERE ($3='' OR p.display_status=$3) AND (NOT $4 OR p.risk) AND ($6='' OR p.check_state=$6 OR p.check_flags ? $6)`

func (r *videoRelayRepository) ListAdmin(ctx context.Context, filter service.VideoRelayAdminFilter, offset, limit int) ([]service.VideoRelayAdminRow, int64, error) {
	args := []any{filter.UserID, filter.TaskID, filter.Status, filter.RiskOnly, filter.HideChargeCheck, filter.BillingCheck}
	projection := strings.Replace(videoRelayAdminProjectionSQL, "/* diagnostic_projection */", "NULL::text AS diagnostic_body,", 1)
	if filter.IncludeUpstreamDiagnostic {
		if !service.ValidVideoRelayTaskID(filter.TaskID) || offset != 0 || limit != 20 {
			return nil, 0, errors.New("invalid diagnostic detail query")
		}
		projection = strings.Replace(videoRelayAdminProjectionSQL, "/* diagnostic_projection */", "upstream_diagnostic AS diagnostic_body,", 1)
	}
	eligible := videoRelayRefundRiskSQL
	if adminaccess.GlobalVideo(ctx) && !filter.HideChargeCheck {
		// Preserve evidence previously visible under a separate task grant.
		access := scopedVideoTaskPredicate(ctx, "video_relay_tasks", "video_tasks.read", &args)
		eligible = "(" + videoRelayRefundRiskSQL + " OR (" + videoRelayScopedChargeEligibleSQL + " AND " + access + "))"
	}
	projection = strings.Replace(projection, "/* evidence_scope */", eligible, 1)
	add := func(predicate string, v any) { args = append(args, v); projection += fmt.Sprintf(predicate, len(args)) }
	if filter.SendState == "pending" {
		projection += " AND " + videoTaskPendingSQL
	}
	if filter.AccountID != 0 {
		add(" AND account_id=$%d", filter.AccountID)
	}
	if filter.GroupID != 0 {
		add(" AND group_id=$%d", filter.GroupID)
	}
	if filter.APIKeyID != 0 {
		add(" AND api_key_id=$%d", filter.APIKeyID)
	}
	if filter.Model != "" {
		add(" AND model=$%d", filter.Model)
	}
	if filter.BillingState != "" {
		add(" AND billing_state=$%d", filter.BillingState)
	}
	if filter.FailureReason != "" {
		add(" AND failure_reason=$%d", filter.FailureReason)
	}
	if filter.StartAt != nil {
		add(" AND created_at >= $%d", *filter.StartAt)
	}
	if filter.EndAt != nil {
		add(" AND created_at < $%d", *filter.EndAt)
	}
	projection += videoRelayAdminProjectionEndSQL
	pagination := fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	rows, err := r.db.QueryContext(ctx, projection+`
		SELECT p.task_id,p.user_id,p.group_id,p.account_id,p.model,p.upstream_model,p.seconds,p.resolution,p.hold_amount::text,p.charged_amount::text,p.upstream_cost,
			p.display_status,p.billing_state,p.failure_reason,p.upstream_task_id,p.created_at,p.settled_at,p.risk,p.charge_check,
			CASE WHEN p.billing_state='charged' AND p.upstream_cost IS NOT NULL
			THEN COALESCE(p.charged_amount,p.hold_amount)-p.upstream_cost ELSE NULL END,
			COALESCE(u.email,''),COALESCE(u.username,''),COALESCE(a.name,''),
			COALESCE(a.deleted_at IS NOT NULL,false),COALESCE(g.name,''),
			p.storage_state,p.storage_due_at,p.storage_size,p.storage_attempts,p.storage_error,p.storage_versioned,p.retention_expires_at,p.storage_expired,p.upstream_status_ids,
            p.has_upstream_diagnostic,p.diagnostic_body,p.progress,p.api_key_id::text,p.sent_at,p.updated_at,p.generation_status,p.error_message,p.raw_failure_reason,p.raw_task_id,p.upstream_request_id,p.queue_pending,p.queue_active,p.dynamic_billing,p.billing_completion_observed_at,p.billing_basis,p.billing_reference_seconds,p.billing_evidence,p.billing_review,p.check_state,p.can_net_review,p.upstream_cost::text,p.check_flags
		FROM (SELECT p.* FROM projected p`+videoRelayAdminFilterSQL+`
			ORDER BY p.created_at DESC,p.task_id DESC`+pagination+`) p
		LEFT JOIN users u ON u.id=p.user_id AND u.deleted_at IS NULL
		LEFT JOIN accounts a ON a.id=p.account_id
		LEFT JOIN groups g ON g.id=p.group_id
		ORDER BY p.created_at DESC,p.task_id DESC`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]service.VideoRelayAdminRow, 0, limit)
	for rows.Next() {
		var item service.VideoRelayAdminRow
		var chargeCheck, statusIDs, reviewRaw, checkFlags []byte
		var checkState string
		var canNetReview bool
		var task service.VideoRelayTask
		var queueActive bool
		var diagnostic sql.NullString
		err := rows.Scan(&item.TaskID, &item.UserID, &item.GroupID, &item.AccountID, &item.Model, &item.UpstreamModel,
			&item.Seconds, &item.Resolution, &task.HoldAmountText, &task.ChargedAmountText, &item.UpstreamCost, &item.Status, &item.BillingState, &item.FailureReason,
			&item.UpstreamTaskID, &item.CreatedAt, &item.SettledAt, &item.Risk, &chargeCheck, &item.Profit, &item.UserEmail, &item.UserName, &item.AccountName, &item.AccountDeleted, &item.GroupName,
			&item.StorageState, &item.StorageDueAt, &item.StorageSize, &item.StorageAttempts, &item.StorageError, &item.StorageVersioned, &item.RetentionExpiresAt, &item.StorageExpired, &statusIDs, &item.HasUpstreamDiagnostic, &diagnostic, &item.Progress, &item.APIKeyID, &item.SentAt, &item.UpdatedAt, &task.Status, &task.ErrorMessage, &task.FailureReason, &task.UpstreamTaskID, &task.UpstreamRequestID, &task.QueuePending, &queueActive, &task.BillingSnapshotPresent, &task.BillingCompletionObservedAt, &task.BillingBasis, &task.BillingReferenceSeconds, &task.BillingReconciliationRaw, &reviewRaw, &checkState, &canNetReview, &task.UpstreamCostText, &checkFlags)
		if err != nil {
			return nil, 0, err
		}
		if filter.IncludeUpstreamDiagnostic && diagnostic.Valid {
			item.UpstreamDiagnostic = service.DecodeVideoRelayUpstreamDiagnostic(diagnostic.String)
			item.UpstreamDiagnosticUnreadable = item.UpstreamDiagnostic == nil
		}
		task.BillingState, task.SentAt = item.BillingState, item.SentAt
		if err := task.SetVideoRelayAmountTexts(); err != nil {
			return nil, 0, err
		}
		item.HoldAmount = task.HoldAmount
		item.Billing = service.VideoRelayCustomerBilling(&task)
		if !filter.HideChargeCheck {
			task.UpstreamCost = item.UpstreamCost
			task.UpstreamModel, task.Resolution, task.Seconds, task.SettledAt = item.UpstreamModel, item.Resolution, item.Seconds, item.SettledAt
			review := service.DecodeVideoRelayBillingReviewProjection(reviewRaw)
			item.BillingCheck = service.BuildVideoRelayBillingCheck(&task, review, checkState, checkFlags, false, canNetReview)
		}
		item.DisplayStage = service.VideoRelayDisplayStage(&task, queueActive)
		if item.BillingState == service.VideoRelayRefunded {
			item.FailureMessage = service.VideoRelayTaskFailureMessage(&task)
		}
		evidence, err := decodeVideoRelayChargeEvidence(chargeCheck)
		if err != nil {
			return nil, 0, err
		}
		item.UpstreamChargeCheck = evidence.Summary()
		if len(statusIDs) != 0 {
			if err := json.Unmarshal(statusIDs, &item.UpstreamStatusIDs); err != nil {
				return nil, 0, err
			}
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(result) < limit && (offset == 0 || len(result) > 0) {
		return result, int64(offset + len(result)), nil
	}
	var total int64
	err = r.db.QueryRowContext(ctx, projection+
		"SELECT count(*) FROM projected p"+videoRelayAdminFilterSQL, args...).Scan(&total)
	return result, total, err
}
