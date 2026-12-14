package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const videoRelayNetEligibleSQL = `(sent_at IS NOT NULL AND (` + videoRelayTrustedTaskIDSQL + `) AND
 (upstream_request_id='' OR (octet_length(upstream_request_id)<=128 AND position(chr(65533) in upstream_request_id)=0)) AND
 ((billing_state='charged' AND status='completed') OR (billing_state='refunded' AND status='failed' AND failure_reason='upstream_failed'))
 AND (billing_snapshot IS NOT NULL OR jsonb_typeof(billing_review->'admission_profile')='object'))`

func videoRelayNetCheckFilter(ctx context.Context, args *[]any) string {
	filter := videoRelayNetEligibleSQL
	if adminaccess.RestrictedFromContext(ctx) != nil && !adminaccess.GlobalVideo(ctx) {
		filter += " AND " + scopedVideoTaskPredicate(ctx, "t", "video_tasks.charge_check", args)
	}
	return filter
}

func (r *videoRelayRepository) GetAdminNetCheck(ctx context.Context, id string) (*service.VideoRelayNetCheckSnapshot, error) {
	args := []any{id}
	filter := videoRelayNetCheckFilter(ctx, &args)
	var review, old []byte
	var costText *string
	task, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, "SELECT "+videoRelayColumns+",billing_review,upstream_charge_check,upstream_cost::text FROM video_relay_tasks t WHERE task_id=$1 AND "+filter, args...), &review, &old, &costText)
	if err != nil {
		return nil, err
	}
	task.UpstreamCostText = costText
	prior, err := service.DecodeVideoRelayBillingReview(review)
	if err != nil {
		return nil, err
	}
	// Old single-row evidence is independent of this review. A malformed
	// legacy record cannot prevent checking a valid settled net contract.
	evidence, _ := decodeVideoRelayChargeEvidence(old)
	return &service.VideoRelayNetCheckSnapshot{Task: task, Prior: prior, ReviewJSON: review, OldEvidence: evidence}, nil
}

func videoRelayNullableJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

// A single target-row CAS, preserving both the original admission proof and
// the immutable automatic settlement. No upstream I/O or money in this write.
func (r *videoRelayRepository) SaveAdminNetCheck(ctx context.Context, snapshot *service.VideoRelayNetCheckSnapshot, next, conflict *service.VideoRelayBillingReview) (*service.VideoRelayNetCheckSaved, error) {
	task := snapshot.Task
	raw, err := json.Marshal(next)
	if err != nil {
		return nil, err
	}
	conflictRaw, err := json.Marshal(conflict)
	if err != nil {
		return nil, err
	}
	var saved []byte
	result := &service.VideoRelayNetCheckSaved{}
	args := []any{task.TaskID, task.AccountID, task.SiteFingerprint, task.CredentialFingerprint, task.RouteFingerprint, task.SentAt, task.UpstreamRequestID, task.UpstreamTaskID, task.UpstreamModel, task.BillingState, task.FailureReason,
		videoRelayNullableJSON(snapshot.ReviewJSON), string(raw), string(conflictRaw), task.UserID, task.APIKeyID, task.GroupID, task.Status, task.SettledAt, task.Seconds, task.Resolution, task.HoldAmountText, task.ChargedAmountText, videoRelayNullableJSON(task.BillingSnapshotRaw), videoRelayNullableJSON(task.BillingReconciliationRaw)}
	filter := videoRelayNetCheckFilter(ctx, &args)
	err = r.db.QueryRowContext(ctx, `
		WITH observed AS MATERIALIZED (
			SELECT t.task_id,(
				($8<>'' AND EXISTS (SELECT 1 FROM video_relay_tasks other WHERE other.task_id<>t.task_id AND other.upstream_site_fingerprint=t.upstream_site_fingerprint AND other.upstream_task_id=$8))
				OR ($7<>'' AND EXISTS (SELECT 1 FROM video_relay_tasks other WHERE other.task_id<>t.task_id AND other.upstream_site_fingerprint=t.upstream_site_fingerprint AND other.upstream_credential_fingerprint=t.upstream_credential_fingerprint AND other.sent_at IS NOT NULL AND other.upstream_request_id=$7))
			) AS conflict
			FROM video_relay_tasks t
			WHERE t.task_id=$1 AND t.account_id=$2 AND t.upstream_site_fingerprint=$3 AND t.upstream_credential_fingerprint=$4 AND t.upstream_route_fingerprint=$5
			 AND t.sent_at IS NOT DISTINCT FROM $6::timestamptz AND t.upstream_request_id=$7 AND t.upstream_task_id=$8 AND t.upstream_model=$9
			 AND t.billing_state=$10 AND t.failure_reason=$11 AND t.billing_review IS NOT DISTINCT FROM $12::jsonb
			 AND t.user_id=$15 AND t.api_key_id=$16 AND t.group_id=$17 AND t.status=$18 AND t.settled_at IS NOT DISTINCT FROM $19::timestamptz
			 AND t.seconds=$20 AND t.resolution=$21 AND t.hold_amount=$22::numeric AND t.charged_amount IS NOT DISTINCT FROM $23::numeric
			 AND t.billing_snapshot IS NOT DISTINCT FROM $24::jsonb AND t.billing_reconciliation IS NOT DISTINCT FROM $25::jsonb
			 AND NULLIF(t.billing_review->'admission_profile','null'::jsonb) IS NOT DISTINCT FROM NULLIF($13::jsonb->'admission_profile','null'::jsonb)
			 AND NULLIF(t.billing_review->'admission_profile','null'::jsonb) IS NOT DISTINCT FROM NULLIF($14::jsonb->'admission_profile','null'::jsonb)
			 AND `+filter+`
			FOR UPDATE OF t
		)
		UPDATE video_relay_tasks t SET billing_review=CASE WHEN o.conflict THEN $14::jsonb ELSE $13::jsonb END
		FROM observed o WHERE t.task_id=o.task_id RETURNING t.billing_review,`+videoRelayBillingCheckStateSQL+`,`+videoRelayBillingFlagsSQL+`,`+videoRelaySettlementSummaryValidSQL+`,`+videoRelayManualReviewValidSQL+`
	`, args...).Scan(&saved, &result.State, &result.Flags, &result.SettlementReadable, &result.ReviewReadable)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrVideoRelayChargeChanged
	}
	if err != nil {
		return nil, err
	}
	result.Review, err = service.DecodeVideoRelayBillingReview(saved)
	if err != nil {
		return nil, err
	}
	return result, nil
}
