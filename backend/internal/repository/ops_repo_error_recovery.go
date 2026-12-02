package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// All expressions below use fixed, backend-selected table aliases. Persisted
// identifiers are used for conservative correlation, not presumed unique.
func recoveryRecordPredicate(a string) string {
	return fmt.Sprintf(`(COALESCE(%[1]s.status_code,0) BETWEEN 200 AND 299
 AND COALESCE(%[1]s.error_owner,'')='provider' AND %[1]s.error_type='upstream_error'
 AND COALESCE(%[1]s.error_source,'')='upstream_http' AND %[1]s.error_phase IN ('upstream','account_auth')
 AND COALESCE(%[1]s.error_message,'') ~ '^(Recovered upstream error( [0-9]+)?|Recovered account authentication failure)($|: )')`, a)
}

func recoveryUpstreamEvidence(a string) string {
	return fmt.Sprintf(`(COALESCE(%[1]s.upstream_status_code,0)>0 OR btrim(COALESCE(%[1]s.upstream_error_message,''))<>''
 OR COALESCE(%[1]s.upstream_errors->0 <> 'null'::jsonb,FALSE))`, a)
}

// The cheap scalar rules are identical for all paths. Normal grouped
// pages already carry the recent candidate's scalars; only missing-status
// transport evidence (or a 499 without an upstream status) reads the stored
// message/attempt array by that member's ID.
func recoveryEligible(a string) string {
	return recoveryEligibleWithEvidence(a, recoveryUpstreamEvidence(a), recoveryTransportEvidence(a))
}

func recoveryTransportEvidence(a string) string {
	return fmt.Sprintf(`(COALESCE(%[1]s.upstream_errors->(-1)->>'kind','')='request_error'
     OR (%[2]s AND btrim(COALESCE(%[1]s.upstream_error_message,''))<>''))`, a, recoveryRecordPredicate(a))
}

func recoveryPageEligible(a string) string {
	read := func(expr string) string {
		return fmt.Sprintf("(SELECT %s FROM ops_error_logs stored WHERE stored.id=%s.id)", expr, a)
	}
	evidence := fmt.Sprintf("(CASE WHEN COALESCE(%s.upstream_status_code,0)>0 THEN true ELSE COALESCE(%s,false) END)", a, read(recoveryUpstreamEvidence("stored")))
	transport := "COALESCE(" + read(recoveryTransportEvidence("stored")) + ",false)"
	return recoveryEligibleWithEvidence(a, evidence, transport)
}

func recoveryEligibleWithEvidence(a, evidence, transport string) string {
	return fmt.Sprintf(`(CASE
 WHEN COALESCE(%[1]s.request_type,0)=3 OR COALESCE(%[1]s.status_code,0)=426 OR COALESCE(%[1]s.is_count_tokens,false)
   OR %[1]s.error_type IN ('cyber_policy','cyber_policy_session_blocked') THEN false
 WHEN CASE WHEN COALESCE(%[1]s.status_code,0)=499 THEN NOT %[2]s ELSE false END THEN false
 WHEN %[1]s.error_owner='provider' AND %[1]s.error_phase IN ('upstream','account_auth','network')
   AND (COALESCE(%[1]s.upstream_status_code,%[1]s.status_code,0)>=500
   OR COALESCE(%[1]s.upstream_status_code,%[1]s.status_code,0) IN (401,402,408,429)
   OR %[1]s.error_phase='account_auth') THEN true
 WHEN %[1]s.error_owner='platform' AND %[1]s.error_phase IN ('routing','internal','network')
   AND COALESCE(%[1]s.status_code,0)>=500 THEN true
 WHEN %[1]s.error_owner IN ('provider','platform') AND %[1]s.error_phase IN ('upstream','network','internal')
   AND COALESCE(%[1]s.upstream_status_code,0)<=0 THEN %[3]s
 ELSE false END)`, a, evidence, transport)
}

// Project only small scalars already needed from the matching error row.
// Do not calculate E or K before ordinary pagination or fetch attempt JSON.
func recoveryPageScalarProjection(start, asOf string) string {
	columns := []string{"group_id", "account_id", "error_owner", "error_phase", "error_type", "status_code", "upstream_status_code", "request_type", "is_count_tokens", "requested_model", "model", "upstream_model", "inbound_endpoint", "request_path", "upstream_endpoint"}
	var b strings.Builder
	for _, column := range columns {
		fmt.Fprintf(&b, ", CASE WHEN e.created_at>=%s AND e.created_at<=%s THEN e.%s END AS %s", start, asOf, column, column)
	}
	return b.String()
}

func recoveryErrorModel(a, column string) string {
	return fmt.Sprintf(`COALESCE(NULLIF(btrim(%s.%s),''),NULLIF(btrim(%s.model),''),'')`, a, column, a)
}
func recoveryUsageModel(a, column string) string {
	// Match the existing effective-model indexes, without adding a fallback.
	return fmt.Sprintf(`COALESCE(NULLIF(btrim(%s.%s),''),%s.model)`, a, column, a)
}
func recoveryInbound(a string) string {
	return fmt.Sprintf(`COALESCE(NULLIF(%[1]s.inbound_endpoint,''),%[1]s.request_path,'')`, a)
}
func recoveryScopeKey(a string) string {
	req, up, in := recoveryErrorModel(a, "requested_model"), recoveryErrorModel(a, "upstream_model"), recoveryInbound(a)
	return fmt.Sprintf(`CASE
 WHEN %[1]s.group_id>0 AND %[2]s<>'' AND %[3]s<>'' THEN CASE
 WHEN %[1]s.error_owner='provider' AND %[1]s.account_id>0 AND %[4]s<>'' AND COALESCE(%[1]s.upstream_endpoint,'')<>''
   THEN jsonb_build_array('account',%[1]s.group_id,%[1]s.account_id,%[2]s,%[3]s,%[4]s,%[1]s.upstream_endpoint)::text
 WHEN %[1]s.error_owner='platform' THEN jsonb_build_array('group',%[1]s.group_id,%[2]s,%[3]s)::text
 END END`, a, req, in, up)
}
func recoveryScopeColumns(a string) string {
	return fmt.Sprintf(`%[1]s.id,%[1]s.created_at,%[1]s.group_id,
 CASE WHEN %[1]s.error_owner='provider' THEN 'account' ELSE 'group' END AS kind,
 CASE WHEN %[1]s.error_owner='provider' THEN %[1]s.account_id END AS account_id,
 %[2]s AS requested, %[3]s AS inbound,
 CASE WHEN %[1]s.error_owner='provider' THEN %[4]s ELSE '' END AS upstream_model,
 CASE WHEN %[1]s.error_owner='provider' THEN COALESCE(%[1]s.upstream_endpoint,'') ELSE '' END AS upstream_endpoint,
 %[5]s AS scope_key`, a, recoveryErrorModel(a, "requested_model"), recoveryInbound(a), recoveryErrorModel(a, "upstream_model"), recoveryScopeKey(a))
}

// A scope has exactly the recorded request/group dimensions. Account evidence
// cannot be supplied by a different account, model, group or endpoint.
func recoveryErrorScopeMatch(a, s, kind string) string {
	common := fmt.Sprintf(`%[1]s.group_id=%[2]s.group_id AND %[3]s=%[2]s.requested AND %[4]s=%[2]s.inbound`,
		a, s, recoveryErrorModel(a, "requested_model"), recoveryInbound(a))
	if kind == "account" {
		return common + fmt.Sprintf(` AND %s.kind='account' AND %s.error_owner='provider' AND %s.account_id=%s.account_id AND %s=%s.upstream_model AND COALESCE(%s.upstream_endpoint,'')=%s.upstream_endpoint`,
			s, a, a, s, recoveryErrorModel(a, "upstream_model"), s, a, s)
	}
	return common + fmt.Sprintf(` AND %s.kind='group' AND %s.error_owner='platform'`, s, a)
}

// A later usage record is only a log-observation. Exclude known associated
// failures, including 2xx in-band errors which are not explicit recovery rows.
func recoveryUsageAfter(s, anchor, start, asOf, guard string) string {
	common := fmt.Sprintf(`u.group_id=%[1]s.group_id AND %[2]s=%[1]s.requested AND u.inbound_endpoint=%[1]s.inbound
 AND u.created_at>=%[3]s AND u.created_at<=%[4]s AND u.created_at>%[5]s AND %[6]s
 AND (u.request_type IN (1,2) OR (u.request_type=0 AND u.openai_ws_mode=false))
 AND (u.input_tokens>0 OR u.output_tokens>0 OR u.cache_creation_tokens>0 OR u.cache_read_tokens>0
 OR u.image_input_tokens>0 OR u.image_output_tokens>0 OR u.image_count>0 OR u.video_count>0 OR u.total_cost>0)
 AND u.api_key_id IS NOT NULL
 AND (CASE
 WHEN left(u.request_id,6)='local:' AND length(u.request_id)>6 THEN NOT EXISTS (
   SELECT 1 FROM ops_error_logs f WHERE f.request_id=substr(u.request_id,7)
   AND f.api_key_id=u.api_key_id AND f.group_id IS NOT DISTINCT FROM u.group_id
   AND f.created_at>=%[3]s AND f.created_at<=%[4]s AND NOT %[7]s)
 WHEN left(u.request_id,7)='client:' AND length(u.request_id)>7 THEN NOT EXISTS (
   SELECT 1 FROM ops_error_logs f WHERE f.client_request_id=substr(u.request_id,8)
   AND f.api_key_id=u.api_key_id AND f.group_id IS NOT DISTINCT FROM u.group_id
   AND f.created_at>=%[3]s AND f.created_at<=%[4]s AND NOT %[7]s)
 ELSE false END)`, s, recoveryUsageModel("u", "requested_model"), start, asOf, anchor, guard, recoveryRecordPredicate("f"))
	account := common + fmt.Sprintf(` AND %s.kind='account' AND u.account_id=%s.account_id AND %s=%s.upstream_model AND u.upstream_endpoint=%s.upstream_endpoint`, s, s, recoveryUsageModel("u", "upstream_model"), s, s)
	group := common + fmt.Sprintf(` AND %s.kind='group'`, s)
	// Separate branches keep the account/group time indexes available, and
	// both return only the earliest qualified record. Only one branch can run.
	return `(SELECT * FROM (
 (SELECT u.id,u.created_at FROM usage_logs u WHERE ` + account + ` ORDER BY u.created_at,u.id LIMIT 1)
 UNION ALL
 (SELECT u.id,u.created_at FROM usage_logs u WHERE ` + group + ` ORDER BY u.created_at,u.id LIMIT 1)
 ) first_usage ORDER BY created_at,id LIMIT 1)`
}

// recoveryCandidatesSQL creates a consistent projection for both paths. In
// normal lists it is used only on page members; in explicit filters it must
// run before pagination. The common state CTE always reads the full two-day
// evidence window independently of the display filter.
func recoveryCandidatesSQL(from, extra, start, asOf, groupKey, eligible string) string {
	return `SELECT ` + recoveryScopeColumns("e") + `,` + groupKey + ` AS grouping_key FROM ` + from +
		` WHERE e.created_at>=` + start + ` AND e.created_at<=` + asOf + ` AND CASE WHEN e.created_at>=` + start + ` AND e.created_at<=` + asOf + ` THEN ` + eligible + ` ELSE false END` + extra
}

// Choose an actual eligible candidate per group. Null scope groups preserve
// their earliest recent error so new un-attributed errors cannot hide it.
func recoveryChooseCandidatesSQL(grouped bool) string {
	if !grouped {
		return "SELECT * FROM recovery_possible"
	}
	return `SELECT DISTINCT ON (grouping_key) * FROM recovery_possible
 ORDER BY grouping_key, CASE WHEN scope_key IS NULL THEN created_at END ASC NULLS LAST,created_at DESC,id DESC`
}

// The first CTE (recovery_candidates) is supplied by the caller. In a high
// risk filter the threshold predicate alone is sufficient: with strict time
// order, any recovery after L is also after T.
func recoveryStatesCTEs(start, asOf string, highOnly bool) string {
	cut := "(" + asOf + "::timestamptz - interval '10 minutes')"
	query := `, recovery_scopes AS MATERIALIZED (
 SELECT DISTINCT scope_key,kind,group_id,account_id,requested,inbound,upstream_model,upstream_endpoint
 FROM recovery_candidates WHERE scope_key IS NOT NULL
 ), recovery_errors AS MATERIALIZED (
 SELECT s.scope_key,e.created_at FROM recovery_scopes s JOIN ops_error_logs e ON ` +
		recoveryErrorScopeMatch("e", "s", "account") +
		` WHERE e.created_at>=` + start + ` AND e.created_at<=` + asOf + ` AND ` + recoveryEligible("e") +
		` UNION ALL SELECT s.scope_key,e.created_at FROM recovery_scopes s JOIN ops_error_logs e ON ` +
		recoveryErrorScopeMatch("e", "s", "group") +
		` WHERE e.created_at>=` + start + ` AND e.created_at<=` + asOf + ` AND ` + recoveryEligible("e") +
		`), recovery_anchors AS (
 SELECT scope_key, max(created_at) AS last_error, max(created_at) FILTER (WHERE created_at<=` + cut + `) AS threshold_error
 FROM recovery_errors GROUP BY scope_key
 ), recovery_scope_anchors AS (
 SELECT s.*,a.last_error,a.threshold_error FROM recovery_scopes s JOIN recovery_anchors a USING(scope_key)
 )`
	if highOnly {
		query += `, recovery_scope_states AS (
 SELECT s.scope_key,s.last_error,s.threshold_error,NULL::timestamptz AS recovered_at,false AS ever_high_risk,
 CASE WHEN s.threshold_error IS NOT NULL AND prior.id IS NULL THEN 'high_risk' ELSE 'not_high_risk' END AS state
 FROM recovery_scope_anchors s LEFT JOIN LATERAL ` + recoveryUsageAfter("s", "s.threshold_error", start, asOf, "s.threshold_error IS NOT NULL") + ` prior ON true
 )`
	} else {
		query += `, recovery_scope_states AS (
 SELECT s.scope_key,s.last_error,
 CASE WHEN recovered_prior.id=rec.id AND recovered_prior.created_at=rec.created_at THEN previous.threshold_error ELSE s.threshold_error END AS threshold_error,
 rec.created_at AS recovered_at,
 COALESCE(recovered_prior.id=rec.id AND recovered_prior.created_at=rec.created_at,false) AS ever_high_risk,
 CASE WHEN rec.id IS NOT NULL THEN 'recovered'
 WHEN s.threshold_error IS NOT NULL AND (s.last_error<=` + cut + ` OR prior.id IS NULL) THEN 'high_risk'
 ELSE 'observing' END AS state
 FROM recovery_scope_anchors s
 LEFT JOIN LATERAL ` + recoveryUsageAfter("s", "s.last_error", start, asOf, "true") + ` rec ON true
 LEFT JOIN LATERAL ` + recoveryUsageAfter("s", "s.threshold_error", start, asOf, "rec.id IS NULL AND s.threshold_error IS NOT NULL AND s.last_error>"+cut) + ` prior ON true
 LEFT JOIN LATERAL (SELECT max(e.created_at) AS threshold_error FROM recovery_errors e
 WHERE e.scope_key=s.scope_key AND rec.id IS NOT NULL AND e.created_at<=s.last_error AND e.created_at<=rec.created_at-interval '10 minutes') previous ON true
 LEFT JOIN LATERAL ` + recoveryUsageAfter("s", "previous.threshold_error", start, asOf, "rec.id IS NOT NULL AND previous.threshold_error IS NOT NULL") + ` recovered_prior ON true
 )`
	}
	return query + `, recovery_states AS (
 SELECT c.id AS candidate_id,c.grouping_key,c.created_at,
 CASE WHEN c.scope_key IS NULL THEN CASE WHEN c.created_at<=` + cut + ` THEN 'high_risk' ELSE 'observing' END
 ELSE COALESCE(s.state,'unverified') END AS state,
 jsonb_build_object(
 'state',CASE WHEN c.scope_key IS NULL THEN CASE WHEN c.created_at<=` + cut + ` THEN 'high_risk' ELSE 'observing' END ELSE COALESCE(s.state,'unverified') END,
 'scope_key',c.scope_key,'latest_error_at',CASE WHEN c.scope_key IS NULL THEN c.created_at ELSE s.last_error END,
 'threshold_error_at',CASE WHEN c.scope_key IS NULL AND c.created_at<=` + cut + ` THEN c.created_at ELSE s.threshold_error END,
 'recovered_at',s.recovered_at,'ever_high_risk',COALESCE(s.ever_high_risk,false),
 'reason',CASE WHEN c.scope_key IS NULL THEN 'unattributed'
 WHEN s.state='recovered' THEN 'recorded_usage'
 WHEN s.state IN ('high_risk','observing') THEN 'no_evidence'
 ELSE 'unverified' END
 ) AS recovery
 FROM recovery_candidates c LEFT JOIN recovery_scope_states s USING(scope_key)
 )`
}

func (r *opsRepository) LoadErrorRecordRecovery(ctx context.Context, ids []int64, start, asOf time.Time) (map[int64]*service.OpsErrorRecovery, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > 100 || !start.Before(asOf) {
		return nil, fmt.Errorf("invalid error recovery candidates")
	}
	// Only IDs from the original server-side page reach this method; check
	// eligibility again within the same SQL in case a record disappeared.
	query := buildErrorRecordRecoveryQuery()
	var payload []byte
	if err := r.db.QueryRowContext(ctx, query, pq.Array(ids), start, asOf).Scan(&payload); err != nil {
		return nil, err
	}
	var result map[int64]*service.OpsErrorRecovery
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if result[id] == nil {
			result[id] = &service.OpsErrorRecovery{State: "unverified", Reason: "unverified"}
		}
	}
	return result, nil
}

func buildErrorRecordRecoveryQuery() string {
	return `WITH recovery_input AS (SELECT DISTINCT unnest($1::bigint[]) AS id),
 recovery_possible AS MATERIALIZED (` + recoveryCandidatesSQL("recovery_input i JOIN ops_error_logs e ON e.id=i.id", "", "$2", "$3", "NULL::text", recoveryEligible("e")) +
		`), recovery_candidates AS MATERIALIZED (SELECT * FROM recovery_possible)` + recoveryStatesCTEs("$2", "$3", false) +
		` SELECT COALESCE(jsonb_object_agg(candidate_id,recovery),'{}'::jsonb) FROM recovery_states`
}

// Used in page projection. Evaluate the expensive zero-status case only for
// current-page candidates, not every row in the ordinary history range.
func opsErrorRecordCategory(a string) string {
	return fmt.Sprintf(`CASE WHEN %[1]s.status_code=499 AND NOT %[2]s THEN 'client_cancelled'
 WHEN %[1]s.error_owner='client' AND COALESCE(%[1]s.is_business_limited,false) THEN 'business_rejected'
 WHEN %[1]s.status_code>=400 OR %[1]s.error_type='cyber_policy' THEN 'request_failed'
 WHEN %[3]s THEN 'upstream_recovery_record'
 WHEN %[1]s.error_owner='provider' THEN 'upstream_unverified'
 ELSE '' END`, a, recoveryUpstreamEvidence(a), recoveryRecordPredicate(a))
}

// Recovery JSON is internal to the list query. Its keys are not used as
// authorization credentials or exposed in any write API.
func recoveryJSONFields(prefix string) string {
	return strings.Join([]string{
		"'recovery_candidate_id'," + prefix + ".id",
		"'recovery_candidate_at'," + prefix + ".created_at",
		"'recovery_scope_key'," + prefix + ".scope_key",
	}, ",")
}
