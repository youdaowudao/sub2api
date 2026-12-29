package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

const videoRelayClaimQueueSQL = `
        WITH heads AS MATERIALIZED (
            SELECT DISTINCT ON (upstream_site_fingerprint,upstream_credential_fingerprint)
                task_id,upstream_site_fingerprint,upstream_credential_fingerprint,created_at,next_check_at
            FROM video_relay_tasks WHERE queued_payload IS NOT NULL
            ORDER BY upstream_site_fingerprint,upstream_credential_fingerprint,created_at,task_id
        ), candidates AS MATERIALIZED (
            SELECT h.task_id,h.created_at FROM heads h
            WHERE h.created_at+interval '10 minutes'>statement_timestamp()
                AND (h.next_check_at IS NULL OR h.next_check_at<=statement_timestamp())
                AND NOT EXISTS (SELECT 1 FROM video_relay_tasks b
                    WHERE b.upstream_site_fingerprint=h.upstream_site_fingerprint
                    AND b.upstream_credential_fingerprint=h.upstream_credential_fingerprint
                    AND ` + videoRelayActualGateSQL + `)
            UNION ALL
            SELECT task_id,created_at FROM video_relay_tasks
            WHERE queued_payload IS NOT NULL AND created_at+interval '10 minutes'<=statement_timestamp()
                AND (next_check_at IS NULL OR next_check_at<=statement_timestamp())
        ), chosen AS (
            SELECT t.task_id FROM candidates c JOIN video_relay_tasks t ON t.task_id=c.task_id
            WHERE t.queued_payload IS NOT NULL AND (t.next_check_at IS NULL OR t.next_check_at<=statement_timestamp())
            ORDER BY c.created_at,c.task_id LIMIT 1 FOR UPDATE OF t SKIP LOCKED
        )
        UPDATE video_relay_tasks SET next_check_at=clock_timestamp()+interval '2 minutes'
        WHERE task_id=(SELECT task_id FROM chosen) AND queued_payload IS NOT NULL
            AND (next_check_at IS NULL OR next_check_at<=statement_timestamp())
        RETURNING ` + videoRelayColumns + `,queued_payload,COALESCE(octet_length(queued_inline_payload),0)`

func (r *videoRelayRepository) ClaimQueue(ctx context.Context) (*service.VideoRelayTask, error) {
	var payload []byte
	var inlineLength int64
	task, err := scanVideoRelayTask(r.db.QueryRowContext(ctx, videoRelayClaimQueueSQL), &payload, &inlineLength)
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	task.QueuedPayload, task.QueuePending = payload, true
	task.QueuedInlineLength = inlineLength
	task.TrackingLease = task.NextCheckAt
	task.TrackingStartedAt = task.NextCheckAt.Add(-service.VideoRelayTrackingLease)
	return task, nil
}

func (r *videoRelayRepository) FinishQueue(ctx context.Context, claim *service.VideoRelayTask, delay time.Duration, handoff bool) error {
	if claim.TrackingLease == nil {
		return service.ErrVideoRelayLeaseLost
	}
	result, err := r.db.ExecContext(ctx, `UPDATE video_relay_tasks SET next_check_at=GREATEST(clock_timestamp(), LEAST(created_at+interval '10 minutes',
        CASE WHEN $3 THEN created_at+interval '30 seconds' ELSE clock_timestamp()+make_interval(secs => $4) END))
        WHERE task_id=$1 AND next_check_at=$2 AND next_check_at>clock_timestamp() AND queued_payload IS NOT NULL`, claim.TaskID, claim.TrackingLease, handoff, delay.Seconds())
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return service.ErrVideoRelayLeaseLost
	}
	return nil
}

// AcquireQueueSend holds the original gate while rechecking the exact head,
// lease, current permissions and slots. The callback must not run HTTP or
// perform blocking cache refreshes. Only a confirmed commit grants POST.
func (r *videoRelayRepository) AcquireQueueSend(ctx context.Context, claim *service.VideoRelayTask, authorize func(*service.VideoRelayQueueSources) error) (result *service.VideoRelayTask, resultErr error) {
	defer func() {
		if isVideoRelaySourceLockConflict(resultErr) {
			resultErr = service.ErrVideoRelayQueueSourceChanged
		}
	}()
	if claim.TrackingLease == nil || len(claim.QueuedPayload) == 0 {
		return nil, service.ErrVideoRelayLeaseLost
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockVideoRelaySiteCredential(ctx, tx, claim); err != nil {
		return nil, err
	}
	var blocked bool
	err = tx.QueryRowContext(ctx, `SELECT
        EXISTS (SELECT 1 FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND upstream_credential_fingerprint=$2 AND task_id<>$3 AND `+videoRelayActualGateSQL+`)
        OR EXISTS (SELECT 1 FROM video_relay_tasks WHERE upstream_site_fingerprint=$1 AND upstream_credential_fingerprint=$2 AND queued_payload IS NOT NULL AND (created_at,task_id)<($4,$3))`,
		claim.SiteFingerprint, claim.CredentialFingerprint, claim.TaskID, claim.CreatedAt).Scan(&blocked)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, service.ErrVideoRelaySendBlocked
	}
	sources, err := readVideoRelayQueueSources(ctx, tx, claim, false)
	if err != nil {
		return nil, err
	}
	if claim.HasDynamicBilling() && !service.VideoRelayDynamicSendAvailable() {
		return nil, service.ErrVideoRelayQueueBillingConfig
	}
	if err := authorize(sources); err != nil {
		return nil, err
	}
	white, err := json.Marshal(append([]string{}, sources.Key.IPWhitelist...))
	if err != nil {
		return nil, err
	}
	black, err := json.Marshal(append([]string{}, sources.Key.IPBlacklist...))
	if err != nil {
		return nil, err
	}
	var admission any
	if sources.FixedAdmission != nil {
		if claim.HasDynamicBilling() || !sources.FixedAdmission.FixedNetOnly || !sources.FixedAdmission.Valid(claim.UpstreamModel, claim.Resolution) {
			return nil, service.ErrVideoRelayQueueBillingConfig
		}
		raw, e := json.Marshal(service.NewVideoRelayAdmissionReview(sources.FixedAdmission))
		if e != nil {
			return nil, e
		}
		admission = string(raw)
	}
	var snapshot any
	if claim.HasDynamicBilling() {
		snapshot = string(claim.BillingSnapshotRaw)
	}
	sent, err := scanVideoRelayTask(tx.QueryRowContext(ctx, `
        WITH stamp AS MATERIALIZED (SELECT clock_timestamp() AS at)
        UPDATE video_relay_tasks t SET sent_at=stamp.at,queued_payload=NULL,queued_inline_payload=NULL,next_check_at=stamp.at+interval '3 minutes',updated_at=stamp.at,billing_review=COALESCE($17::jsonb,t.billing_review)
        FROM stamp WHERE t.task_id=$1 AND t.next_check_at=$2 AND t.next_check_at>stamp.at
        AND t.created_at+interval '10 minutes'>stamp.at AND t.queued_payload IS NOT NULL
        AND COALESCE(octet_length(t.queued_inline_payload),0)=$14 AND ($14::bigint=0 OR t.queued_payload=$15)
        AND t.billing_snapshot IS NOT DISTINCT FROM $16::jsonb AND t.partner_site_id=$18
        AND t.billing_state='held' AND t.status='submitting' AND t.sent_at IS NULL AND t.upstream_task_id='' AND t.upstream_request_id=''
        AND t.user_id=$3 AND t.api_key_id=$4 AND t.group_id=$5 AND t.account_id=$6
        AND t.upstream_site_fingerprint=$7 AND t.upstream_credential_fingerprint=$8 AND t.upstream_route_fingerprint=$9
        AND EXISTS (SELECT 1 FROM (SELECT `+mediaActorFields+` FROM `+mediaActorSources+` AND x.id=$3) u
            JOIN api_keys k ON k.user_id=u.id JOIN groups g ON g.id=k.group_id
            WHERE u.id=t.user_id AND k.id=t.api_key_id AND g.id=t.group_id
            AND u.deleted_at IS NULL AND u.status='active' AND u.concurrency=$10 AND u.restrict_public_groups=$11
            AND COALESCE(u.enterprise_id,u.id)=COALESCE(t.payer_id,t.user_id)
            AND (u.enterprise_id IS NULL OR u.concurrency>0)
            AND (u.member_groups IS NULL OR g.id=ANY(u.member_groups))
            AND k.deleted_at IS NULL AND k.status IN ('active','quota_exhausted') AND (k.expires_at IS NULL OR k.expires_at>stamp.at)
            AND COALESCE(NULLIF(k.ip_whitelist,'null'::jsonb),'[]'::jsonb)=$12::jsonb
            AND COALESCE(NULLIF(k.ip_blacklist,'null'::jsonb),'[]'::jsonb)=$13::jsonb
            AND g.deleted_at IS NULL AND g.status='active' AND g.platform IN ('openai','composite') AND g.allow_image_generation
            AND `+videoOfferAccessSQL+`
            AND EXISTS (SELECT 1 FROM account_groups ag WHERE ag.account_id=t.account_id AND ag.group_id=g.id))
        RETURNING `+videoRelayColumns, claim.TaskID, claim.TrackingLease, claim.UserID, claim.APIKeyID, claim.GroupID, claim.AccountID,
		claim.SiteFingerprint, claim.CredentialFingerprint, claim.RouteFingerprint, sources.User.Concurrency, sources.User.RestrictPublicGroups, string(white), string(black), claim.QueuedInlineLength, claim.QueuedPayload, snapshot, admission, claim.PartnerSiteID))
	if errors.Is(err, service.ErrVideoRelayNotFound) {
		return nil, service.ErrVideoRelayQueueSourceChanged
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		if videoRelayCommitRolledBack(err) {
			return nil, err
		}
		return sent, fmt.Errorf("%w: %v", service.ErrVideoRelayGrantUncertain, err)
	}
	return sent, nil
}

// Keep the source read and the final send grant on the same policy. A
// member can use a narrower set of groups than the paying account.
const mediaActorFields = `x.id,x.status,x.deleted_at,x.partner_site_id,x.enterprise_id,m.group_ids AS member_groups,
    CASE WHEN x.enterprise_id IS NULL THEN x.concurrency
         WHEN x.enterprise_id=x.id THEN ` + enterpriseRemaining + `
         ELSE COALESCE(NULLIF(m.concurrency,0),e.member_concurrency) END AS concurrency,
    COALESCE(owner.restrict_public_groups,x.restrict_public_groups) AS restrict_public_groups`

const mediaActorSources = `users x
    LEFT JOIN enterprises e ON e.owner_id=x.enterprise_id
    LEFT JOIN enterprise_members m ON m.user_id=x.id AND x.id<>x.enterprise_id
    LEFT JOIN users owner ON owner.id=e.owner_id AND owner.deleted_at IS NULL
    WHERE (x.enterprise_id IS NULL OR (owner.id IS NOT NULL AND NOT e.company_disabled
        AND ((x.id=owner.id AND NOT e.owner_api_disabled) OR m.user_id IS NOT NULL)))`

// Dependencies ensure the task and authority rows are locked in order.
// Do not select the customer's API key, password, balance, or the price card.
// Check the current permission before sending, not the current rate. The
// queue also pins both tariffs at admission, including after a worker restart.
const videoOfferAccessSQL = `((t.partner_site_id=0 AND u.partner_site_id IS NULL AND (NOT (g.is_exclusive OR u.restrict_public_groups) OR EXISTS (SELECT 1 FROM user_allowed_groups ug WHERE ug.user_id=COALESCE(u.enterprise_id,u.id) AND ug.group_id=g.id))) OR
    (t.partner_site_id=u.partner_site_id AND t.partner_site_id>0 AND ` + partnerOfferPredicate + `
        AND EXISTS(SELECT 1 FROM partner_sites s JOIN users shop ON shop.id=s.owner_id
                   JOIN settings cfg ON cfg.key=` + "'" + service.SettingKeyPartnerPolicy + "'" + `
                   LEFT JOIN partner_group_prices p ON p.site_id=s.id AND p.group_id=g.id
                   WHERE s.id=u.partner_site_id AND s.state='active' AND shop.status='active' AND shop.deleted_at IS NULL
                   AND (cfg.value::jsonb->'enabled')='true'::jsonb AND ` + partnerHasAddress + `
                   AND COALESCE(p.enabled,true)
                   AND COALESCE((cfg.value::jsonb->'group_offers'->>g.id::text)::boolean,` + partnerDefaultVisible + `))))`

const videoRelayQueueSourcesTemplate = `
        WITH target AS MATERIALIZED (
            SELECT t.task_id,t.partner_site_id{{gate_projection}} FROM video_relay_tasks t WHERE t.task_id=$1 AND next_check_at=$2 AND next_check_at>clock_timestamp() AND queued_payload IS NOT NULL{{inline_match}}
            {{task_lock}}
        ), u AS MATERIALIZED (
            SELECT ` + mediaActorFields + ` FROM ` + mediaActorSources + ` AND x.id=$3 AND EXISTS(SELECT 1 FROM target) {{key_lock}}
        ), k AS MATERIALIZED (
            SELECT x.id,x.user_id,x.group_id,x.status,x.deleted_at,x.expires_at,x.ip_whitelist,x.ip_blacklist FROM api_keys x CROSS JOIN u WHERE x.id=$4 {{key_lock}}
        ), g AS MATERIALIZED (
            SELECT x.id,x.partner_available,x.status,x.deleted_at,x.platform,x.subscription_type,x.is_exclusive,x.allow_image_generation,x.require_privacy_set FROM groups x CROSS JOIN k WHERE x.id=$5 {{source_lock}}
        ), a AS MATERIALIZED (
            SELECT x.id,x.deleted_at,x.name,x.platform,x.type,x.credentials,x.extra,x.proxy_id,x.proxy_fallback_origin_id,
                x.concurrency,x.load_factor,x.priority,x.rate_multiplier,x.status,x.error_message,x.last_used_at,x.expires_at,
                x.auto_pause_on_expired,x.created_at,x.updated_at,x.schedulable,x.schedule_resume_at,x.rate_limited_at,x.rate_limit_reset_at,
                x.overload_until,x.temp_unschedulable_until,x.temp_unschedulable_reason,x.session_window_start,x.session_window_end,
                x.session_window_status,x.parent_account_id,x.quota_dimension
            FROM accounts x CROSS JOIN g WHERE x.id=$6 {{source_lock}}
        ), parent AS MATERIALIZED (
            SELECT x.id,x.platform,x.type,x.status,x.auto_pause_on_expired,x.expires_at,x.temp_unschedulable_until
            FROM accounts x JOIN a ON x.id=a.parent_account_id WHERE x.deleted_at IS NULL {{source_lock}}
        ), ug AS MATERIALIZED (
            SELECT x.user_id FROM user_allowed_groups x CROSS JOIN a CROSS JOIN u
            WHERE x.user_id=COALESCE(u.enterprise_id,u.id) AND x.group_id=$5 {{key_lock}}
        ), ag AS MATERIALIZED (
            SELECT x.account_id FROM account_groups x CROSS JOIN a WHERE x.account_id=$6 AND x.group_id=$5 {{key_lock}}
        ), ch AS MATERIALIZED (
            SELECT c.id,c.status,c.billing_model_source,c.restrict_models,c.model_mapping
            FROM channel_groups cg JOIN channels c ON c.id=cg.channel_id WHERE cg.group_id=$5
        )
        SELECT clock_timestamp(),to_jsonb(u),to_jsonb(k),to_jsonb(g),to_jsonb(a),to_jsonb(p),to_jsonb(pa),to_jsonb(ch),
            EXISTS(SELECT 1 FROM ug),EXISTS(SELECT 1 FROM ag) AND ` + videoOfferAccessSQL + `,
            COALESCE((SELECT jsonb_agg(jsonb_build_object('platform',m.platform,'models',m.models) ORDER BY m.id) FROM channel_model_pricing m WHERE m.channel_id=ch.id AND ch.restrict_models),'[]'::jsonb){{gate_result}}
        FROM target t LEFT JOIN u ON true LEFT JOIN k ON true LEFT JOIN g ON true LEFT JOIN a ON true
        LEFT JOIN proxies p ON p.id=a.proxy_id AND p.deleted_at IS NULL LEFT JOIN parent pa ON true
        LEFT JOIN ch ON true`

var videoRelayQueueSourcesSQL = strings.NewReplacer(
	"{{gate_projection}}", "", "{{inline_match}}", "", "{{gate_result}}", "",
	"{{task_lock}}", "FOR UPDATE NOWAIT", "{{key_lock}}", "FOR KEY SHARE OF x NOWAIT", "{{source_lock}}", "FOR SHARE OF x NOWAIT",
).Replace(videoRelayQueueSourcesTemplate)

// Reuse the exact authorization source projection without taking its row or
// site locks during inline preparation. Include the same gate/head check in
// this single read; AcquireQueueSend independently rechecks both under lock.

var videoRelayPrepareInlineSourcesSQL = strings.NewReplacer(
	"{{gate_projection}}", `,
		EXISTS(SELECT 1 FROM video_relay_tasks b WHERE b.upstream_site_fingerprint=t.upstream_site_fingerprint
		AND b.upstream_credential_fingerprint=t.upstream_credential_fingerprint AND b.task_id<>t.task_id AND `+videoRelayActualGateSQL+`)
		OR EXISTS(SELECT 1 FROM video_relay_tasks q WHERE q.upstream_site_fingerprint=t.upstream_site_fingerprint
		AND q.upstream_credential_fingerprint=t.upstream_credential_fingerprint AND q.queued_payload IS NOT NULL
		AND (q.created_at,q.task_id)<(t.created_at,t.task_id)) AS blocked`,
	"{{inline_match}}", " AND octet_length(t.queued_inline_payload)=$7 AND t.queued_payload=$8",
	"{{gate_result}}", ",t.blocked",
	"{{task_lock}}", "", "{{key_lock}}", "", "{{source_lock}}", "",
).Replace(videoRelayQueueSourcesTemplate)

type videoRelayQueueSourceQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readVideoRelayQueueSources(ctx context.Context, q videoRelayQueueSourceQuerier, claim *service.VideoRelayTask, prepare bool) (*service.VideoRelayQueueSources, error) {
	var ur, kr, gr, ar, pr, parent, ch, models []byte
	var out service.VideoRelayQueueSources
	query := videoRelayQueueSourcesSQL
	args := []any{claim.TaskID, claim.TrackingLease, claim.UserID, claim.APIKeyID, claim.GroupID, claim.AccountID}
	fields := []any{&out.Now, &ur, &kr, &gr, &ar, &pr, &parent, &ch, &out.AllowedGroup, &out.BoundAccount, &models}
	var blocked bool
	if prepare {
		query = videoRelayPrepareInlineSourcesSQL
		args = append(args, claim.QueuedInlineLength, claim.QueuedPayload)
		fields = append(fields, &blocked)
	}
	if claim.HasDynamicBilling() {
		query = strings.Replace(query, "x.require_privacy_set FROM groups", "x.require_privacy_set,x.model_pricing FROM groups", 1)
	}
	err := q.QueryRowContext(ctx, query, args...).Scan(fields...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, service.ErrVideoRelayLeaseLost
	}
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, service.ErrVideoRelaySendBlocked
	}
	var user *dbent.User
	var key *dbent.APIKey
	var group *dbent.Group
	var account, parentAccount *dbent.Account
	var proxy *dbent.Proxy
	for _, item := range []struct {
		raw []byte
		dst any
	}{{ur, &user}, {kr, &key}, {gr, &group}, {ar, &account}, {pr, &proxy}, {parent, &parentAccount}} {
		if len(item.raw) != 0 {
			if err := json.Unmarshal(item.raw, item.dst); err != nil {
				return nil, err
			}
		}
	}
	if user == nil || key == nil || group == nil || account == nil || user.DeletedAt != nil || key.DeletedAt != nil || group.DeletedAt != nil || account.DeletedAt != nil {
		return nil, service.ErrVideoRelayQueuePermission
	}
	out.User = &service.User{ID: user.ID, Status: user.Status, Concurrency: user.Concurrency, RestrictPublicGroups: user.RestrictPublicGroups}
	if user.EnterpriseID != nil {
		out.User.EnterpriseID = *user.EnterpriseID
	}
	if out.User.BalancePayerID() != claim.BalancePayerID() {
		return nil, service.ErrVideoRelayQueuePermission
	}
	if out.AllowedGroup {
		out.User.AllowedGroups = []int64{claim.GroupID}
	}
	if out.User.IsEnterpriseMember() {
		var scope struct {
			Groups []int64 `json:"member_groups"`
		}
		if err := json.Unmarshal(ur, &scope); err != nil {
			return nil, err
		}
		out.User.EnterpriseKeyAccess = &service.EnterpriseKeyAccess{
			MemberGroups: scope.Groups, CompanyGroups: out.User.AllowedGroups, Restricted: user.RestrictPublicGroups,
		}
	}
	out.Key = &service.APIKey{PartnerSiteID: claim.PartnerSiteID, ID: key.ID, UserID: key.UserID, GroupID: key.GroupID, Status: key.Status, ExpiresAt: key.ExpiresAt, IPWhitelist: key.IPWhitelist, IPBlacklist: key.IPBlacklist, User: out.User}
	out.Group = &service.Group{ID: group.ID, Status: group.Status, Platform: group.Platform, SubscriptionType: group.SubscriptionType, IsExclusive: group.IsExclusive, AllowImageGeneration: group.AllowImageGeneration, RequirePrivacySet: group.RequirePrivacySet}
	if claim.HasDynamicBilling() && len(group.ModelPricing) > 0 {
		if err = json.Unmarshal(group.ModelPricing, &out.Group.ModelPricing); err != nil {
			return nil, service.ErrVideoRelayQueueBillingConfig
		}
	}
	out.Key.Group = out.Group
	out.Account = accountEntityToService(account)
	out.Account.Proxy = proxyEntityToService(proxy)
	out.Parent = accountEntityToService(parentAccount)
	if len(ch) != 0 {
		var channel struct {
			ID                 int64
			Status             string
			BillingModelSource string                       `json:"billing_model_source"`
			RestrictModels     bool                         `json:"restrict_models"`
			ModelMapping       map[string]map[string]string `json:"model_mapping"`
		}
		if err = json.Unmarshal(ch, &channel); err != nil {
			return nil, err
		}
		out.Channel = &service.Channel{ID: channel.ID, Status: channel.Status, BillingModelSource: channel.BillingModelSource, RestrictModels: channel.RestrictModels, ModelMapping: channel.ModelMapping}
		if err = json.Unmarshal(models, &out.Channel.ModelPricing); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

var _ service.VideoRelayQueueRepository = (*videoRelayRepository)(nil)
var _ service.VideoRelayInlineQueueRepository = (*videoRelayRepository)(nil)

func (r *videoRelayRepository) PrepareQueueInline(ctx context.Context, claim *service.VideoRelayTask) (*service.VideoRelayQueueSources, error) {
	if claim.TrackingLease == nil || claim.QueuedInlineLength <= 0 || claim.QueuedInlineLength > videoRelayInlineRowLimit || len(claim.QueuedPayload) == 0 {
		return nil, service.ErrVideoRelayLeaseLost
	}
	return readVideoRelayQueueSources(ctx, r.db, claim, true)
}

func (r *videoRelayRepository) ReadQueueInline(ctx context.Context, claim *service.VideoRelayTask) (string, error) {
	if claim.TrackingLease == nil || claim.QueuedInlineLength <= 0 || claim.QueuedInlineLength > videoRelayInlineRowLimit || len(claim.QueuedPayload) == 0 {
		return "", service.ErrVideoRelayLeaseLost
	}
	var payload string
	err := r.db.QueryRowContext(ctx, `SELECT queued_inline_payload FROM video_relay_tasks
		WHERE task_id=$1 AND next_check_at=$2 AND next_check_at>clock_timestamp()
		AND queued_payload=$3 AND queued_inline_payload IS NOT NULL AND octet_length(queued_inline_payload)=$4
		AND billing_state='held' AND status='submitting' AND sent_at IS NULL AND upstream_task_id='' AND upstream_request_id=''`,
		claim.TaskID, claim.TrackingLease, claim.QueuedPayload, claim.QueuedInlineLength).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrVideoRelayLeaseLost
	}
	return payload, err
}

func (r *videoRelayRepository) ClearQueueInlineOrphans(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx, `WITH chosen AS MATERIALIZED (
		SELECT task_id FROM video_relay_tasks WHERE queued_inline_payload IS NOT NULL AND queued_payload IS NULL
		ORDER BY task_id LIMIT 100 FOR UPDATE SKIP LOCKED
	)
	UPDATE video_relay_tasks t SET queued_inline_payload=NULL FROM chosen c
	WHERE t.task_id=c.task_id AND t.queued_inline_payload IS NOT NULL AND t.queued_payload IS NULL`)
	return err
}

// A NOWAIT conflict is retryable within the same lease, not a permission denial.
func isVideoRelaySourceLockConflict(err error) bool {
	var pgErr *pq.Error
	return errors.As(err, &pgErr) && (pgErr.Code == "55P03" || pgErr.Code == "40001" || pgErr.Code == "40P01")
}
