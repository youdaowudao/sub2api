package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/shopspring/decimal"
)

// VideoRelayBilling exposes customer amounts only. Nullable amounts distinguish
// unsettled tasks from a completed charge or refund of zero.
type VideoRelayBilling struct {
	State            string  `json:"state"`
	MaximumAmount    string  `json:"maximum_amount"`
	ChargedAmount    *string `json:"charged_amount"`
	RefundedAmount   *string `json:"refunded_amount"`
	Basis            *string `json:"basis"`
	ReferenceSeconds *string `json:"reference_seconds"`
}

func VideoRelayMoneyText(v float64) string { return decimal.NewFromFloat(v).StringFixed(8) }
func videoTextPtr(s string) *string        { return &s }

// SetVideoRelayAmountTexts is called on persisted projections. Never round-trip
// the display value through float64, even when old numeric fields are required.
func (t *VideoRelayTask) SetVideoRelayAmountTexts() error {
	h, err := decimal.NewFromString(t.HoldAmountText)
	if err != nil || h.IsNegative() {
		return errors.New("invalid video hold amount")
	}
	t.HoldAmount, _ = h.Float64()
	if t.TotalCostText != "" {
		g, err := decimal.NewFromString(t.TotalCostText)
		if err != nil || g.IsNegative() {
			return errors.New("invalid video total cost")
		}
		t.TotalCost, _ = g.Float64()
	}
	if t.ChargedAmountText != nil {
		a, err := decimal.NewFromString(*t.ChargedAmountText)
		if err != nil || a.IsNegative() || a.GreaterThan(h) || t.BillingState != VideoRelayCharged {
			return errors.New("invalid video charged amount")
		}
	}
	return nil
}

func VideoRelayCustomerBilling(t *VideoRelayTask) VideoRelayBilling {
	text := t.HoldAmountText
	if text == "" { // in-memory, unpersisted service fixtures
		text = VideoRelayMoneyText(t.HoldAmount)
	}
	h, err := decimal.NewFromString(text)
	if err != nil {
		return VideoRelayBilling{State: t.BillingState}
	}
	b := VideoRelayBilling{State: t.BillingState, MaximumAmount: h.StringFixed(8)}
	if t.BillingPending() {
		b.State = "reconciling"
	}
	switch t.BillingState {
	case VideoRelayCharged:
		a := h
		if t.ChargedAmountText != nil {
			a, err = decimal.NewFromString(*t.ChargedAmountText)
			if err != nil {
				return b
			}
		}
		b.ChargedAmount = videoTextPtr(a.StringFixed(8))
		b.RefundedAmount = videoTextPtr(h.Sub(a).StringFixed(8))
		if !t.HasDynamicBilling() {
			b.Basis = videoTextPtr("fixed")
		} else {
			basis, seconds := t.BillingBasis, t.BillingReferenceSeconds
			if t.BillingSnapshotRaw != nil {
				basis, seconds = videoRelayCustomerSummaryFields(t.BillingReconciliationRaw)
			}
			if basis != nil {
				switch *basis {
				case "reference_seconds", "reference_fee", "baseline_diff", "base_fallback":
					b.Basis = basis
					if *basis == "reference_seconds" && seconds != nil {
						if _, err := videoRelaySnapshotDecimal(*seconds, false); err == nil && len(*seconds) <= 32 {
							b.ReferenceSeconds = seconds
						}
					}
				}
			}
		}
	case VideoRelayRefunded:
		b.ChargedAmount = videoTextPtr("0.00000000")
		b.RefundedAmount = videoTextPtr(b.MaximumAmount)
	}
	return b
}

// Keep this minimal, typed customer projection in sync with
// repository.videoRelayBillingListFields. Unrelated internal fields aren't
// exposed or required for a customer-safe summary.
func videoRelayCustomerSummaryFields(raw []byte) (basis, seconds *string) {
	var obj struct {
		Version     int  `json:"version"`
		LogAttempts *int `json:"log_attempts"`
		Summary     struct {
			Basis            *string         `json:"basis"`
			ReferenceSeconds json.RawMessage `json:"reference_seconds"`
			Facts            json.RawMessage `json:"facts"`
		} `json:"summary"`
	}
	if json.Unmarshal(raw, &obj) != nil || obj.Version != 1 || obj.LogAttempts == nil || *obj.LogAttempts < 0 || *obj.LogAttempts > 3 {
		return nil, nil
	}
	basis = obj.Summary.Basis
	var facts struct {
		ReferenceQuality string          `json:"reference_quality"`
		ReferenceSeconds json.RawMessage `json:"reference_seconds"`
	}
	var summaryT, factT string
	if json.Unmarshal(obj.Summary.Facts, &facts) == nil && facts.ReferenceQuality == "verified" &&
		json.Unmarshal(obj.Summary.ReferenceSeconds, &summaryT) == nil &&
		json.Unmarshal(facts.ReferenceSeconds, &factT) == nil && summaryT != "" && summaryT == factT {
		seconds = &summaryT
	}
	return basis, seconds
}

type VideoRelaySettlementAmounts struct {
	TotalCost  float64
	ActualCost float64
}

// Resolve against the locked task, not a caller's stale copy.
func ResolveVideoRelaySettlementAmounts(t *VideoRelayTask, supplied *VideoRelaySettlementAmounts) (VideoRelaySettlementAmounts, error) {
	if supplied == nil {
		return VideoRelaySettlementAmounts{TotalCost: t.TotalCost, ActualCost: t.HoldAmount}, nil
	}
	g, a := supplied.TotalCost, supplied.ActualCost
	if math.IsNaN(g) || math.IsInf(g, 0) || math.IsNaN(a) || math.IsInf(a, 0) || g < 0 || a < 0 {
		return VideoRelaySettlementAmounts{}, errors.New("invalid video settlement amount")
	}
	dg, da := decimal.NewFromFloat(g).Round(8), decimal.NewFromFloat(a).Round(8)
	h, err := decimal.NewFromString(t.HoldAmountText)
	if err != nil {
		return VideoRelaySettlementAmounts{}, err
	}
	gt := t.TotalCostText
	if gt == "" {
		gt = VideoRelayMoneyText(t.TotalCost)
	}
	budget, err := decimal.NewFromString(gt)
	if err != nil {
		return VideoRelaySettlementAmounts{}, err
	}
	limit := decimal.NewFromInt(10000000)
	free := t.RateMultiplier == 0
	if t.HasDynamicBilling() {
		// The SQL multiplier is rounded to its historical precision; use the
		// original immutable decimal multiplier for dynamic zero-rate checks.
		var snap VideoRelayBillingSnapshot
		if json.Unmarshal(t.BillingSnapshotRaw, &snap) == nil {
			if m, e := videoRelaySnapshotDecimal(snap.RateMultiplier, false); e == nil {
				free = m.IsZero()
			}
		}
	}
	if dg.GreaterThan(budget) || da.GreaterThan(h) || (free && !da.IsZero()) {
		return VideoRelaySettlementAmounts{}, ErrBatchImageSettlementCostExceedsHold
	}
	// A corrupt dynamic snapshot must not strand an already generated
	// video. Only a zero settlement may use the legacy full-release
	// precision for an out-of-range hold; normal partial charges stay strict.
	precisionAmounts := []decimal.Decimal{dg, da, h, budget}
	if t.HasDynamicBilling() && dg.IsZero() && da.IsZero() {
		precisionAmounts = []decimal.Decimal{dg, da}
	}
	for _, amount := range precisionAmounts {
		f, _ := amount.Float64()
		if amount.IsNegative() || !amount.LessThan(limit) || !decimal.NewFromFloat(f).Equal(amount) {
			return VideoRelaySettlementAmounts{}, errors.New("video partial settlement exceeds exact monetary precision")
		}
	}
	g, _ = dg.Float64()
	a, _ = da.Float64()
	return VideoRelaySettlementAmounts{TotalCost: g, ActualCost: a}, nil
}

type VideoRelayInsufficientBalance struct{ Available string }

func (e *VideoRelayInsufficientBalance) Error() string {
	return ErrBatchImageInsufficientBalance.Error()
}
func (e *VideoRelayInsufficientBalance) Unwrap() error { return ErrBatchImageInsufficientBalance }

type VideoRelayReservationQuote struct {
	HasReference       bool    `json:"-"`
	RequiredAmount     string  `json:"required_amount"`
	BaseAmount         *string `json:"base_amount"`
	ReferenceMaxAmount *string `json:"reference_max_amount"`
	AvailableBalance   *string `json:"available_balance"`
	Shortfall          *string `json:"shortfall"`
}

func videoRelayReservationQuote(hold float64, hasRef bool, rules []VideoRelayPriceRule, seconds int, resolution string, multiplier float64) *VideoRelayReservationQuote {
	q := &VideoRelayReservationQuote{RequiredAmount: VideoRelayMoneyText(hold), HasReference: hasRef}
	if !hasRef {
		q.BaseAmount = videoTextPtr(q.RequiredAmount)
		q.ReferenceMaxAmount = videoTextPtr("0.00000000")
		return q
	}
	rule := MatchVideoRelayPriceRule(rules, resolution, seconds, false)
	if rule != nil {
		_, base, err := rule.Amount(seconds, multiplier)
		h, b := decimal.NewFromFloat(hold), decimal.NewFromFloat(base)
		if err == nil && !b.GreaterThan(h) {
			q.BaseAmount = videoTextPtr(b.StringFixed(8))
			q.ReferenceMaxAmount = videoTextPtr(h.Sub(b).StringFixed(8))
		}
	}
	return q
}

func videoRelayBalanceFailure(quote *VideoRelayReservationQuote, err error) *VideoRelayError {
	failure := &VideoRelayError{Status: http.StatusPaymentRequired, Code: "insufficient_balance", Message: "Your available balance is too low for this video. The request was not sent. 余额不足，本次未提交、未扣费。"}
	if errors.Is(err, ErrEnterpriseBalanceInsufficient) {
		failure.Message = ErrEnterpriseBalanceInsufficient.Message
		if quote != nil {
			q := *quote
			q.AvailableBalance, q.Shortfall = nil, nil
			failure.BillingDetail = &q
		}
		return failure
	}
	var balance *VideoRelayInsufficientBalance
	if quote == nil || !errors.As(err, &balance) {
		return failure
	}
	q := *quote
	h, e := decimal.NewFromString(q.RequiredAmount)
	b, e2 := decimal.NewFromString(balance.Available)
	if e != nil || e2 != nil {
		return failure
	}
	q.AvailableBalance = videoTextPtr(b.StringFixed(8))
	desc := fmt.Sprintf(" Maximum required: %s; available when checked: %s. 最高冻结金额%s，查询时可用余额%s。", q.RequiredAmount, *q.AvailableBalance, q.RequiredAmount, *q.AvailableBalance)
	if q.HasReference {
		desc += " Reference video pricing tier. 本次使用带参考视频的价档。"
	}
	if q.HasReference && q.BaseAmount != nil && q.ReferenceMaxAmount != nil {
		desc += fmt.Sprintf(" Base: %s; maximum additional fee: %s. 基础费用%s，附加费用最多%s。", *q.BaseAmount, *q.ReferenceMaxAmount, *q.BaseAmount, *q.ReferenceMaxAmount)
	}
	if h.GreaterThan(b) {
		q.Shortfall = videoTextPtr(h.Sub(b).StringFixed(8))
		failure.Message += desc + " Shortfall: " + *q.Shortfall + ". Recharge and retry. 尚差" + *q.Shortfall + "，请充值后重试。"
	} else {
		failure.Message = "The reservation did not complete; your available balance has changed. Please retry. 冻结未完成，查询时余额已变化，请重试，本次未提交、未扣费。" + desc
	}
	failure.BillingDetail = &q
	return failure
}
