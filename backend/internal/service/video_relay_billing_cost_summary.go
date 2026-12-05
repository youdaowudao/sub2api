package service

import (
	"math/big"
	"slices"

	"github.com/shopspring/decimal"
)

// These values are derived only from the immutable task and normalized facts.
// Monetary text is for display, never a source for later cost comparisons.
type VideoRelayBillingCostSummary struct {
	EstimatedAtQuantity *string           `json:"estimated_at_quantity"`
	MaximumEstimate     *string           `json:"maximum_estimate"`
	NetCost             *string           `json:"net_cost"`
	CostDifference      *string           `json:"cost_difference"`
	ActualProfit        *string           `json:"actual_profit"`
	EstimatedProfit     *string           `json:"estimated_profit"`
	StatsCost           *string           `json:"stats_cost"`
	StatsCostSource     string            `json:"stats_cost_source"`
	CostSource          string            `json:"cost_source"`
	NetQuality          string            `json:"net_quality"`
	Micro               map[string]string `json:"micro,omitempty"`
	Flags               []string          `json:"flags"`
}

func (s *VideoRelayBillingCostSummary) flag(flag string) {
	if !slices.Contains(s.Flags, flag) {
		s.Flags = append(s.Flags, flag)
	}
}

func videoRelaySignedMoney(v *big.Rat) string {
	if v.Sign() < 0 {
		return roundVideoRelayRat(new(big.Rat).Neg(v)).Neg().StringFixed(8)
	}
	return roundVideoRelayRat(v).StringFixed(8)
}

func (s *VideoRelayBillingCostSummary) text(name string, val *big.Rat) *string {
	if val == nil {
		return nil
	}
	if val.Sign() != 0 && new(big.Rat).Abs(val).Cmp(new(big.Rat).SetFrac64(1, 100000000)) < 0 {
		if s.Micro == nil {
			s.Micro = map[string]string{}
		}
		sign := "+"
		if val.Sign() < 0 {
			sign = "-"
		}
		s.Micro[name] = sign
	}
	return videoTextPtr(videoRelaySignedMoney(val))
}

func videoRelayAdminCostState(s *VideoRelayBillingCostSummary) string {
	if s == nil || s.NetCost == nil {
		return "alert"
	}
	for _, flag := range s.Flags {
		if flag != "free_group_cost" {
			return "alert"
		}
	}
	return "verified"
}

func videoRelayFixedEstimate(t *VideoRelayTask) *big.Rat {
	return videoRelayEstimateFromText(t.UpstreamCostText, t.UpstreamCost)
}

// Used by locked settlement and by the independent manual review. No live
// prices, quoted upstream prices or inferred seconds enter the comparison.
func BuildVideoBillingCostSummary(task *VideoRelayTask, contract *VideoRelayEvidenceContract, facts *VideoRelayBillingFacts, charged *big.Rat, flags []string, basis string, successful bool) *VideoRelayBillingCostSummary {
	out := &VideoRelayBillingCostSummary{StatsCostSource: "legacy_unknown", CostSource: "unknown", NetQuality: "unknown", Flags: []string{}}
	for _, flag := range flags {
		out.flag(flag)
	}
	if facts != nil {
		out.NetQuality = facts.NetQuality
		for _, flag := range facts.Flags {
			out.flag(flag)
		}
	}
	var e, maximum *big.Rat
	free := task.RateMultiplier == 0
	if task.HasDynamicBilling() {
		maximum = videoRelayFixedEstimate(task)
		if snapshot, err := task.DynamicBillingSnapshot(); err == nil {
			bc, pc, cap := videoRelayRat(snapshot.BaseCost), videoRelayRat(snapshot.ReferenceCost), videoRelayRat(snapshot.ReferenceCap)
			maximum = ratAdd(bc, ratMul(pc, cap))
			free = videoRelayRat(snapshot.RateMultiplier).Sign() == 0
			if facts != nil && facts.ReferenceQuality == "verified" && facts.BaselineCompatible && facts.ReferenceSeconds != nil {
				if sec := videoRelayRat(*facts.ReferenceSeconds); sec != nil {
					if successful {
						e = ratAdd(bc, ratMul(pc, sec))
					}
					if sec.Cmp(cap) > 0 {
						out.flag("over_budget")
					}
				}
			}
		} else {
			out.flag("invalid_snapshot")
		}
		out.MaximumEstimate = out.text("maximum_estimate", maximum)
	} else if successful {
		e = videoRelayFixedEstimate(task)
	}
	out.EstimatedAtQuantity = out.text("estimated_at_quantity", e)
	actual := facts.actualCost(contract)
	out.NetCost = out.text("net_cost", actual)
	switch {
	case actual != nil:
		out.CostSource = "final_net"
	case e != nil:
		out.CostSource = "seconds_estimate"
		if !task.HasDynamicBilling() {
			out.CostSource = "fixed_estimate"
		}
	case maximum != nil:
		out.CostSource = "maximum_estimate"
	}
	if actual == nil {
		out.flag("missing_evidence")
	}
	if basis == "baseline_diff" {
		out.flag("baseline_estimated")
	}
	if slices.Contains(out.Flags, "configuration_invalid_critical") {
		out.flag("invalid_snapshot")
	}
	if facts != nil && facts.NetQuality == "final" && facts.NetQuota != nil && *facts.NetQuota != "0" && !successful {
		out.flag("failed_provider_charge")
	}
	if e != nil && actual != nil {
		out.CostDifference = out.text("cost_difference", ratSub(actual, e))
		if videoRelayCostDeviation(actual, e) {
			out.flag("cost_deviation")
		}
	}
	if charged != nil {
		if actual != nil {
			out.ActualProfit = out.text("actual_profit", ratSub(charged, actual))
			if successful && actual.Cmp(charged) > 0 {
				if free {
					out.flag("free_group_cost")
				} else {
					out.flag("loss")
				}
			}
		}
		if e != nil {
			out.EstimatedProfit = out.text("estimated_profit", ratSub(charged, e))
		}
	}
	if successful {
		if task.HasDynamicBilling() {
			for _, source := range []struct {
				value *big.Rat
				name  string
			}{{actual, "final_net"}, {e, "seconds_estimate"}, {maximum, "maximum_estimate"}} {
				if source.value == nil {
					continue
				}
				amount := roundVideoRelayRat(source.value)
				if _, err := videoRelayDynamicAmount(amount); err != nil {
					out.flag("stats_cost_unrepresentable")
					continue
				}
				out.StatsCost = videoTextPtr(amount.StringFixed(8))
				out.StatsCostSource = source.name
				break
			}
		} else if e != nil {
			out.StatsCost = out.text("stats_cost", e)
			out.StatsCostSource = "fixed_estimate"
		}
	}
	return out
}

// Only the locked, freshly generated final summary can supply usage cost.
func (s *VideoRelayBillingCostSummary) UsageStatsCost() *float64 {
	if s == nil || s.StatsCost == nil {
		return nil
	}
	d, err := decimal.NewFromString(*s.StatsCost)
	if err != nil {
		return nil
	}
	f, err := videoRelayDynamicAmount(d)
	if err != nil {
		return nil
	}
	return &f
}
