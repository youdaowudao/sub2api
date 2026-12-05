package repository

import (
	"encoding/json"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Fixed-key, non-casting predicates. A malformed JSON value is not a
// confirmed cost. Both rows and count use the same SQL state and flags.
var videoRelayBillingKnownFlagsSQL = func() string {
	raw, _ := json.Marshal(service.VideoRelayBillingFlagNames())
	return "'" + string(raw) + "'::jsonb"
}()

func videoRelayCostProjectionValid(cost string) string {
	checks := []string{"jsonb_typeof(" + cost + ")='object'", "jsonb_typeof(" + cost + "->'flags')='array'", cost + "->'flags' <@ " + videoRelayBillingKnownFlagsSQL,
		cost + "->>'net_quality' IN ('unknown','observed','final')", cost + "->>'cost_source' IN ('unknown','fixed_estimate','final_net','seconds_estimate','maximum_estimate')",
		cost + "->>'stats_cost_source' IN ('','legacy_unknown','fixed_estimate','final_net','seconds_estimate','maximum_estimate')",
		"(" + cost + "->>'net_quality'='final' OR (" + cost + "->'net_cost'='null'::jsonb AND " + cost + "->'actual_profit'='null'::jsonb AND " + cost + "->'cost_difference'='null'::jsonb))",
	}
	for _, field := range []string{"estimated_at_quantity", "maximum_estimate", "net_cost", "cost_difference", "actual_profit", "estimated_profit", "stats_cost"} {
		path := cost + "->'" + field + "'"
		pattern := "^[0-9]{1,90}[.][0-9]{8}$"
		if field == "cost_difference" || field == "actual_profit" || field == "estimated_profit" {
			pattern = "^-?[0-9]{1,90}[.][0-9]{8}$"
		}
		checks = append(checks, "("+path+"='null'::jsonb OR (jsonb_typeof("+path+")='string' AND "+cost+"->>'"+field+"' ~ '"+pattern+"'))")
	}
	micro := cost + "->'micro'"
	// A sub-unit amount can round to zero or to one display unit. The
	// separate sign must agree with the rounded value and the field's domain.
	microAmount := cost + "->>m.k"
	validMicro := "COALESCE((m.v='\"+\"'::jsonb AND " + microAmount + " IN ('0.00000000','0.00000001') OR m.v='\"-\"'::jsonb AND m.k IN ('cost_difference','actual_profit','estimated_profit') AND " + microAmount + " IN ('0.00000000','-0.00000001')),false)"
	checks = append(checks, "("+micro+" IS NULL OR (jsonb_typeof("+micro+")='object' AND NOT EXISTS (SELECT 1 FROM jsonb_each(CASE WHEN jsonb_typeof("+micro+")='object' THEN "+micro+" ELSE '{}'::jsonb END) AS m(k,v) WHERE m.k NOT IN ('estimated_at_quantity','maximum_estimate','net_cost','cost_difference','actual_profit','estimated_profit','stats_cost') OR NOT "+validMicro+")))")
	return "COALESCE((" + strings.Join(checks, " AND ") + "),false)"
}

const videoRelayCostSummaryJSON = "(billing_reconciliation->'summary')"
const videoRelayCostSummaryFieldsJSON = videoRelayCostSummaryJSON + "->'costs'"
const videoRelayReviewAttemptJSON = "(billing_review->'last_attempt')"
const videoRelayReviewAttemptCostsJSON = videoRelayReviewAttemptJSON + "->'costs'"
const videoRelayReviewSuccessJSON = "(billing_review->'last_success')"

func videoRelayCostIsVerifiedSQL(cost string) string {
	return "COALESCE((" + cost + "->'flags' <@ '[\"free_group_cost\"]'::jsonb AND jsonb_typeof(" + cost + "->'net_cost')='string' AND " + cost + "->>'net_quality'='final'),false)"
}

// Display times are emitted in UTC by Go. Validate the bounded RFC3339
// format and calendar days without casting untrusted data or requiring PG16.
func videoRelayDisplayTimeValidSQL(path string) string {
	date := "([0-9]{4}-((0[13578]|1[02])-(0[1-9]|[12][0-9]|3[01])|(0[469]|11)-(0[1-9]|[12][0-9]|30)|02-(0[1-9]|1[0-9]|2[0-8]))|([0-9]{2}(0[48]|[2468][048]|[13579][26])|(0[48]|[2468][048]|[13579][26])00)-02-29)"
	return "(jsonb_typeof(" + path + ")='string' AND (" + path + " #>> '{}') ~ '^" + date + "T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]([.][0-9]{1,9})?Z$' AND (" + path + " #>> '{}') <> '0001-01-01T00:00:00Z')"
}
func videoRelayReviewEntryValidSQL(entry string) string {
	return "COALESCE((jsonb_typeof(" + entry + ")='object' AND " + videoRelayDisplayTimeValidSQL(entry+"->'checked_at'") + " AND " + entry + "->>'outcome' IN ('confirmed','unverified') AND " + videoRelayCostProjectionValid(entry+"->'costs'") + "),false)"
}

var videoRelaySettlementSummaryValidSQL = `COALESCE(billing_reconciliation->>'version'='1' AND jsonb_typeof(billing_reconciliation->'version')='number'
 AND billing_reconciliation->>'log_attempts' IN ('0','1','2','3') AND jsonb_typeof(billing_reconciliation->'log_attempts')='number'
 AND ` + videoRelayDisplayTimeValidSQL(videoRelayCostSummaryJSON+"->'settled_basis_at'") + `
 AND ` + videoRelayCostSummaryJSON + `->>'admin_state' IN ('verified','alert')
 AND ` + videoRelayCostProjectionValid(videoRelayCostSummaryFieldsJSON) + `
 AND (` + videoRelayCostSummaryJSON + `->>'admin_state'<>'verified' OR ` + videoRelayCostIsVerifiedSQL(videoRelayCostSummaryFieldsJSON) + `),false)`

var videoRelayManualReviewValidSQL = `COALESCE(billing_review->>'version'='1' AND jsonb_typeof(billing_review->'version')='number' AND
 (jsonb_typeof(billing_review->'admission_profile') IN ('object','null')) AND
 (jsonb_typeof(` + videoRelayReviewAttemptJSON + `)='null' AND COALESCE(billing_review->>'review_state','')='' AND jsonb_typeof(billing_review->'last_success')='null' AND jsonb_typeof(billing_review->'last_verified_reference')='null'
 OR (` + videoRelayReviewEntryValidSQL(videoRelayReviewAttemptJSON) + ` AND billing_review->>'review_state' IN ('verified','alert','unverified')
  AND (billing_review->>'review_state'<>'verified' OR (` + videoRelayReviewAttemptJSON + `->>'outcome'='confirmed' AND ` + videoRelayCostIsVerifiedSQL(videoRelayReviewAttemptCostsJSON) + `))
  AND (jsonb_typeof(` + videoRelayReviewSuccessJSON + `)='null' OR (` + videoRelayReviewEntryValidSQL(videoRelayReviewSuccessJSON) + ` AND ` + videoRelayReviewSuccessJSON + `->>'outcome'='confirmed' AND jsonb_typeof(` + videoRelayReviewSuccessJSON + `->'costs'->'net_cost')='string'))
  AND (jsonb_typeof(billing_review->'last_verified_reference')='null' OR (jsonb_typeof(billing_review->'last_verified_reference')='object'
       AND ` + videoRelayDisplayTimeValidSQL("billing_review->'last_verified_reference'->'checked_at'") + ` AND jsonb_typeof(billing_review->'last_verified_reference'->'reference_seconds')='string'
       AND billing_review->'last_verified_reference'->>'reference_seconds' ~ '^[0-9]{1,32}([.][0-9]{1,2})?$')))),false)`

var videoRelayBillingInvalidSQL = "(billing_snapshot IS NOT NULL AND billing_state='charged' AND NOT " + videoRelaySettlementSummaryValidSQL + " OR billing_review IS NOT NULL AND NOT " + videoRelayManualReviewValidSQL + ")"

var videoRelayBillingCheckStateSQL = `CASE
 WHEN billing_snapshot IS NOT NULL AND billing_state='held' AND billing_completion_observed_at IS NOT NULL THEN 'pending'
 WHEN sent_at IS NULL OR billing_state='held' THEN 'not_due'
 WHEN ` + videoRelayBillingInvalidSQL + ` THEN 'alert'
 WHEN ` + videoRelayCostSummaryJSON + `->>'admin_state'='alert' OR billing_review->>'review_state' IN ('alert','unverified') THEN 'alert'
 WHEN ` + videoRelayCostSummaryJSON + `->>'admin_state'='verified' OR billing_review->>'review_state'='verified' THEN 'verified'
 ELSE 'unchecked' END`

var videoRelayBillingFlagsSQL = "(CASE WHEN " + videoRelaySettlementSummaryValidSQL + " THEN " + videoRelayCostSummaryFieldsJSON + "->'flags' ELSE '[]'::jsonb END || CASE WHEN " + videoRelayManualReviewValidSQL + " THEN COALESCE(" + videoRelayReviewAttemptCostsJSON + "->'flags','[]'::jsonb) ELSE '[]'::jsonb END || CASE WHEN " + videoRelayBillingInvalidSQL + " THEN '[\"evidence_unreadable\"]'::jsonb ELSE '[]'::jsonb END)"
