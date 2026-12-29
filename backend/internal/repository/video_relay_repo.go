package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const videoRelayColumns = `task_id, user_id, api_key_id, group_id, account_id,
	model, upstream_model, seconds, resolution, total_cost::text AS total_cost, hold_amount::text AS hold_amount, rate_multiplier,
	upstream_site_fingerprint, upstream_credential_fingerprint, upstream_route_fingerprint,
	upstream_task_id, upstream_request_id, status, billing_state, progress, error_message, failure_reason,
	sent_at, last_lookup_at, created_at, updated_at, settled_at, next_check_at, upstream_cost, charged_amount::text AS charged_amount, billing_snapshot, billing_completion_observed_at, billing_reconciliation, partner_site_id, partner_purchase_rate, COALESCE(payer_id,0)`

const videoRelayTrustedTaskIDSQL = `(upstream_task_id COLLATE "C" ~ '^[A-Za-z0-9_.-]{1,128}$' AND upstream_task_id ~ '[^.]')`

// Merge each independent response field into its own bounded history, using
// the row's current value in the original UPDATE, never a stale task snapshot.
// The arguments are internal SQL placeholders, not user input.
func videoRelayMergeStatusIDsSQL(id, taskID string) string {
	return fmt.Sprintf(`CASE WHEN %[1]s::text IS NULL AND %[2]s::text IS NULL THEN upstream_status_ids
		ELSE COALESCE(upstream_status_ids,'{}'::jsonb)
			|| CASE WHEN %[1]s::text IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('id',jsonb_build_object(
				'first',COALESCE(upstream_status_ids->'id'->>'first',%[1]s::text),'latest',%[1]s::text)) END
			|| CASE WHEN %[2]s::text IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('task_id',jsonb_build_object(
				'first',COALESCE(upstream_status_ids->'task_id'->>'first',%[2]s::text),'latest',%[2]s::text)) END
		END`, id, taskID)
}

// Only valid, non-authoritative identifiers can occupy these four slots.
// The authoritative ID and the observation's eligibility are checked by the
// caller's existing status/settlement predicates.
func videoRelayStatusIDArgs(original string, observation *service.VideoRelayStatusIDObservation) (id, taskID any) {
	if observation != nil && service.ValidVideoRelayUpstreamTaskID(original) {
		if observation.ID != original && service.ValidVideoRelayUpstreamTaskID(observation.ID) {
			id = observation.ID
		}
		if observation.TaskID != original && service.ValidVideoRelayUpstreamTaskID(observation.TaskID) {
			taskID = observation.TaskID
		}
	}
	return id, taskID
}

const videoRelayUnresolvedSendSQL = `sent_at IS NOT NULL AND NOT ` + videoRelayTrustedTaskIDSQL + `
	AND failure_reason <> 'not_sent'`
const videoRelayActualGateSQL = videoRelayUnresolvedSendSQL + `
	AND NOT (status='failed' AND billing_state='refunded' AND failure_reason='upstream_rejected')`

const videoRelayLookupInterval = 15 * time.Second

const (
	videoRelayInlineRowLimit    = 64 * 1024 * 1024
	videoRelayInlineQueueLimit  = 128 * 1024 * 1024
	videoRelayInlineGlobalLimit = 256 * 1024 * 1024
)

type videoRelayRepository struct {
	db      *sql.DB
	billing usageBillingRepository
}

func NewVideoRelayRepository(db *sql.DB) service.VideoRelayRepository {
	return &videoRelayRepository{db: db, billing: usageBillingRepository{db: db}}
}

func scanVideoRelayTask(row interface{ Scan(...any) error }, additional ...any) (*service.VideoRelayTask, error) {
	task := &service.VideoRelayTask{}
	fields := []any{
		&task.TaskID, &task.UserID, &task.APIKeyID, &task.GroupID, &task.AccountID,
		&task.Model, &task.UpstreamModel, &task.Seconds, &task.Resolution, &task.TotalCostText, &task.HoldAmountText, &task.RateMultiplier,
		&task.SiteFingerprint, &task.CredentialFingerprint, &task.RouteFingerprint,
		&task.UpstreamTaskID, &task.UpstreamRequestID, &task.Status, &task.BillingState, &task.Progress, &task.ErrorMessage, &task.FailureReason,
		&task.SentAt, &task.LastLookupAt, &task.CreatedAt, &task.UpdatedAt, &task.SettledAt, &task.NextCheckAt, &task.UpstreamCost, &task.ChargedAmountText, &task.BillingSnapshotRaw, &task.BillingCompletionObservedAt, &task.BillingReconciliationRaw, &task.PartnerSiteID, &task.PartnerPurchaseRate, &task.PayerID,
	}
	err := row.Scan(append(fields, additional...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrVideoRelayNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := task.SetVideoRelayAmountTexts(); err != nil {
		return nil, err
	}
	return task, nil
}

func (r *videoRelayRepository) Reserve(ctx context.Context, task *service.VideoRelayTask) error {
	inlineSize := int64(len(task.QueuedInlinePayload))
	if inlineSize > videoRelayInlineRowLimit || inlineSize > 0 && len(task.QueuedPayload) == 0 {
		return errors.New("invalid queued video inline payload size")
	}
	var txOptions *sql.TxOptions
	if inlineSize > 0 {
		// Count after acquiring the non-blocking global lock must observe the
		// latest committed admission, even when the DB default isolation differs.
		txOptions = &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	}
	tx, err := r.db.BeginTx(ctx, txOptions)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if task.QueuedPayload != nil {
		if len(task.QueuedPayload) == 0 || len(task.QueuedPayload) > 65536 {
			return errors.New("invalid queued video payload size")
		}
		if err := lockVideoRelaySiteCredential(ctx, tx, task); err != nil {
			return err
		}
		var total, personal int
		var blocked bool
		countSQL := `SELECT count(*), count(*) FILTER (WHERE user_id=$3),
			EXISTS (SELECT 1 FROM video_relay_tasks WHERE upstream_site_fingerprint=$1
			AND upstream_credential_fingerprint=$2 AND billing_state<>'held' AND ` + videoRelayActualGateSQL + `)`
		var queueBytes, globalBytes int64
		fields := []any{&total, &personal, &blocked}
		if inlineSize > 0 {
			var acquired bool
			err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('video-relay-inline-global-v1',0))`).Scan(&acquired)
			if err != nil {
				return err
			}
			if !acquired {
				return service.ErrVideoRelayInlineCapacity
			}
			countSQL += `,COALESCE(sum(octet_length(queued_inline_payload)),0),
				(SELECT COALESCE(sum(octet_length(queued_inline_payload)),0) FROM video_relay_tasks
				WHERE queued_inline_payload IS NOT NULL AND queued_payload IS NOT NULL)`
			fields = append(fields, &queueBytes, &globalBytes)
		}
		countSQL += ` FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND upstream_credential_fingerprint=$2 AND queued_payload IS NOT NULL`
		err := tx.QueryRowContext(ctx, countSQL, task.SiteFingerprint, task.CredentialFingerprint, task.UserID).Scan(fields...)
		if err != nil {
			return err
		}
		if inlineSize > 0 && globalBytes > videoRelayInlineGlobalLimit-inlineSize {
			return service.ErrVideoRelayInlineCapacity
		}
		if total >= 100 || task.QueueUserLimit > 0 && personal >= task.QueueUserLimit || blocked ||
			inlineSize > 0 && queueBytes > videoRelayInlineQueueLimit-inlineSize {
			return service.ErrVideoRelayQueueUnavailable
		}
	}
	// Keep the small/legacy transaction order. For inline orders, write the
	// large value first to avoid holding the balance lock during its transfer.
	if inlineSize == 0 {
		if err := reserveVideoRelayFunds(ctx, tx, task); err != nil {
			return err
		}
	}
	var payload, inline, snapshot any
	if task.HasDynamicBilling() {
		snapshot = string(task.BillingSnapshotRaw)
	}
	if task.QueuedPayload != nil {
		payload = task.QueuedPayload
	}
	if inlineSize > 0 {
		inline = task.QueuedInlinePayload
	}
	created, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		INSERT INTO video_relay_tasks (
			task_id, user_id, api_key_id, group_id, account_id, model, upstream_model, seconds, resolution,
			total_cost, hold_amount, rate_multiplier, upstream_site_fingerprint,
			upstream_credential_fingerprint, upstream_route_fingerprint, upstream_cost, queued_payload, queued_inline_payload, billing_snapshot, partner_site_id, partner_purchase_rate, created_at, next_check_at, payer_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19::jsonb,$20,$21,
			CASE WHEN $17::bytea IS NULL THEN now() ELSE clock_timestamp() END,
			CASE WHEN $17::bytea IS NULL THEN now() ELSE NULL END, NULLIF($22,0))
		RETURNING `+videoRelayColumns, task.TaskID, task.UserID, task.APIKeyID, task.GroupID, task.AccountID,
		task.Model, task.UpstreamModel, task.Seconds, task.Resolution, task.TotalCost,
		task.HoldAmount, task.RateMultiplier, task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint, task.UpstreamCost, payload, inline, snapshot, task.PartnerSiteID, task.PartnerPurchaseRate, task.PayerID))
	if err != nil {
		return err
	}
	if inlineSize > 0 {
		if err := reserveVideoRelayFunds(ctx, tx, task); err != nil {
			return err // The new row and the original balance reservation roll back together.
		}
	}
	if err := tx.Commit(); err != nil {
		if task.QueuedPayload != nil && !videoRelayCommitRolledBack(err) {
			task.QuotaExceeded = task.IsEnterpriseMember()
			return fmt.Errorf("%w: %v", service.ErrVideoRelayReserveUncertain, err)
		}
		return err
	}
	created.QuotaExceeded = task.QuotaExceeded
	*task = *created
	return nil
}

func reserveVideoRelayFunds(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask) error {
	result, err := reserveUsageBillingBalance(ctx, tx, videoRelayAmount(task), true)
	if err != nil {
		return err
	}
	task.QuotaExceeded = result.QuotaExceeded
	// The reserve helper returns immediately for a zero amount. Preserve the
	// original free-order check and lock on the existing, non-deleted user.
	if task.HoldAmount == 0 && !task.IsEnterpriseMember() {
		return lockActiveVideoRelayUser(ctx, tx, task.UserID)
	}
	return nil
}

// A server-reported integrity/transaction rollback error proves that COMMIT
// did not succeed. Transport errors and generic cancellation do not.
func videoRelayCommitRolledBack(err error) bool {
	if errors.Is(err, sql.ErrTxDone) {
		return true
	}
	var pgErr *pq.Error
	return errors.As(err, &pgErr) && (pgErr.Code.Class() == "23" || pgErr.Code.Class() == "40" && pgErr.Code != "40003")
}

func videoRelayAmount(task *service.VideoRelayTask) *service.BatchImageBalanceHoldCommand {
	return &service.BatchImageBalanceHoldCommand{
		UserID: task.UserID, PayerID: task.PayerID, APIKeyID: task.APIKeyID, HoldAmount: task.HoldAmount, ActualAmount: task.HoldAmount,
	}
}

func (r *videoRelayRepository) Get(ctx context.Context, taskID string, userID, apiKeyID int64) (*service.VideoRelayTask, error) {
	return scanVideoRelayStorageTask(r.db.QueryRowContext(ctx, `SELECT `+videoRelayColumns+videoRelayStorageColumns+
		`,clock_timestamp() FROM video_relay_tasks WHERE task_id=$1 AND user_id=$2 AND api_key_id=$3`, taskID, userID, apiKeyID), false)
}

// This is the original management list risk predicate. It also gates the
// independent verification action; old submission and tracking never use it.
const videoRelayRefundRiskSQL = `(billing_state='refunded' AND sent_at IS NOT NULL AND failure_reason IN (
	'upstream_rejected','unconfirmed_unresolvable','tracking_expired','account_deleted','api_key_deleted','user_deleted'))`

func decodeVideoRelayChargeEvidence(raw []byte) (*service.VideoRelayChargeEvidence, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var evidence service.VideoRelayChargeEvidence
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return nil, err
	}
	return &evidence, nil
}

func (r *videoRelayRepository) GetAdminChargeCheck(ctx context.Context, taskID string) (*service.VideoRelayChargeSnapshot, error) {
	var raw []byte
	args := []any{taskID}
	filter := scopedVideoChargeFilter(ctx, &args)
	task, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, `SELECT `+videoRelayColumns+`,upstream_charge_check FROM video_relay_tasks t WHERE task_id=$1 AND `+filter, args...), &raw)
	if err != nil {
		return nil, err
	}
	evidence, err := decodeVideoRelayChargeEvidence(raw)
	if err != nil {
		return nil, err
	}
	return &service.VideoRelayChargeSnapshot{Task: task, Evidence: evidence, EvidenceJSON: raw}, nil
}

// One statement locks only the target during the conditional write, never
// during network I/O. The observed row is rechecked after a concurrent update.
// All proved identifiers are checked, not merely the matching identifier.
func (r *videoRelayRepository) SaveAdminChargeCheck(ctx context.Context, snapshot *service.VideoRelayChargeSnapshot, evidence *service.VideoRelayChargeEvidence) (*service.VideoRelayChargeEvidence, bool, error) {
	task := snapshot.Task
	var previous, next any
	if len(snapshot.EvidenceJSON) != 0 {
		previous = string(snapshot.EvidenceJSON)
	}
	var requestID, taskID string
	if evidence != nil {
		raw, err := json.Marshal(evidence)
		if err != nil {
			return nil, false, err
		}
		next = string(raw)
		requestID, taskID = evidence.RequestID, evidence.TaskID
	}
	var result []byte
	var conflict bool
	args := []any{task.TaskID, task.AccountID, task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint, task.SentAt, task.UpstreamRequestID, task.UpstreamTaskID, task.UpstreamModel, task.BillingState, task.FailureReason, previous, next, requestID, taskID, task.UserID, task.APIKeyID, task.GroupID}
	filter := scopedVideoChargeFilter(ctx, &args)
	err := r.db.QueryRowContext(ctx, `
		WITH observed AS MATERIALIZED (
			SELECT t.task_id,t.upstream_charge_check,
				($13::jsonb IS NOT NULL AND (
					($15<>'' AND EXISTS (
						SELECT 1 FROM video_relay_tasks other
						WHERE other.task_id<>t.task_id AND other.upstream_site_fingerprint=t.upstream_site_fingerprint
						  AND other.upstream_task_id<>'' AND other.upstream_task_id=$15
					)) OR ($14<>'' AND EXISTS (
						SELECT 1 FROM video_relay_tasks other
						WHERE other.task_id<>t.task_id AND other.upstream_site_fingerprint=t.upstream_site_fingerprint
						  AND other.upstream_credential_fingerprint=t.upstream_credential_fingerprint
						  AND other.sent_at IS NOT NULL AND other.upstream_request_id=$14
					))
				)) AS conflict
			FROM video_relay_tasks t
			WHERE t.task_id=$1 AND t.account_id=$2 AND t.upstream_site_fingerprint=$3
			  AND t.upstream_credential_fingerprint=$4 AND t.upstream_route_fingerprint=$5
			  AND t.sent_at IS NOT DISTINCT FROM $6::timestamptz
			  AND t.upstream_request_id=$7 AND t.upstream_task_id=$8 AND t.upstream_model=$9
			  AND t.billing_state=$10 AND t.failure_reason=$11
			  AND t.user_id=$16 AND t.api_key_id=$17 AND t.group_id=$18
			  AND t.upstream_charge_check IS NOT DISTINCT FROM $12::jsonb
			  AND `+filter+`
			FOR UPDATE OF t
		), saved AS (
			UPDATE video_relay_tasks t
			SET upstream_charge_check=CASE WHEN o.conflict THEN NULL ELSE $13::jsonb END
			FROM observed o WHERE t.task_id=o.task_id
			  AND (NOT o.conflict OR o.upstream_charge_check IS NOT NULL)
			RETURNING t.upstream_charge_check,o.conflict
		)
		SELECT upstream_charge_check,conflict FROM saved
		UNION ALL
		SELECT NULL::jsonb,true FROM observed WHERE conflict AND upstream_charge_check IS NULL`,
		args...).Scan(&result, &conflict)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, service.ErrVideoRelayChargeChanged
	}
	if err != nil {
		return nil, false, err
	}
	saved, err := decodeVideoRelayChargeEvidence(result)
	return saved, conflict, err
}

func lockVideoRelaySiteCredential(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('video-relay:' || $1 || ':' || $2, 0))`,
		task.SiteFingerprint, task.CredentialFingerprint)
	return err
}

func lockVideoRelayTask(ctx context.Context, tx *sql.Tx, id string) (*service.VideoRelayTask, error) {
	return scanVideoRelayTask(tx.QueryRowContext(ctx, `SELECT `+videoRelayColumns+
		` FROM video_relay_tasks WHERE task_id=$1 FOR UPDATE`, id))
}

func (r *videoRelayRepository) AcquireSend(ctx context.Context, task *service.VideoRelayTask) (*service.VideoRelayTask, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockVideoRelaySiteCredential(ctx, tx, task); err != nil {
		return nil, err
	}
	blocked, err := hasOtherVideoRelayUnresolvedSend(ctx, tx, task, false)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, service.ErrVideoRelaySendBlocked
	}
	sent, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks SET sent_at=clock_timestamp(), updated_at=clock_timestamp()
		WHERE task_id=$1 AND status='submitting' AND billing_state='held' AND sent_at IS NULL AND queued_payload IS NULL
		  AND upstream_site_fingerprint=$2 AND upstream_credential_fingerprint=$3 AND upstream_route_fingerprint=$4
          AND billing_snapshot IS NULL
		RETURNING `+videoRelayColumns, task.TaskID, task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint))
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, service.ErrVideoRelayNoSend
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return sent, nil
}

func hasOtherVideoRelayUnresolvedSend(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask, includeRejections bool) (bool, error) {
	predicate := videoRelayActualGateSQL
	if includeRejections {
		predicate = videoRelayUnresolvedSendSQL
	}
	var blocked bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM video_relay_tasks
		WHERE upstream_site_fingerprint=$1 AND upstream_credential_fingerprint=$2 AND task_id<>$3
		AND `+predicate+`)`, task.SiteFingerprint, task.CredentialFingerprint, task.TaskID).Scan(&blocked)
	return blocked, err
}

func sameVideoRelaySend(task, sent *service.VideoRelayTask) bool {
	return task.SentAt != nil && sent.SentAt != nil && task.SentAt.Equal(*sent.SentAt) &&
		task.RouteFingerprint == sent.RouteFingerprint && task.SiteFingerprint == sent.SiteFingerprint &&
		task.CredentialFingerprint == sent.CredentialFingerprint
}

func (r *videoRelayRepository) RecordSubmission(ctx context.Context, sent *service.VideoRelayTask, requestID, upstreamTaskID string) (*service.VideoRelayTask, error) {
	if upstreamTaskID != "" && !service.ValidVideoRelayUpstreamTaskID(upstreamTaskID) {
		return nil, errors.New("invalid upstream task ID")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := lockVideoRelayTask(ctx, tx, sent.TaskID)
	if err != nil {
		return nil, err
	}
	acceptsLateEvidence := current.BillingState == service.VideoRelayRefunded && isVideoRelayDeletionReason(current.FailureReason)
	if !sameVideoRelaySend(current, sent) || current.BillingState != service.VideoRelayHeld && !acceptsLateEvidence {
		return current, nil
	}
	if current.UpstreamRequestID != "" && requestID != "" && requestID != current.UpstreamRequestID ||
		service.ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) && upstreamTaskID != "" && upstreamTaskID != current.UpstreamTaskID {
		return current, errors.New("video submission evidence conflicts with stored identity")
	}
	if acceptsLateEvidence && (requestID == "" || requestID == current.UpstreamRequestID) &&
		(upstreamTaskID == "" || upstreamTaskID == current.UpstreamTaskID) {
		return current, nil
	}
	var initialSchedule *time.Time
	if sent.SentAt != nil && sent.NextCheckAt != nil && sent.NextCheckAt.Equal(sent.SentAt.Add(service.VideoRelaySendGrace)) {
		initialSchedule = sent.NextCheckAt
	}
	var opsDiagnostic sql.NullString
	updated, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks
		SET upstream_request_id=COALESCE(NULLIF($2, ''), upstream_request_id),
		    upstream_task_id=COALESCE(NULLIF($3, ''), upstream_task_id),
		    status=CASE
		        WHEN billing_state<>'held' THEN status
		        WHEN status='submitting' AND $3='' THEN 'unconfirmed'
		        WHEN status IN ('submitting','unconfirmed') AND $3<>'' THEN 'queued'
		        ELSE status
		    END,
		    next_check_at=CASE WHEN $3<>'' AND $4::timestamptz IS NOT NULL AND next_check_at=$4 THEN clock_timestamp() ELSE next_check_at END,
		    updated_at=clock_timestamp()
		WHERE task_id=$1 RETURNING `+videoRelayColumns+`, CASE WHEN billing_state='refunded' THEN upstream_diagnostic END`, current.TaskID, requestID, upstreamTaskID, initialSchedule), &opsDiagnostic)
	if err != nil {
		return current, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if acceptsLateEvidence {
		updated.LateSubmissionEvidenceApplied = true
		updated.OpsDiagnostic = opsDiagnostic.String
	}
	return updated, nil
}

func (r *videoRelayRepository) ClaimLookup(ctx context.Context, taskID string) (*service.VideoRelayTask, bool, error) {
	return r.claimVideoRelayLookup(ctx, &service.VideoRelayTask{TaskID: taskID})
}

func (r *videoRelayRepository) ClaimTrackingLookup(ctx context.Context, claim *service.VideoRelayTask) (*service.VideoRelayTask, bool, error) {
	if claim.TrackingLease == nil {
		return nil, false, service.ErrVideoRelayLeaseLost
	}
	return r.claimVideoRelayLookup(ctx, claim)
}

func (r *videoRelayRepository) claimVideoRelayLookup(ctx context.Context, expected *service.VideoRelayTask) (*service.VideoRelayTask, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	task, now, err := lockObservedVideoRelayTask(ctx, tx, expected)
	if err != nil {
		return task, false, err
	}
	if expected.TrackingLease != nil {
		point, _ := service.VideoRelayTrackingLookupPoints(task, now)
		if point.IsZero() {
			return task, false, nil
		}
		if last := task.LastLookupAt; last != nil && !last.Before(point) {
			terminal := task.BillingState == service.VideoRelayHeld &&
				point.Equal(task.SentAt.Add(service.VideoRelayConfirmationWindow))
			if !terminal || now.Sub(*last) < service.VideoRelayTrackingLease ||
				!last.Before(expected.TrackingStartedAt) {
				return task, false, nil
			}
		}
	} else {
		if !task.CanLookupSubmission() || now.Before(task.SentAt.Add(service.VideoRelaySendGrace)) {
			return task, false, nil
		}
		cutoff := task.SentAt.Add(service.VideoRelayConfirmationWindow)
		if last := task.LastLookupAt; last != nil && now.Sub(*last) < videoRelayLookupInterval {
			// The first lookup at or beyond the deadline may bypass the regular interval.
			if now.Before(cutoff) || !last.Before(cutoff) {
				return task, false, nil
			}
		}
	}
	ambiguous, err := hasOtherVideoRelayUnresolvedSend(ctx, tx, task, false)
	if err != nil || ambiguous {
		return task, false, err
	}
	ticket, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks SET last_lookup_at=$2, updated_at=$2
		WHERE task_id=$1 AND ($3::timestamptz IS NULL OR (next_check_at=$3 AND next_check_at>clock_timestamp()))
		RETURNING `+videoRelayColumns, task.TaskID, now, expected.TrackingLease))
	if errors.Is(err, service.ErrVideoRelayNotFound) && expected.TrackingLease != nil {
		return task, false, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		return task, false, err
	}
	if err := tx.Commit(); err != nil {
		return task, false, err
	}
	ticket.TrackingLease, ticket.TrackingStartedAt = expected.TrackingLease, expected.TrackingStartedAt
	return ticket, true, nil
}

func sameVideoRelayLookup(current, ticket *service.VideoRelayTask) bool {
	return sameVideoRelaySend(current, ticket) && current.UpstreamRequestID == ticket.UpstreamRequestID &&
		current.LastLookupAt != nil && ticket.LastLookupAt != nil && current.LastLookupAt.Equal(*ticket.LastLookupAt)
}

func (r *videoRelayRepository) ConfirmLookup(ctx context.Context, ticket *service.VideoRelayTask, collectionPath string, logs []service.VideoRelayChargeRecord) (*service.VideoRelayTask, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockVideoRelaySiteCredential(ctx, tx, ticket); err != nil {
		return nil, err
	}
	current, _, err := lockObservedVideoRelayTask(ctx, tx, ticket)
	if err != nil {
		return nil, err
	}
	lookupAllowed := current.CanLookupSubmission() || ticket.TrackingLease != nil && current.CanTrackRefund()
	if !lookupAllowed || !sameVideoRelayLookup(current, ticket) {
		return current, nil
	}
	candidate, err := videoRelayLookupCandidate(ctx, tx, current, collectionPath, logs)
	if err != nil || candidate == "" {
		return current, err
	}
	var opsDiagnostic sql.NullString
	updated, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks
		SET upstream_task_id=$2, updated_at=clock_timestamp(),
		    status=CASE WHEN billing_state='held' THEN 'queued' ELSE status END
		WHERE task_id=$1 AND ($3::timestamptz IS NULL OR (next_check_at=$3 AND next_check_at>clock_timestamp()))
		RETURNING `+videoRelayColumns+`, CASE WHEN billing_state='refunded' THEN upstream_diagnostic END`, current.TaskID, candidate, ticket.TrackingLease), &opsDiagnostic)
	if errors.Is(err, service.ErrVideoRelayNotFound) && ticket.TrackingLease != nil {
		return current, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		var pgError *pq.Error
		if errors.As(err, &pgError) && pgError.Constraint == "video_relay_tasks_site_task_uidx" {
			return current, nil
		}
		return current, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	updated.TrackingLease, updated.TrackingStartedAt = ticket.TrackingLease, ticket.TrackingStartedAt
	if current.BillingState == service.VideoRelayRefunded {
		updated.LateSubmissionEvidenceApplied = true
		updated.OpsDiagnostic = opsDiagnostic.String
	}
	return updated, nil
}

func videoRelayLookupCandidate(ctx context.Context, tx *sql.Tx, current *service.VideoRelayTask, collectionPath string, logs []service.VideoRelayChargeRecord) (string, error) {
	if len(logs) == 0 || len(logs) >= 1000 {
		return "", nil
	}
	exact := current.UpstreamRequestID != ""
	ambiguous, err := hasOtherVideoRelayUnresolvedSend(ctx, tx, current, !exact)
	if err != nil || ambiguous {
		return "", err
	}
	taskIDs := make([]string, 0, len(logs))
	for _, log := range logs {
		if (!exact || log.RequestID == current.UpstreamRequestID) && service.ValidVideoRelayUpstreamTaskID(log.TaskID) {
			taskIDs = append(taskIDs, log.TaskID)
		}
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT upstream_task_id, upstream_credential_fingerprint FROM video_relay_tasks
		WHERE upstream_site_fingerprint=$1 AND upstream_task_id<>'' AND upstream_task_id=ANY($2)`,
		current.SiteFingerprint, pq.Array(taskIDs))
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	known := make(map[string]string, len(taskIDs))
	for rows.Next() {
		var id, credential string
		if err := rows.Scan(&id, &credential); err != nil {
			return "", err
		}
		known[id] = credential
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	var candidate string
	for _, log := range logs {
		if exact && log.RequestID != current.UpstreamRequestID {
			continue
		}
		videoPath := log.Path == collectionPath || log.Path == "/v1/videos"
		if videoPath && known[log.TaskID] == current.CredentialFingerprint && !exact {
			continue
		}
		if !videoPath || !service.ValidVideoRelayUpstreamTaskID(log.TaskID) || known[log.TaskID] != "" ||
			log.Model != current.UpstreamModel || candidate != "" && candidate != log.TaskID {
			return "", nil
		}
		candidate = log.TaskID
	}
	return candidate, nil
}

func (r *videoRelayRepository) UpdateProgress(ctx context.Context, task *service.VideoRelayTask, status string, progress int) (*service.VideoRelayTask, error) {
	if status != service.VideoRelayStatusQueued && status != service.VideoRelayStatusInProgress {
		return nil, errors.New("invalid nonterminal video state")
	}
	id, taskID := videoRelayStatusIDArgs(task.UpstreamTaskID, task.StatusIDObservation)
	updated, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, `
		UPDATE video_relay_tasks SET status=$2, progress=$3, updated_at=clock_timestamp(),
			upstream_status_ids=`+videoRelayMergeStatusIDsSQL("$5", "$6")+`
		WHERE task_id=$1 AND billing_state='held' AND billing_completion_observed_at IS NULL AND upstream_task_id=$4 AND `+videoRelayTrustedTaskIDSQL+
		` RETURNING `+videoRelayColumns, task.TaskID, status, progress, task.UpstreamTaskID, id, taskID))
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return r.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
	}
	return updated, err
}

func (r *videoRelayRepository) Settle(ctx context.Context, task *service.VideoRelayTask, change service.VideoRelaySettlement) (*service.VideoRelayTask, *service.UsageBillingApplyResult, error) {
	if change.Amounts != nil && (!change.Completed || change.BuildBilling == nil) {
		return nil, nil, errors.New("partial video settlement requires locked billing")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	current, now, err := lockObservedVideoRelayTask(ctx, tx, task)
	if err != nil {
		return current, nil, err
	}
	if current.BillingState != service.VideoRelayHeld {
		updated, err := recordVideoRelayLateRefundEvidence(ctx, tx, current, task, change)
		return updated, nil, err
	}
	queueSettlement := current.QueuePending && task.TrackingLease != nil && len(task.QueuedPayload) != 0 &&
		current.SentAt == nil && current.UpstreamTaskID == "" && current.UpstreamRequestID == "" &&
		!change.Completed && change.FailureReason == service.VideoRelayNotSent
	if current.QueuePending && !queueSettlement || !queueSettlement && !canSettleVideoRelay(current, task, change, now) {
		return current, nil, nil
	}
	sources, deleted, err := lockVideoRelayBillingSources(ctx, tx, current, change.Completed && change.BuildBilling != nil)
	if err != nil {
		return current, nil, err
	}
	// Pure deletion observations are only a reason to enter this transaction.
	// The locks above make the actual deletion and refund decision.
	if isVideoRelayDeletionReason(change.FailureReason) && deleted == "" {
		return current, nil, nil
	}
	if deleted != "" {
		explicit := !queueSettlement && (change.FailureReason == service.VideoRelayNotSent || change.FailureReason == service.VideoRelayUpstreamRejected)
		if !explicit && current.SentAt != nil && !service.ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) &&
			now.Before(current.SentAt.Add(service.VideoRelaySendGrace)) {
			return current, nil, nil
		}
		change.Completed = false
		if !explicit {
			change.FailureReason = deleted
			change.ErrorMessage = service.VideoRelayFailureMessage(deleted)
		}
	}

	var reconciliation any
	statsCost := current.UpstreamCost
	if current.HasDynamicBilling() {
		if change.Completed {
			if change.Amounts == nil || change.BuildBilling == nil {
				return current, nil, errors.New("dynamic video requires verified settlement amounts")
			}
			calculated, raw, e := service.ValidateVideoRelayReconcileSettlement(current, task, change.Reconciliation, now)
			if e != nil {
				return current, nil, e
			}
			if calculated != *change.Amounts {
				return current, nil, errors.New("dynamic video settlement amount changed")
			}
			reconciliation = string(raw)
			var settled service.VideoRelayReconciliation
			if err := json.Unmarshal(raw, &settled); err != nil || settled.Summary == nil {
				return current, nil, errors.New("invalid video billing summary")
			}
			statsCost = settled.Summary.Costs.UsageStatsCost()
		} else if current.BillingPending() && deleted == "" {
			return current, nil, nil // a late failure cannot erase a proven completion
		}
	}

	result := &service.UsageBillingApplyResult{Applied: true}
	reason, message := change.FailureReason, change.ErrorMessage
	status, billingState, progress := service.VideoRelayStatusFailed, service.VideoRelayRefunded, current.Progress
	var chargedAmount any
	switch {
	case change.Completed:
		amounts, err := service.ResolveVideoRelaySettlementAmounts(current, change.Amounts)
		if err != nil {
			return current, nil, err
		}
		if change.Amounts != nil {
			chargedAmount = service.VideoRelayMoneyText(amounts.ActualCost)
		}
		if change.BuildBilling != nil {
			change.AccountType = sources.Account.Type
			change.Billing = change.BuildBilling(current, &sources, amounts)
		}
		if sources.KeyDeleted {
			change.Billing.APIKeyQuotaCost = 0
			change.Billing.APIKeyRateLimitCost = 0
		}
		if err := r.charge(ctx, tx, current, change, amounts, statsCost, result); err != nil {
			return current, nil, err
		}
		status, billingState, progress = service.VideoRelayStatusCompleted, service.VideoRelayCharged, 100
		reason, message = "", ""
	case current.IsEnterpriseMember():
		hold, err := releaseUsageBillingHeldBalance(ctx, tx, videoRelayAmount(current))
		if err != nil {
			return current, nil, err
		}
		result.NewBalance = hold.NewBalance
	case deleted == service.VideoRelayUserDeleted:
		result.NewBalance, err = refundDeletedVideoRelayUser(ctx, tx, current)
		if err != nil {
			return current, nil, err
		}
	default:
		var hold *service.BatchImageBalanceHoldResult
		if current.HasDynamicBilling() && current.HoldAmountText != "0.00000000" {
			hold, err = releaseUsageBillingHeldBalanceValue(ctx, tx, current.UserID, current.HoldAmountText)
		} else {
			hold, err = releaseUsageBillingHeldBalance(ctx, tx, videoRelayAmount(current))
		}
		if err != nil {
			return current, nil, err
		}
		result.NewBalance = hold.NewBalance
	}
	// Only the actual charged transition may attach the storage binding.
	var storageKey, storageTarget any
	if billingState == service.VideoRelayCharged && change.StorageBinding != nil {
		storageKey, storageTarget = change.StorageBinding.Key, change.StorageBinding.Target
	}
	var id, taskID any
	if deleted == "" && current.UpstreamTaskID == task.UpstreamTaskID &&
		(change.Completed || reason == service.VideoRelayUpstreamFailed || reason == service.VideoRelayTrackingExpired) {
		id, taskID = videoRelayStatusIDArgs(current.UpstreamTaskID, change.StatusIDObservation)
	}
	var diagnostic any
	if deleted == "" && current.BillingCompletionObservedAt == nil && !change.Completed &&
		(reason == service.VideoRelayUpstreamRejected || reason == service.VideoRelayUpstreamFailed) && change.UpstreamDiagnostic != "" {
		diagnostic = change.UpstreamDiagnostic
	}
	var opsDiagnostic sql.NullString
	finished, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		WITH settled AS MATERIALIZED (SELECT clock_timestamp() AS at)
		UPDATE video_relay_tasks
		SET upstream_diagnostic=COALESCE($14::text,upstream_diagnostic), status=$2, billing_state=$3, billing_reconciliation=COALESCE($13::jsonb,billing_reconciliation), charged_amount=CASE WHEN $3='charged' THEN COALESCE($12::numeric,hold_amount) ELSE NULL END, progress=$4, failure_reason=$5, error_message=$6, queued_payload=NULL,queued_inline_payload=NULL,
			settled_at=(SELECT at FROM settled), updated_at=(SELECT at FROM settled),
			storage_state=CASE WHEN $8::text IS NOT NULL THEN 'pending' END,
			storage_key=$8, storage_target=$9,
			storage_due_at=CASE WHEN $8::text IS NOT NULL THEN (SELECT at FROM settled) END,
			storage_attempts=0,
			upstream_status_ids=`+videoRelayMergeStatusIDsSQL("$10", "$11")+`,
			next_check_at=CASE
				WHEN $7::timestamptz IS NULL THEN next_check_at
				WHEN $3='refunded' AND sent_at IS NOT NULL AND NOT `+videoRelayTrustedTaskIDSQL+`
					AND $5 IN ('unconfirmed_unresolvable','api_key_deleted','user_deleted')
					THEN (SELECT at FROM settled)+interval '10 minutes'
				ELSE NULL
			END
		WHERE task_id=$1 AND ($7::timestamptz IS NULL OR (next_check_at=$7 AND next_check_at>clock_timestamp()))
		RETURNING `+videoRelayColumns+`, CASE WHEN billing_state='refunded' THEN upstream_diagnostic END`, current.TaskID, status, billingState, progress, reason, message, task.TrackingLease, storageKey, storageTarget, id, taskID, chargedAmount, reconciliation, diagnostic), &opsDiagnostic)
	if errors.Is(err, service.ErrVideoRelayNotFound) && task.TrackingLease != nil {
		return current, nil, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		return current, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	if finished.BillingState == service.VideoRelayRefunded {
		finished.OpsDiagnostic = opsDiagnostic.String
	}
	return finished, result, nil
}

func isVideoRelayDeletionReason(reason string) bool {
	return reason == service.VideoRelayUserDeleted || reason == service.VideoRelayAPIKeyDeleted || reason == service.VideoRelayAccountDeleted
}

func recordVideoRelayLateRefundEvidence(ctx context.Context, tx *sql.Tx, current, expected *service.VideoRelayTask, change service.VideoRelaySettlement) (*service.VideoRelayTask, error) {
	if current.BillingState != service.VideoRelayRefunded || !isVideoRelayDeletionReason(current.FailureReason) ||
		service.ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID) || !sameVideoRelaySend(current, expected) ||
		current.UpstreamRequestID != expected.UpstreamRequestID {
		return current, nil
	}
	if change.FailureReason != service.VideoRelayNotSent &&
		(change.FailureReason != service.VideoRelayUpstreamRejected || current.UpstreamRequestID == "") {
		return current, nil
	}
	if change.FailureReason == service.VideoRelayNotSent && current.UpstreamRequestID != "" {
		return current, nil
	}
	var opsDiagnostic sql.NullString
	updated, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
		UPDATE video_relay_tasks SET failure_reason=$2,error_message=$3,updated_at=clock_timestamp()
		WHERE task_id=$1 RETURNING `+videoRelayColumns+`, CASE WHEN billing_state='refunded' THEN upstream_diagnostic END`, current.TaskID, change.FailureReason, change.ErrorMessage), &opsDiagnostic)
	if err != nil {
		return current, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	updated.LateRefundCorrectionApplied = true
	updated.OpsDiagnostic = opsDiagnostic.String
	return updated, nil
}

// Check persisted evidence for the same send or lookup, with the task locked.
func canSettleVideoRelay(current, expected *service.VideoRelayTask, change service.VideoRelaySettlement, now time.Time) bool {
	hasTaskID := service.ValidVideoRelayUpstreamTaskID(current.UpstreamTaskID)
	if change.Completed || change.FailureReason == service.VideoRelayUpstreamFailed {
		return hasTaskID && current.UpstreamTaskID == expected.UpstreamTaskID
	}
	switch change.FailureReason {
	case service.VideoRelayNotSent:
		if expected.TrackingLease != nil {
			return current.SentAt == nil && !now.Before(current.CreatedAt.Add(service.VideoRelayUnsentDeadline))
		}
		return !hasTaskID && current.UpstreamRequestID == "" &&
			(current.SentAt == nil && expected.SentAt == nil || sameVideoRelaySend(current, expected))
	case service.VideoRelayUpstreamRejected:
		return !hasTaskID && sameVideoRelaySend(current, expected) &&
			current.UpstreamRequestID != "" && current.UpstreamRequestID == expected.UpstreamRequestID
	case service.VideoRelayUnconfirmed:
		return !hasTaskID && sameVideoRelayLookup(current, expected) &&
			!current.LastLookupAt.Before(current.SentAt.Add(service.VideoRelayConfirmationWindow))
	case service.VideoRelayTrackingExpired:
		return expected.TrackingLease != nil && hasTaskID && current.UpstreamTaskID == expected.UpstreamTaskID &&
			!expected.TrackingStartedAt.Before(current.CreatedAt.Add(service.VideoRelayTrackingWindow))
	default:
		return expected.TrackingLease != nil && isVideoRelayDeletionReason(change.FailureReason)
	}
}

func lockActiveVideoRelayUser(ctx context.Context, tx *sql.Tx, id int64) error {
	var present int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE id=$1 AND deleted_at IS NULL FOR NO KEY UPDATE`, id).Scan(&present)
	if errors.Is(err, sql.ErrNoRows) {
		return service.ErrUserNotFound
	}
	return err
}

func (r *videoRelayRepository) charge(ctx context.Context, tx *sql.Tx, task *service.VideoRelayTask, change service.VideoRelaySettlement, amounts service.VideoRelaySettlementAmounts, statsCost *float64, result *service.UsageBillingApplyResult) error {
	cmd := change.Billing
	cmd.Partner = task.PartnerSettlement(amounts)
	cmd.RequestID, cmd.UserID, cmd.APIKeyID, cmd.AccountID = task.UsageRequestID(), task.UserID, task.APIKeyID, task.AccountID
	cmd.AccountType, cmd.Model, cmd.BillingType = change.AccountType, task.Model, service.BillingTypeBalance
	cmd.BalanceCost, cmd.SubscriptionCost, cmd.SubscriptionID = 0, 0, nil
	cmd.RequestFingerprint = ""
	cmd.Normalize()
	applied, err := r.billing.claimUsageBillingKey(ctx, tx, &cmd)
	if err != nil {
		return err
	}
	if !applied {
		return fmt.Errorf("video task %s is still held with an existing usage billing key", task.TaskID)
	}
	capture := videoRelayAmount(task)
	capture.ActualAmount = amounts.ActualCost
	capture.Partner = cmd.Partner
	var hold *service.BatchImageBalanceHoldResult
	if change.Amounts != nil {
		// ResolveVideoRelaySettlementAmounts validated this exact pair
		// against the locked NUMERIC hold. Do not round the hold via float.
		if task.HoldAmountText == "0.00000000" && amounts.ActualCost == 0 {
			hold, err = captureZeroBalance(ctx, tx, cmd.Partner)
		} else {
			actual := service.VideoRelayMoneyText(amounts.ActualCost)
			if task.IsEnterpriseMember() {
				hold, err = settleEnterpriseMedia(ctx, tx, capture, task.HoldAmountText, actual)
			} else {
				hold, err = captureUsageBillingHeldBalance(ctx, tx, task.UserID, task.HoldAmountText, actual, cmd.Partner, 0)
			}
		}
	} else {
		hold, err = captureUsageBillingBatchImageBalance(ctx, tx, capture)
	}
	if err != nil {
		return err
	}
	result.NewBalance = hold.NewBalance
	result.EnterpriseAlert = hold.EnterpriseAlert
	if err := r.billing.applyUsageBillingEffects(ctx, tx, &cmd, result); err != nil {
		return err
	}
	endpoint, mode := "/v1/videos", string(service.BillingModeVideo)
	log := &service.UsageLog{
		RequestID: task.UsageRequestID(), UserID: task.UserID, APIKeyID: task.APIKeyID, AccountID: task.AccountID,
		GroupID: &task.GroupID, Model: task.Model, RequestedModel: task.Model, UpstreamModel: &task.UpstreamModel,
		VideoCount: 1, VideoResolution: &task.Resolution, VideoDurationSeconds: &task.Seconds,
		TotalCost: amounts.TotalCost, ActualCost: amounts.ActualCost, RateMultiplier: task.RateMultiplier,
		AccountStatsCost: statsCost,
		BillingType:      service.BillingTypeBalance, BillingMode: &mode, RequestType: service.RequestTypeSync,
		InboundEndpoint: &endpoint, UpstreamEndpoint: &endpoint,
	}
	inserted, err := insertSingleUsageLog(ctx, tx, log)
	if err != nil {
		return err
	}
	if !inserted {
		return fmt.Errorf("video task %s is still held with an existing usage record", task.TaskID)
	}
	return nil
}

// Diagnostic-only submission writes must not change scheduling, ownership or
// billing; an already observed completion or another submission wins.
func (r *videoRelayRepository) SaveSubmissionDiagnostic(ctx context.Context, sent *service.VideoRelayTask, raw string) error {
	if raw == "" || sent == nil || sent.SentAt == nil {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `UPDATE video_relay_tasks SET upstream_diagnostic=$3
 WHERE task_id=$1 AND sent_at=$2 AND billing_state='held' AND upstream_task_id=''
 AND billing_completion_observed_at IS NULL`, sent.TaskID, sent.SentAt, raw)
	return err
}
