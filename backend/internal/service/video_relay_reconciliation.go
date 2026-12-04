package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

const (
	VideoRelayBillingWindow   = 120 * time.Second
	videoRelayBillingAttempts = 3
)

type VideoRelayReconciliation struct {
	Version           int                       `json:"version"`
	LogAttempts       int                       `json:"log_attempts"`
	RatioOwnerAttempt *int                      `json:"ratio_owner_attempt,omitempty"`
	Facts             *VideoRelayBillingFacts   `json:"facts,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
	Summary           *VideoRelayBillingSummary `json:"summary,omitempty"`
}

type VideoRelayBillingSummary struct {
	AdminState            string                        `json:"admin_state,omitempty"`
	Costs                 *VideoRelayBillingCostSummary `json:"costs,omitempty"`
	Basis                 string                        `json:"basis"`
	ReferenceSeconds      *string                       `json:"reference_seconds,omitempty"`
	Facts                 *VideoRelayBillingFacts       `json:"facts,omitempty"`
	ActualUpstreamCost    *string                       `json:"actual_upstream_cost,omitempty"`
	BelowDisplayPrecision bool                          `json:"below_display_precision,omitempty"`
	ExpectedQPU           string                        `json:"expected_qpu,omitempty"`
	UnitFactor            string                        `json:"unit_factor,omitempty"`
	ProfileID             string                        `json:"profile_id,omitempty"`
	CandidateTotal        string                        `json:"candidate_total,omitempty"`
	CandidateOverLimit    bool                          `json:"candidate_over_limit,omitempty"`
	Flags                 []string                      `json:"flags,omitempty"`
	Reason                string                        `json:"reason,omitempty"`
	SettledBasisAt        time.Time                     `json:"settled_basis_at"`
}

func (s *VideoRelayBillingSummary) flag(name string) {
	if !slices.Contains(s.Flags, name) {
		s.Flags = append(s.Flags, name)
	}
}

type VideoRelayReconcileDecision struct {
	Facts   *VideoRelayBillingFacts
	Reason  string
	Attempt int
	// Saved facts can be reused after a failed money transaction without another GET.
	Saved bool
}
type VideoRelayReconcileFinish struct {
	Facts        *VideoRelayBillingFacts
	Attempt      int
	Reason       string
	ReleaseRatio bool
}
type VideoRelayReconciliationRepository interface {
	MarkVideoBillingCompletion(context.Context, *VideoRelayTask, *VideoRelayStatusIDObservation, bool, bool) (*VideoRelayTask, error)
	ReserveVideoReconcileAttempt(context.Context, *VideoRelayTask, bool) (*VideoRelayTask, error)
}

func (t *VideoRelayTask) BillingPending() bool {
	return t.HasDynamicBilling() && t.BillingState == VideoRelayHeld && t.BillingCompletionObservedAt != nil
}
func (t *VideoRelayTask) ReadReconciliation() (*VideoRelayReconciliation, error) {
	if len(t.BillingReconciliationRaw) == 0 {
		return nil, errors.New("missing video reconciliation")
	}
	// A missing/null durable counter cannot recreate the initial budget.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(t.BillingReconciliationRaw, &fields); err != nil || len(fields["log_attempts"]) == 0 || bytes.Equal(fields["log_attempts"], []byte("null")) {
		return nil, errors.New("missing video reconciliation budget")
	}
	var r VideoRelayReconciliation
	decoder := json.NewDecoder(bytes.NewReader(t.BillingReconciliationRaw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&r); err != nil {
		return nil, err
	}
	if r.Version != 1 || r.LogAttempts < 0 || r.LogAttempts > videoRelayBillingAttempts ||
		r.RatioOwnerAttempt != nil && (*r.RatioOwnerAttempt < 1 || *r.RatioOwnerAttempt > r.LogAttempts) ||
		r.Facts != nil && (r.Facts.Attempt < 1 || r.Facts.Attempt > r.LogAttempts) ||
		t.BillingState == VideoRelayHeld && r.Summary != nil {
		return nil, errors.New("invalid video reconciliation state")
	}
	if !validVideoRelayEvidenceReason(r.Reason) || r.Facts != nil && (!t.ReconcileFactsValid(r.Facts, r.LogAttempts) || !r.validRatioFact(r.Facts)) {
		return nil, errors.New("invalid persisted video reconciliation facts")
	}
	return &r, nil
}
func (r *VideoRelayReconciliation) validRatioFact(f *VideoRelayBillingFacts) bool {
	if f.ObservedQPU == "" && !f.RatioSubmitted {
		return true
	}
	return r.RatioOwnerAttempt != nil && *r.RatioOwnerAttempt == f.Attempt
}

func (t *VideoRelayTask) EvidenceContract() (*VideoRelayEvidenceContract, error) {
	s, err := t.DynamicBillingSnapshot()
	if err != nil {
		return nil, err
	}
	if s.EvidenceProfile == nil || s.EvidenceProfile.FixedNetOnly || !s.EvidenceProfile.Valid(t.UpstreamModel, t.Resolution) {
		return nil, errors.New("invalid frozen video evidence contract")
	}
	return s.EvidenceProfile, nil
}

func (r *VideoRelayReconciliation) reserve(ratio bool) error {
	if r.LogAttempts >= videoRelayBillingAttempts {
		return errors.New("video evidence budget exhausted")
	}
	r.LogAttempts++
	if ratio && r.RatioOwnerAttempt == nil {
		n := r.LogAttempts
		r.RatioOwnerAttempt = &n
	}
	return nil
}
func NewVideoRelayReconciliation(grant, ratio bool) ([]byte, error) {
	r := &VideoRelayReconciliation{Version: 1}
	if grant {
		if err := r.reserve(ratio); err != nil {
			return nil, err
		}
	}
	return json.Marshal(r)
}
func NextVideoRelayReconcileAttempt(task *VideoRelayTask, ratio bool) ([]byte, error) {
	r, err := task.ReadReconciliation()
	if err != nil {
		return nil, err
	}
	if err = r.reserve(ratio); err != nil {
		return nil, err
	}
	return json.Marshal(r)
}
func (t *VideoRelayTask) ReconcileBudgetExhausted(now time.Time) bool {
	if t.BillingCompletionObservedAt == nil || !now.Before(t.BillingCompletionObservedAt.Add(VideoRelayBillingWindow)) {
		return true
	}
	r, err := t.ReadReconciliation()
	return err != nil || r.LogAttempts >= videoRelayBillingAttempts
}
func validVideoRelayEvidenceReason(reason string) bool {
	return slices.Contains([]string{"", "read_failed", "incomplete", "invalid_identity", "conflict", "no_record", "invalid_adjustment", "ambiguous_adjustment", "incomplete_adjustment", "upstream_refunded_success", "version_changed", "invalid_evidence", "configuration_invalid", "profile_invalid", "billing_budget_exhausted", "missing_evidence", "route_or_slot_unavailable", "quota_ratio_unknown", "quota_ratio_changed"}, reason)
}
func validVideoRelayFactFlags(f *VideoRelayBillingFacts) bool {
	if len(f.Flags) > 12 {
		return false
	}
	for _, flag := range f.Flags {
		if !slices.Contains([]string{"version_changed", "upstream_refunded_success", "baseline_incompatible", "reference_zero", "quota_ratio_changed", "quota_ratio_unknown"}, flag) {
			return false
		}
	}
	return true
}
func (t *VideoRelayTask) ReconcileFactsValid(f *VideoRelayBillingFacts, attempts int) bool {
	if f == nil || !validVideoRelayEvidenceReason(f.Reason) || !validVideoRelayFactFlags(f) || f.Coverage.Count < 0 || f.Coverage.Count > 1000 || f.AdjustmentCount < 0 || f.AdjustmentCount >= 1000 || t.BillingCompletionObservedAt == nil || f.Attempt < 1 || f.Attempt > attempts || f.Attempt > videoRelayBillingAttempts ||
		f.ObservedAt.Before(*t.BillingCompletionObservedAt) || !f.ObservedAt.Before(t.BillingCompletionObservedAt.Add(VideoRelayBillingWindow)) {
		return false
	}
	c, err := t.EvidenceContract()
	if err != nil || f.ContractHash != c.ContractHash {
		return false
	}
	if f.Coverage.HasMore != nil && *f.Coverage.HasMore || f.Coverage.Total != nil && *f.Coverage.Total != f.Coverage.Count {
		return false
	}
	if f.InitialQuota != nil {
		if _, ok := strictNonnegativeQuota(json.RawMessage(*f.InitialQuota)); !ok || f.InitialRecordTime <= 0 || f.Coverage.Count < 1 || f.Coverage.Count >= 1000 || f.AdjustmentCount >= f.Coverage.Count {
			return false
		}
	}
	if f.ReferenceQuality == "verified" {
		if !c.InitialReferenceSecondsFinal || f.Version != c.ExpectedVersion || f.ReferenceSeconds == nil || !f.BaselineCompatible || f.InitialQuota == nil || f.InitialRecordTime <= 0 || f.Coverage.Count < 1 || f.Coverage.Count >= 1000 {
			return false
		}
		if _, err := videoRelaySnapshotDecimal(*f.ReferenceSeconds, false); err != nil || len(*f.ReferenceSeconds) > 32 {
			return false
		}
	} else if f.ReferenceSeconds != nil || f.ReferenceQuality != "unknown" && f.ReferenceQuality != "conflict" {
		return false
	}
	switch f.NetQuality {
	case "final", "observed":
		if f.NetQuota == nil {
			return false
		}
		if _, ok := strictNonnegativeQuota(json.RawMessage(*f.NetQuota)); !ok {
			return false
		}
		if f.NetQuality == "final" && (f.Version != c.ExpectedVersion || f.InitialQuota == nil || f.InitialRecordTime <= 0 || f.Coverage.Count < 1 || f.Coverage.Count >= 1000 || !slices.Contains([]string{"initial", "adjustments"}, f.Shape)) {
			return false
		}
		if f.NetQuality == "observed" && f.Shape == "refund" && (f.InitialQuota == nil || f.AdjustmentCount != 1 || *f.NetQuota != "0") {
			return false
		}
		if f.NetQuality == "final" {
			if f.Shape == "initial" && (f.AdjustmentCount != 0 || *f.NetQuota != *f.InitialQuota) ||
				f.Shape == "adjustments" && f.AdjustmentCount < 1 {
				return false
			}
		}
	case "unknown":
		if f.NetQuota != nil {
			return false
		}
	default:
		return false
	}
	if f.RatioSubmitted && c.QuotaSource != "status" || f.ObservedQPU != "" && !f.RatioSubmitted {
		return false
	}
	if f.ObservedQPU != "" {
		n, e := strconv.ParseInt(f.ObservedQPU, 10, 64)
		if e != nil || n <= 0 || strconv.FormatInt(n, 10) != f.ObservedQPU {
			return false
		}
	}
	return true
}

// Finish updates only the existing owned row and never resets consumed log
// attempts. The ratio reservation is released only when Do was not called.
func MergeVideoRelayReconcileFinish(task *VideoRelayTask, finish *VideoRelayReconcileFinish) ([]byte, error) {
	if finish == nil {
		return task.BillingReconciliationRaw, nil
	}
	r, err := task.ReadReconciliation()
	if err != nil {
		return nil, err
	}
	if finish.Attempt != r.LogAttempts || finish.Attempt < 0 || finish.Attempt == 0 && (finish.Facts != nil || finish.ReleaseRatio) {
		return nil, errors.New("stale video billing attempt")
	}
	if finish.ReleaseRatio && finish.Facts != nil && (finish.Facts.ObservedQPU != "" || finish.Facts.RatioSubmitted) {
		return nil, errors.New("cannot release used ratio authorization")
	}
	if finish.ReleaseRatio && r.RatioOwnerAttempt != nil && *r.RatioOwnerAttempt == finish.Attempt {
		r.RatioOwnerAttempt = nil
	}
	if finish.Facts != nil {
		if !task.ReconcileFactsValid(finish.Facts, r.LogAttempts) || !r.validRatioFact(finish.Facts) || finish.Facts.Attempt != finish.Attempt {
			return nil, errors.New("invalid video billing facts")
		}
		r.Facts = finish.Facts
	}
	r.Reason = finish.Reason
	return json.Marshal(r)
}

func videoRelayRat(v string) *big.Rat {
	d, err := videoRelaySnapshotDecimal(v, false)
	if err != nil {
		return nil
	}
	return d.Rat()
}
func ratMul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }
func ratAdd(a, b *big.Rat) *big.Rat { return new(big.Rat).Add(a, b) }
func ratSub(a, b *big.Rat) *big.Rat { return new(big.Rat).Sub(a, b) }
func ratDiv(a, b *big.Rat) *big.Rat { return new(big.Rat).Quo(a, b) }
func ratInt(n int64) *big.Rat       { return new(big.Rat).SetInt64(n) }
func roundVideoRelayRat(r *big.Rat) decimal.Decimal {
	// All monetary values are nonnegative. Half-away-from-zero, exactly 8 places.
	n := new(big.Int).Mul(r.Num(), big.NewInt(100000000))
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(n, r.Denom(), rem)
	if new(big.Int).Lsh(rem, 1).Cmp(r.Denom()) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	return decimal.NewFromBigInt(q, -8)
}

// Compare exact costs; the first-release display threshold is shared with P4.
func videoRelayCostDeviation(actual, estimated *big.Rat) bool {
	d := new(big.Rat).Abs(ratSub(actual, estimated))
	threshold := ratMul(estimated, new(big.Rat).SetFrac64(5, 100))
	minimum := new(big.Rat).SetFrac64(1, 100)
	if threshold.Cmp(minimum) < 0 {
		threshold = minimum
	}
	return d.Cmp(threshold) > 0
}

func quantizedVideoRelayRat(r *big.Rat) (float64, error) {
	if r.Sign() < 0 || r.Cmp(ratInt(videoRelayDynamicAmountLimit)) >= 0 {
		return 0, errors.New("video reconciliation amount out of range")
	}
	return videoRelayDynamicAmount(roundVideoRelayRat(r))
}

func videoRelayBaseFallback(task *VideoRelayTask) (VideoRelaySettlementAmounts, bool) {
	var s VideoRelayBillingSnapshot
	if json.Unmarshal(task.BillingSnapshotRaw, &s) != nil || s.Version != 1 || s.Mode != VideoRelayReferenceSecondsMode {
		return VideoRelaySettlementAmounts{}, false
	}
	bs, err := videoRelaySnapshotDecimal(s.BaseSale, true)
	if err != nil {
		return VideoRelaySettlementAmounts{}, false
	}
	m, err := videoRelaySnapshotDecimal(s.RateMultiplier, false)
	if err != nil {
		return VideoRelaySettlementAmounts{}, false
	}
	g, e := videoRelayDynamicAmount(bs)
	a, e2 := videoRelayDynamicAmount(bs.Mul(m))
	if e != nil || e2 != nil {
		return VideoRelaySettlementAmounts{}, false
	}
	amt := VideoRelaySettlementAmounts{TotalCost: g, ActualCost: a}
	if _, err := ResolveVideoRelaySettlementAmounts(task, &amt); err != nil {
		return VideoRelaySettlementAmounts{}, false
	}
	return amt, true
}

// Pure calculator. Only the adapter can supply verified reference seconds,
// a final net amount or (for future verified adapters) an actual line item.
// No guessed reference count, live price or arbitrary markup is used.
func calculateVideoRelayReconciliation(task *VideoRelayTask, f *VideoRelayBillingFacts, referenceFee *big.Rat, reason string) (VideoRelaySettlementAmounts, *VideoRelayBillingSummary) {
	out := &VideoRelayBillingSummary{Basis: "base_fallback", Reason: reason, Facts: f}
	safe := func() (VideoRelaySettlementAmounts, *VideoRelayBillingSummary) {
		out.Basis = "base_fallback"
		out.ReferenceSeconds = nil
		out.flag("base_fallback")
		amount, ok := videoRelayBaseFallback(task)
		if !ok {
			out.flag("configuration_invalid_critical")
		}
		return amount, out
	}
	snap, err := task.DynamicBillingSnapshot()
	if err != nil {
		out.flag("configuration_invalid_critical")
		return safe()
	}
	c := snap.EvidenceProfile
	if c == nil || c.FixedNetOnly || !c.Valid(task.UpstreamModel, task.Resolution) {
		out.flag("profile_invalid")
		return safe()
	}
	out.ExpectedQPU, out.UnitFactor, out.ProfileID = c.ExpectedQPU, c.UnitFactor, c.ID
	if f != nil {
		out.Flags = slices.Clone(f.Flags)
		if f.ReferenceQuality == "verified" && f.ReferenceSeconds != nil {
			out.ReferenceSeconds = f.ReferenceSeconds
		}
	}
	bs, bc, ps, pc, m, cap := videoRelayRat(snap.BaseSale), videoRelayRat(snap.BaseCost), videoRelayRat(snap.ReferenceSale), videoRelayRat(snap.ReferenceCost), videoRelayRat(snap.RateMultiplier), videoRelayRat(snap.ReferenceCap)
	maxG := ratAdd(bs, ratMul(ps, cap))
	candidate := new(big.Rat).Set(bs)
	actual := f.actualCost(c)
	if actual != nil {
		amount := roundVideoRelayRat(actual).StringFixed(8)
		out.ActualUpstreamCost = &amount
		out.BelowDisplayPrecision = actual.Sign() > 0 && actual.Cmp(new(big.Rat).SetFrac64(1, 100000000)) < 0
	}
	switch {
	case out.ReferenceSeconds != nil:
		sec := videoRelayRat(*out.ReferenceSeconds)
		if sec == nil {
			return safe()
		}
		candidate = ratAdd(bs, ratMul(sec, ps))
		out.Basis = "reference_seconds"
		if actual != nil && f.BaselineCompatible && videoRelayCostDeviation(actual, ratAdd(bc, ratMul(pc, sec))) {
			out.flag("cost_deviation")
		}
		if sec.Cmp(cap) > 0 {
			out.flag("over_budget")
		}
	case referenceFee != nil && referenceFee.Sign() >= 0:
		candidate = ratAdd(bs, ratDiv(ratMul(referenceFee, ps), pc))
		out.Basis = "reference_fee"
	case actual != nil && f.BaselineCompatible:
		diff := ratSub(actual, bc)
		if diff.Sign() < 0 {
			diff = ratInt(0)
			out.flag("baseline_high")
		}
		if diff.Cmp(ratMul(pc, cap)) > 0 {
			out.flag("baseline_suspect")
			out.flag("over_budget")
		}
		candidate = ratAdd(bs, ratDiv(ratMul(diff, ps), pc))
		out.Basis = "baseline_diff"
	default:
		out.flag("base_fallback")
	}
	if candidate.Cmp(ratInt(videoRelayDynamicAmountLimit)) >= 0 {
		out.CandidateTotal = "≥10000000"
		out.CandidateOverLimit = true
	} else {
		out.CandidateTotal = roundVideoRelayRat(candidate).StringFixed(8)
	}
	if candidate.Cmp(maxG) > 0 {
		out.flag("over_budget")
		candidate = maxG
	}
	g, e := quantizedVideoRelayRat(candidate)
	a, e2 := quantizedVideoRelayRat(ratMul(candidate, m))
	if e != nil || e2 != nil {
		return safe()
	}
	amount := VideoRelaySettlementAmounts{TotalCost: g, ActualCost: a}
	if _, err := ResolveVideoRelaySettlementAmounts(task, &amount); err != nil {
		out.flag("configuration_invalid_critical")
		return safe()
	}
	return amount, out
}
func CalculateVideoRelayReconcileDecision(task *VideoRelayTask, d *VideoRelayReconcileDecision) (VideoRelaySettlementAmounts, *VideoRelayBillingSummary) {
	if d == nil {
		return calculateVideoRelayReconciliation(task, nil, nil, "missing_evidence")
	}
	return calculateVideoRelayReconciliation(task, d.Facts, nil, d.Reason)
}

// Called only while holding the original settlement transaction's task row.
func ValidateVideoRelayReconcileSettlement(current, expected *VideoRelayTask, decision *VideoRelayReconcileDecision, now time.Time) (VideoRelaySettlementAmounts, []byte, error) {
	if !current.BillingPending() || expected.TrackingLease == nil || decision == nil ||
		expected.BillingCompletionObservedAt == nil || !expected.BillingCompletionObservedAt.Equal(*current.BillingCompletionObservedAt) ||
		!bytes.Equal(current.BillingSnapshotRaw, expected.BillingSnapshotRaw) ||
		!bytes.Equal(current.BillingReconciliationRaw, expected.BillingReconciliationRaw) {
		return VideoRelaySettlementAmounts{}, nil, errors.New("video reconciliation is not owned")
	}
	state, stateErr := current.ReadReconciliation()
	contract, contractErr := current.EvidenceContract()
	if stateErr != nil {
		state = &VideoRelayReconciliation{Version: 1, LogAttempts: videoRelayBillingAttempts}
	}
	if decision.Facts != nil {
		if stateErr != nil || contractErr != nil || !current.ReconcileFactsValid(decision.Facts, state.LogAttempts) {
			return VideoRelaySettlementAmounts{}, nil, errors.New("invalid video settlement evidence")
		}
		if !state.validRatioFact(decision.Facts) {
			return VideoRelaySettlementAmounts{}, nil, errors.New("ratio was not authorized")
		}
		if decision.Saved {
			prior, _ := json.Marshal(state.Facts)
			next, _ := json.Marshal(decision.Facts)
			if !bytes.Equal(prior, next) {
				return VideoRelaySettlementAmounts{}, nil, errors.New("saved video facts changed")
			}
		} else if decision.Attempt != state.LogAttempts || decision.Facts.Attempt != decision.Attempt || !decision.Facts.ObservedAt.Equal(expected.BillingGrantedAt) {
			return VideoRelaySettlementAmounts{}, nil, errors.New("stale video evidence attempt")
		}
	}
	if stateErr == nil && contractErr == nil && !current.ReconcileBudgetExhausted(now) &&
		(decision.Facts == nil || !decision.Facts.canDecide(contract)) {
		return VideoRelaySettlementAmounts{}, nil, errors.New("video reconciliation is not ready")
	}
	actual, summary := CalculateVideoRelayReconcileDecision(current, decision)
	summary.Costs = BuildVideoBillingCostSummary(current, contract, decision.Facts, videoRelayStoredMoneyRat(VideoRelayMoneyText(actual.ActualCost)), summary.Flags, summary.Basis, true)
	summary.AdminState = videoRelayAdminCostState(summary.Costs)
	summary.SettledBasisAt = now.UTC()
	state.Summary = summary
	state.Facts = nil
	state.Reason = decision.Reason
	raw, err := json.Marshal(state)
	return actual, raw, err
}
