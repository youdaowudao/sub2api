package service

import (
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
		b.Basis = videoTextPtr("fixed")
	case VideoRelayRefunded:
		b.ChargedAmount = videoTextPtr("0.00000000")
		b.RefundedAmount = videoTextPtr(b.MaximumAmount)
	}
	return b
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
	if dg.GreaterThan(budget) || da.GreaterThan(h) || (t.RateMultiplier == 0 && !da.IsZero()) {
		return VideoRelaySettlementAmounts{}, ErrBatchImageSettlementCostExceedsHold
	}
	for _, amount := range []decimal.Decimal{dg, da, h, budget} {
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
