package service

import (
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"time"

	"github.com/shopspring/decimal"
)

// Explicit safe projections. Neither frozen contracts, identity hashes, raw
// log content nor credentials are serialized by either administrator role.
type VideoRelayBillingCheck struct {
	State      string                        `json:"state"`
	Flags      []string                      `json:"flags"`
	CanReview  bool                          `json:"can_review"`
	Settlement *VideoRelayBillingCheckEntry  `json:"settlement"`
	Review     *VideoRelayBillingCheckReview `json:"review"`
}
type VideoRelayBillingCheckEntry struct {
	VideoRelayBillingCostSummary
	FixedEstimate    *string    `json:"fixed_estimate,omitempty"`
	Basis            string     `json:"basis,omitempty"`
	ReferenceSeconds *string    `json:"reference_seconds"`
	CheckedAt        *time.Time `json:"checked_at"`
	Outcome          string     `json:"outcome,omitempty"`
	Reason           string     `json:"reason,omitempty"`
	Quota            *string    `json:"quota,omitempty"`
	ExpectedQPU      string     `json:"expected_qpu,omitempty"`
	ObservedQPU      string     `json:"observed_qpu,omitempty"`
	UnitFactor       string     `json:"unit_factor,omitempty"`
	Version          string     `json:"upstream_version,omitempty"`
	Coverage         *int       `json:"coverage,omitempty"`
	Shape            string     `json:"shape,omitempty"`
	AdjustmentCount  *int       `json:"adjustment_count,omitempty"`
	CandidateTotal   string     `json:"candidate_total,omitempty"`
}
type VideoRelayBillingCheckReview struct {
	LastAttempt           *VideoRelayBillingCheckEntry     `json:"last_attempt"`
	LastSuccess           *VideoRelayBillingCheckEntry     `json:"last_success"`
	LastVerifiedReference *VideoRelayBillingCheckReference `json:"last_verified_reference"`
}
type VideoRelayBillingCheckReference struct {
	CheckedAt        time.Time `json:"checked_at"`
	ReferenceSeconds string    `json:"reference_seconds"`
}

var videoRelayBillingFlags = []string{
	"cost_deviation", "loss", "free_group_cost", "failed_provider_charge", "over_budget", "invalid_snapshot", "configuration_invalid_critical", "profile_invalid",
	"baseline_estimated", "baseline_suspect", "baseline_high", "baseline_incompatible", "reference_zero", "missing_evidence", "base_fallback",
	"version_changed", "quota_ratio_changed", "quota_ratio_unknown", "upstream_refunded_success", "changed_after_settlement", "changed_since_check",
	"review_unverified", "stats_cost_unrepresentable", "evidence_unreadable",
}

func VideoRelayBillingFlagNames() []string { return slices.Clone(videoRelayBillingFlags) }
func ValidVideoRelayBillingCheckFilter(v string) bool {
	return slices.Contains([]string{"", "pending", "unchecked", "verified", "alert", "not_due"}, v) || slices.Contains(videoRelayBillingFlags, v)
}

var videoRelayBillingMoneyPattern = regexp.MustCompile(`^-?[0-9]{1,90}\.[0-9]{8}$`)

func safeVideoRelayBillingMoney(p *string, signed bool) *string {
	if p == nil || !videoRelayBillingMoneyPattern.MatchString(*p) || !signed && (*p)[0] == '-' {
		return nil
	}
	return p
}
func safeVideoRelayBillingSeconds(p *string) *string {
	if p == nil || len(*p) > 32 || videoRelayRat(*p) == nil {
		return nil
	}
	return p
}
func safeVideoRelayBillingCosts(raw *VideoRelayBillingCostSummary) *VideoRelayBillingCostSummary {
	if raw == nil {
		return nil
	}
	out := *raw
	out.Flags = []string{}
	for _, f := range raw.Flags {
		if slices.Contains(videoRelayBillingFlags, f) {
			out.flag(f)
		} else {
			out.flag("evidence_unreadable")
		}
	}
	out.Micro = nil
	for k, v := range raw.Micro {
		if slices.Contains([]string{"estimated_at_quantity", "maximum_estimate", "net_cost", "cost_difference", "actual_profit", "estimated_profit", "stats_cost"}, k) && (v == "+" || v == "-") {
			if out.Micro == nil {
				out.Micro = map[string]string{}
			}
			out.Micro[k] = v
		} else {
			out.flag("evidence_unreadable")
		}
	}
	for _, p := range []**string{&out.EstimatedAtQuantity, &out.MaximumEstimate, &out.NetCost, &out.StatsCost} {
		if *p != nil && safeVideoRelayBillingMoney(*p, false) == nil {
			*p = nil
			out.flag("evidence_unreadable")
		}
	}
	for _, p := range []**string{&out.CostDifference, &out.ActualProfit, &out.EstimatedProfit} {
		if *p != nil && safeVideoRelayBillingMoney(*p, true) == nil {
			*p = nil
			out.flag("evidence_unreadable")
		}
	}
	if !slices.Contains([]string{"", "legacy_unknown", "fixed_estimate", "final_net", "seconds_estimate", "maximum_estimate"}, out.StatsCostSource) {
		out.StatsCostSource = "legacy_unknown"
		out.StatsCost = nil
		out.flag("evidence_unreadable")
	}
	if !slices.Contains([]string{"unknown", "fixed_estimate", "final_net", "seconds_estimate", "maximum_estimate"}, out.CostSource) {
		out.CostSource = "unknown"
		out.flag("evidence_unreadable")
	}
	if !slices.Contains([]string{"unknown", "observed", "final"}, out.NetQuality) {
		out.NetQuality = "unknown"
		out.NetCost = nil
		out.flag("evidence_unreadable")
	}
	if out.NetQuality != "final" {
		out.NetCost = nil
		out.ActualProfit = nil
		out.CostDifference = nil
	}
	if len(out.Micro) > 0 {
		for key, value := range map[string]*string{
			"estimated_at_quantity": out.EstimatedAtQuantity, "maximum_estimate": out.MaximumEstimate,
			"net_cost": out.NetCost, "cost_difference": out.CostDifference,
			"actual_profit": out.ActualProfit, "estimated_profit": out.EstimatedProfit, "stats_cost": out.StatsCost,
		} {
			if sign, present := out.Micro[key]; present && !validVideoRelayDisplayMicro(key, sign, value) {
				delete(out.Micro, key)
				out.flag("evidence_unreadable")
			}
		}
	}
	return &out
}

func validVideoRelayDisplayMicro(key, sign string, value *string) bool {
	if value == nil {
		return false
	}
	if sign == "+" {
		return *value == "0.00000000" || *value == "0.00000001"
	}
	return sign == "-" && slices.Contains([]string{"cost_difference", "actual_profit", "estimated_profit"}, key) && (*value == "0.00000000" || *value == "-0.00000001")
}

func videoRelaySafeCheckEntry(cost *VideoRelayBillingCostSummary, f *VideoRelayBillingFacts, c *VideoRelayEvidenceContract, scoped bool) *VideoRelayBillingCheckEntry {
	cost = safeVideoRelayBillingCosts(cost)
	if cost == nil {
		return nil
	}
	out := &VideoRelayBillingCheckEntry{VideoRelayBillingCostSummary: *cost}
	if f != nil {
		if f.ReferenceQuality == "verified" {
			out.ReferenceSeconds = safeVideoRelayBillingSeconds(f.ReferenceSeconds)
		}
		if !scoped {
			if f.NetQuota != nil {
				if _, ok := strictNonnegativeQuota([]byte(*f.NetQuota)); ok {
					out.Quota = f.NetQuota
				}
			}
			if validEvidenceASCII(f.Version, 128) {
				out.Version = f.Version
			}
			if validEvidenceASCII(f.ObservedQPU, 20) {
				out.ObservedQPU = f.ObservedQPU
			}
			if f.Coverage.Count >= 0 && f.Coverage.Count <= 1000 {
				v := f.Coverage.Count
				out.Coverage = &v
			}
			if slices.Contains([]string{"initial", "adjustments", "refund"}, f.Shape) {
				out.Shape = f.Shape
			}
			if f.AdjustmentCount >= 0 && f.AdjustmentCount < 1000 {
				v := f.AdjustmentCount
				out.AdjustmentCount = &v
			}
		}
	}
	if !scoped && c != nil {
		out.ExpectedQPU = c.ExpectedQPU
		out.UnitFactor = c.UnitFactor
	}
	return out
}
func videoRelaySafeReviewEntry(e *VideoRelayBillingReviewEntry, c *VideoRelayEvidenceContract, scoped bool) *VideoRelayBillingCheckEntry {
	if e == nil {
		return nil
	}
	out := videoRelaySafeCheckEntry(e.Costs, e.Facts, c, scoped)
	if out == nil {
		return nil
	}
	out.CheckedAt = &e.CheckedAt
	if validVideoRelayEvidenceReason(e.Reason) {
		out.Reason = e.Reason
	}
	if slices.Contains([]string{"confirmed", "unverified"}, e.Outcome) {
		out.Outcome = e.Outcome
	}
	// A click does not revise the actual usage-log statistic.
	out.StatsCost = nil
	out.StatsCostSource = ""
	return out
}

func videoRelayFixedCheck(task *VideoRelayTask) *VideoRelayBillingCheckEntry {
	out := &VideoRelayBillingCostSummary{StatsCostSource: "legacy_unknown", CostSource: "unknown", NetQuality: "unknown", Flags: []string{}}
	var fixed *string
	if estimated := videoRelayFixedEstimate(task); estimated != nil {
		fixed = out.text("fixed_estimate", estimated)
		out.CostSource = "fixed_estimate"
		if task.BillingState == VideoRelayCharged {
			out.StatsCost = out.text("stats_cost", estimated)
			out.StatsCostSource = "fixed_estimate"
			out.EstimatedAtQuantity = out.text("estimated_at_quantity", estimated)
			if charged := task.billingChargedRat(); charged != nil {
				out.EstimatedProfit = out.text("estimated_profit", ratSub(charged, estimated))
			}
		}
	}
	return &VideoRelayBillingCheckEntry{VideoRelayBillingCostSummary: *out, FixedEstimate: fixed, Basis: "fixed", CheckedAt: task.SettledAt}
}

// The management SELECT validates its display fields and classifies each row
// before paging. Decode those fields independently from optional internal
// metadata, so an unrelated private field cannot change the filter result.
// The manual check and the money transaction still use the strict decoders.
func videoRelayReadDisplayField[T any](fields map[string]json.RawMessage, key string, dest *T) {
	var value T
	if json.Unmarshal(fields[key], &value) == nil {
		*dest = value
	}
}

func videoRelayDisplaySummary(raw []byte) *VideoRelayBillingSummary {
	var outer, fields map[string]json.RawMessage
	if json.Unmarshal(raw, &outer) != nil || json.Unmarshal(outer["summary"], &fields) != nil || fields == nil {
		return nil
	}
	s := &VideoRelayBillingSummary{}
	videoRelayReadDisplayField(fields, "costs", &s.Costs)
	videoRelayReadDisplayField(fields, "settled_basis_at", &s.SettledBasisAt)
	videoRelayReadDisplayField(fields, "facts", &s.Facts)
	videoRelayReadDisplayField(fields, "expected_qpu", &s.ExpectedQPU)
	videoRelayReadDisplayField(fields, "unit_factor", &s.UnitFactor)
	videoRelayReadDisplayField(fields, "candidate_total", &s.CandidateTotal)
	videoRelayReadDisplayField(fields, "candidate_over_limit", &s.CandidateOverLimit)
	videoRelayReadDisplayField(fields, "reason", &s.Reason)
	return s
}

func DecodeVideoRelayBillingReviewProjection(raw []byte) *VideoRelayBillingReview {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil
	}
	entry := func(key string) *VideoRelayBillingReviewEntry {
		var e map[string]json.RawMessage
		if json.Unmarshal(fields[key], &e) != nil || e == nil {
			return nil
		}
		out := &VideoRelayBillingReviewEntry{}
		videoRelayReadDisplayField(e, "checked_at", &out.CheckedAt)
		videoRelayReadDisplayField(e, "outcome", &out.Outcome)
		videoRelayReadDisplayField(e, "reason", &out.Reason)
		videoRelayReadDisplayField(e, "costs", &out.Costs)
		videoRelayReadDisplayField(e, "facts", &out.Facts)
		return out
	}
	r := &VideoRelayBillingReview{LastAttempt: entry("last_attempt"), LastSuccess: entry("last_success")}
	videoRelayReadDisplayField(fields, "review_state", &r.ReviewState)
	videoRelayReadDisplayField(fields, "admission_profile", &r.AdmissionProfile)
	if c := r.AdmissionProfile; c != nil && (!c.FixedNetOnly || !c.Valid(c.Model, c.Resolution)) {
		r.AdmissionProfile = nil
	}
	var ref map[string]json.RawMessage
	if json.Unmarshal(fields["last_verified_reference"], &ref) == nil && ref != nil {
		r.LastVerifiedReference = &VideoRelayBillingReviewReference{}
		videoRelayReadDisplayField(ref, "checked_at", &r.LastVerifiedReference.CheckedAt)
		videoRelayReadDisplayField(ref, "reference_seconds", &r.LastVerifiedReference.ReferenceSeconds)
	}
	return r
}

func BuildVideoRelayBillingCheck(task *VideoRelayTask, review *VideoRelayBillingReview, state string, flags []byte, scoped, canReview bool) *VideoRelayBillingCheck {
	out := &VideoRelayBillingCheck{State: state, Flags: []string{}, CanReview: canReview}
	var c *VideoRelayEvidenceContract
	if task.HasDynamicBilling() {
		if contract, err := task.EvidenceContract(); err == nil {
			c = contract
		}
		if s := videoRelayDisplaySummary(task.BillingReconciliationRaw); s != nil {
			if c == nil && !scoped && validEvidenceASCII(s.ExpectedQPU, 20) && len(s.UnitFactor) <= 64 && videoRelayRat(s.UnitFactor) != nil {
				// Display-only copy; never used to validate or price evidence.
				c = &VideoRelayEvidenceContract{ExpectedQPU: s.ExpectedQPU, UnitFactor: s.UnitFactor}
			}
			out.Settlement = videoRelaySafeCheckEntry(s.Costs, s.Facts, c, scoped)
			if out.Settlement != nil {
				out.Settlement.Basis = VideoRelayCustomerBilling(task).BasisValue()
				out.Settlement.CheckedAt = &s.SettledBasisAt
				out.Settlement.ReferenceSeconds = VideoRelayCustomerBilling(task).ReferenceSeconds
				if validVideoRelayEvidenceReason(s.Reason) {
					out.Settlement.Reason = s.Reason
				}
				if !scoped {
					// Admin lists need no full snapshot or proof; these
					// bounded display facts are already in the summary.
					if validEvidenceASCII(s.ExpectedQPU, 20) {
						out.Settlement.ExpectedQPU = s.ExpectedQPU
					}
					if len(s.UnitFactor) <= 64 && videoRelayRat(s.UnitFactor) != nil {
						out.Settlement.UnitFactor = s.UnitFactor
					}
					if s.CandidateOverLimit {
						out.Settlement.CandidateTotal = "≥10000000"
					} else if safeVideoRelayBillingMoney(&s.CandidateTotal, false) != nil {
						out.Settlement.CandidateTotal = s.CandidateTotal
					}
				}
			}
		}
		if out.Settlement == nil {
			costs := &VideoRelayBillingCostSummary{StatsCostSource: "legacy_unknown", CostSource: "unknown", NetQuality: "unknown", Flags: []string{}}
			if maximum := videoRelayFixedEstimate(task); maximum != nil {
				costs.MaximumEstimate = costs.text("maximum_estimate", maximum)
				costs.CostSource = "maximum_estimate"
			}
			out.Settlement = &VideoRelayBillingCheckEntry{VideoRelayBillingCostSummary: *costs}
		}
	} else {
		out.Settlement = videoRelayFixedCheck(task)
	}
	if review != nil {
		if !task.HasDynamicBilling() {
			c = review.AdmissionProfile
		}
		out.Review = &VideoRelayBillingCheckReview{LastAttempt: videoRelaySafeReviewEntry(review.LastAttempt, c, scoped), LastSuccess: videoRelaySafeReviewEntry(review.LastSuccess, c, scoped)}
		if v := review.LastVerifiedReference; task.HasDynamicBilling() && v != nil && safeVideoRelayBillingSeconds(&v.ReferenceSeconds) != nil {
			out.Review.LastVerifiedReference = &VideoRelayBillingCheckReference{CheckedAt: v.CheckedAt, ReferenceSeconds: v.ReferenceSeconds}
		}
	}
	applyVideoRelayBillingProjectionFlags(out, flags)
	if !slices.Contains([]string{"pending", "not_due", "unchecked", "verified", "alert"}, state) {
		out.State = "alert"
		if !slices.Contains(out.Flags, "evidence_unreadable") {
			out.Flags = append(out.Flags, "evidence_unreadable")
		}
	}
	return out
}

func (b VideoRelayBilling) BasisValue() string {
	if b.Basis == nil {
		return ""
	}
	return *b.Basis
}

// Exact source amount for fixed management views. The legacy floating
// estimate remains available to old callers.
func videoRelayStoredMoneyRat(text string) *big.Rat {
	if len(text) > 100 || !videoRelayBillingMoneyPattern.MatchString(text) {
		return nil
	}
	d, err := decimal.NewFromString(text)
	if err != nil || d.IsNegative() {
		return nil
	}
	return d.Rat()
}
func videoRelayEstimateFromText(text *string, fallback *float64) *big.Rat {
	if text != nil {
		return videoRelayStoredMoneyRat(*text)
	}
	if fallback != nil {
		return videoRelayStoredMoneyRat(VideoRelayMoneyText(*fallback))
	}
	return nil
}

// The SQL projection is also the filter source. Keep its derived invalid
// evidence flag in the safe DTO even when the invalid JSON was omitted.
func applyVideoRelayBillingProjectionFlags(out *VideoRelayBillingCheck, raw []byte) {
	if out == nil {
		return
	}
	var flags []string
	if json.Unmarshal(raw, &flags) != nil {
		return
	}
	// SQL is authoritative for membership, not a second Go classifier.
	out.Flags = []string{}
	for _, flag := range flags {
		if slices.Contains(videoRelayBillingFlags, flag) && !slices.Contains(out.Flags, flag) {
			out.Flags = append(out.Flags, flag)
		}
	}
}
