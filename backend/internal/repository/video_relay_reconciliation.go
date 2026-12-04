package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func retainVideoRelayBillingLease(updated, expected *service.VideoRelayTask, grant time.Time) {
	updated.TrackingLease = expected.TrackingLease
	updated.TrackingStartedAt = expected.TrackingStartedAt
	updated.BillingGrantedAt = grant
}

// A reliable completion is observed once. Foreground/submit observers never
// authorize billing GETs and invalidate any older tracking lease.
func (r *videoRelayRepository) MarkVideoBillingCompletion(ctx context.Context, task *service.VideoRelayTask, observation *service.VideoRelayStatusIDObservation, authorize, ratio bool) (*service.VideoRelayTask, error) {
	if task.BillingPending() {
		return task, nil
	}
	if !task.HasDynamicBilling() || !service.ValidVideoRelayUpstreamTaskID(task.UpstreamTaskID) || task.SentAt == nil || authorize && task.TrackingLease == nil {
		return nil, errors.New("invalid video completion observation")
	}
	if authorize {
		if _, err := task.EvidenceContract(); err != nil {
			return nil, err
		}
	}
	raw, err := service.NewVideoRelayReconciliation(authorize, ratio)
	if err != nil {
		return nil, err
	}
	id, taskID := videoRelayStatusIDArgs(task.UpstreamTaskID, observation)
	var granted time.Time
	updated, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, `
        WITH locked AS MATERIALIZED (SELECT task_id FROM video_relay_tasks WHERE task_id=$1 FOR UPDATE),
        stamp AS MATERIALIZED (SELECT clock_timestamp() AS at FROM locked)
        UPDATE video_relay_tasks SET billing_completion_observed_at=stamp.at,
            billing_reconciliation=$4::jsonb,status='in_progress',progress=100,
            updated_at=stamp.at,next_check_at=CASE WHEN $3::timestamptz IS NULL THEN stamp.at ELSE next_check_at END,
            upstream_status_ids=`+videoRelayMergeStatusIDsSQL("$5", "$6")+`
        FROM stamp WHERE task_id=$1 AND upstream_task_id=$2 AND sent_at IS NOT NULL AND queued_payload IS NULL
            AND billing_state='held' AND billing_snapshot IS NOT NULL AND billing_completion_observed_at IS NULL
            AND ($3::timestamptz IS NULL OR (next_check_at=$3 AND next_check_at>stamp.at))
        RETURNING `+videoRelayColumns+`,stamp.at`, task.TaskID, task.UpstreamTaskID, task.TrackingLease, string(raw), id, taskID), &granted)
	if err != nil {
		if errors.Is(err, service.ErrVideoRelayNotFound) && task.TrackingLease == nil {
			return r.Get(ctx, task.TaskID, task.UserID, task.APIKeyID)
		}
		if errors.Is(err, service.ErrVideoRelayNotFound) {
			return nil, service.ErrVideoRelayLeaseLost
		}
		return nil, err
	}
	retainVideoRelayBillingLease(updated, task, granted)
	return updated, nil
}

// Reserve after route and slot acquisition; durable CAS before any HTTP Do.
func (r *videoRelayRepository) ReserveVideoReconcileAttempt(ctx context.Context, task *service.VideoRelayTask, ratio bool) (*service.VideoRelayTask, error) {
	if task.TrackingLease == nil || !task.BillingPending() {
		return nil, service.ErrVideoRelayLeaseLost
	}
	if _, err := task.EvidenceContract(); err != nil {
		return nil, err
	}
	raw, err := service.NextVideoRelayReconcileAttempt(task, ratio)
	if err != nil {
		return nil, err
	}
	var granted time.Time
	updated, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, `
        WITH locked AS MATERIALIZED (SELECT task_id FROM video_relay_tasks WHERE task_id=$1 FOR UPDATE),
        stamp AS MATERIALIZED (SELECT clock_timestamp() AS at FROM locked)
        UPDATE video_relay_tasks SET billing_reconciliation=$5::jsonb
        FROM stamp WHERE task_id=$1 AND next_check_at=$2 AND next_check_at>stamp.at AND upstream_task_id=$3
            AND billing_state='held' AND billing_snapshot IS NOT NULL AND billing_completion_observed_at IS NOT NULL
            AND billing_completion_observed_at+interval '120 seconds'>stamp.at
            AND billing_reconciliation=$4::jsonb AND billing_snapshot=$6::jsonb AND sent_at IS NOT NULL AND queued_payload IS NULL
        RETURNING `+videoRelayColumns+`,stamp.at`, task.TaskID, task.TrackingLease, task.UpstreamTaskID, string(task.BillingReconciliationRaw), string(raw), string(task.BillingSnapshotRaw)), &granted)
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		return nil, err
	}
	retainVideoRelayBillingLease(updated, task, granted)
	return updated, nil
}

var _ service.VideoRelayReconciliationRepository = (*videoRelayRepository)(nil)
