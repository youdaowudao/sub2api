package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func withoutAutoCooldownExtra(extra map[string]any) map[string]any {
	extra = normalizeJSONMap(extra)
	if _, exists := extra[service.AutoHTTPCooldownsExtraKey]; !exists {
		return extra
	}
	extra = copyJSONMap(extra)
	delete(extra, service.AutoHTTPCooldownsExtraKey)
	return extra
}

func (r *usageLogRepository) HasAutoCooldownOutput(ctx context.Context, accountID int64, model string, from, to time.Time) (bool, error) {
	var found bool
	err := scanSingleRow(ctx, r.sql, `SELECT EXISTS (
SELECT 1 FROM usage_logs
WHERE account_id=$1 AND created_at>$3 AND created_at<=$4 AND output_tokens>0
  AND (COALESCE(NULLIF(btrim(upstream_model),''),NULLIF(btrim(model),''))=$2
       OR COALESCE(NULLIF(btrim(upstream_model),''),NULLIF(btrim(model),'')) IS NULL))`,
		[]any{accountID, model, from, to}, &found)
	return found, err
}

// The row locks follow the account batch update order. Both publishing the
// scheduling change and writing its cooldown must commit together.
const applyAutoCooldownSQL = `
WITH policy AS MATERIALIZED (
  SELECT key FROM settings
  WHERE key=$1 AND value::jsonb->>'revision'=($2::bigint)::text AND value::jsonb->'enabled'='true'::jsonb
  FOR SHARE
), candidates AS MATERIALIZED (
  SELECT a.* FROM accounts a CROSS JOIN policy
  WHERE a.id IN ($3,$4) AND a.deleted_at IS NULL
  ORDER BY a.id FOR NO KEY UPDATE OF a
), membership AS MATERIALIZED (
  SELECT ag.account_id FROM account_groups ag JOIN candidates a ON a.id=ag.account_id
  WHERE ag.group_id=$5 ORDER BY ag.account_id FOR KEY SHARE OF ag
), checked_at AS MATERIALIZED (
  SELECT clock_timestamp() AS now FROM (SELECT count(*) AS n FROM membership) grouped WHERE n=2
), ready AS MATERIALIZED (
  SELECT a.*, t.now, CASE WHEN a.id=$3 THEN $14::jsonb ELSE $15::jsonb END AS observed
  FROM candidates a CROSS JOIN checked_at t
  WHERE a.status='active' AND a.schedulable
    AND (NOT a.auto_pause_on_expired OR a.expires_at IS NULL OR a.expires_at>t.now)
    AND COALESCE(a.rate_limit_reset_at,'-infinity')<=t.now
    AND COALESCE(a.overload_until,'-infinity')<=t.now
    AND COALESCE(a.temp_unschedulable_until,'-infinity')<=t.now
    AND COALESCE(a.extra->'scheduled_whitelist_test'->'paused','{}'::jsonb)='{}'::jsonb
    AND NOT (a.credentials ? 'api_base_urls')
    AND (a.platform<>'gemini' OR NOT (a.credentials ? 'gemini_model_fallbacks'))
    AND COALESCE(NULLIF(a.extra->>'quota_limit','')::numeric,0)<=0
    AND COALESCE(NULLIF(a.extra->>'quota_daily_limit','')::numeric,0)<=0
    AND COALESCE(NULLIF(a.extra->>'quota_weekly_limit','')::numeric,0)<=0
), config_matches AS MATERIALIZED (
  SELECT * FROM ready
  WHERE platform=observed->>'Platform' AND type=observed->>'Type'
    AND proxy_id IS NOT DISTINCT FROM (observed->>'ProxyID')::bigint
    AND encode(sha256(convert_to(COALESCE(credentials->>'base_url',''),'UTF8')),'hex')=observed->>'BaseFingerprint'
    AND jsonb_build_object(
      'model_mapping',credentials->'model_mapping',
      'openai_capabilities',credentials->'openai_capabilities',
      'api_protocol',credentials->'api_protocol',
      'openai_responses_mode',extra->'openai_responses_mode',
      'openai_responses_supported',extra->'openai_responses_supported',
      'openai_passthrough',extra->'openai_passthrough',
      'openai_oauth_passthrough',extra->'openai_oauth_passthrough',
      'openai_passthrough_model_filter',extra->'openai_passthrough_model_filter'
    )=observed->'RoutingFields'
), next_entries AS MATERIALIZED (
  SELECT COALESCE(jsonb_object_agg(e.key,e.value) FILTER (WHERE e.key IS NOT NULL), '{}'::jsonb) AS retained, count(e.key) AS size
  FROM config_matches a
  LEFT JOIN LATERAL jsonb_each(COALESCE(a.extra->'auto_http_cooldowns','{}'::jsonb)) e
    ON (e.value->>'until')::timestamptz > a.now - interval '300 seconds' AND e.key<>$9
  WHERE a.id=$3
), changed AS (
  UPDATE accounts dest
  SET extra=jsonb_set(COALESCE(dest.extra,'{}'::jsonb),'{auto_http_cooldowns}',
    n.retained || jsonb_build_object($9::text,jsonb_build_object(
      'group_id',$5::bigint,'route',$13::text,'model',$11::text,'revision',$2::bigint,
      'until',a.now + make_interval(secs => $8::int))),true),
    updated_at=a.now
  FROM config_matches a, config_matches b, next_entries n
  WHERE dest.id=$3 AND a.id=dest.id AND b.id=$4 AND n.size<64
    AND $6::timestamptz > a.now - make_interval(secs => $7::int)
    AND $6::timestamptz > COALESCE((a.extra->'auto_http_cooldowns'->($9::text)->>'until')::timestamptz,'-infinity')
    AND COALESCE((a.extra->'model_rate_limits'->($11::text)->>'rate_limit_reset_at')::timestamptz,'-infinity')<=a.now
    AND COALESCE((b.extra->'model_rate_limits'->($12::text)->>'rate_limit_reset_at')::timestamptz,'-infinity')<=a.now
    AND COALESCE((b.extra->'auto_http_cooldowns'->($10::text)->>'until')::timestamptz,'-infinity')<=a.now
  RETURNING dest.id
), queued AS (
  INSERT INTO scheduler_outbox (event_type, account_id, dedup_key)
  SELECT $16, id, $17 FROM changed
  ON CONFLICT (dedup_key) WHERE dedup_key IS NOT NULL DO NOTHING
)
SELECT EXISTS(SELECT 1 FROM changed)`

func (r *accountRepository) ApplyAutoCooldown(ctx context.Context, change service.AutoCooldownWrite) (bool, error) {
	failure := change.Failure
	failed, backup := failure.Account, change.Backup
	failedJSON, err := json.Marshal(failed)
	if err != nil {
		return false, err
	}
	backupJSON, err := json.Marshal(backup)
	if err != nil {
		return false, err
	}
	event := service.SchedulerOutboxEventAccountChanged
	dedup := schedulerOutboxDedupKey(event, &failed.ID, nil, nil)
	var changed bool
	err = scanSingleRow(ctx, r.sql, applyAutoCooldownSQL, []any{
		service.SettingKeyAutoUpstreamCooldown, failure.Policy.Revision, failed.ID, backup.ID, change.GroupID,
		change.Oldest, failure.Policy.WindowSeconds, failure.Policy.CooldownSeconds,
		failed.Scope, backup.Scope, failed.Model, backup.Model, change.Route,
		string(failedJSON), string(backupJSON), event, dedup,
	}, &changed)
	if err == nil && changed {
		r.syncSchedulerAccountSnapshot(ctx, failed.ID)
	}
	return changed, err
}
