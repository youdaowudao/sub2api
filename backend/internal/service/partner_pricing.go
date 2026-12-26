package service

import (
	"errors"

	"github.com/shopspring/decimal"
)

type PartnerPriceMode string

const (
	PartnerPricePercent PartnerPriceMode = "percent"
	PartnerPriceFixed   PartnerPriceMode = "fixed"
	PartnerPriceManual  PartnerPriceMode = "manual"
)

// A nil rule means +20%. An explicit 0% sells at cost (subject to fees).
// Value is a fraction (0.2 for 20%), a fixed multiplier increment, or a retail
// multiplier quoted at ReferenceRate. Never persist a rounded manual ratio.
type PartnerPriceRule struct {
	Mode          PartnerPriceMode
	Value         decimal.Decimal
	ReferenceRate decimal.Decimal
}

// PartnerPrice is the owner's quote. Customers receive only the selling rate.
type PartnerPrice struct {
	Purchase     decimal.Decimal
	Sale         decimal.Decimal
	Minimum      decimal.Decimal
	FloorApplied bool
}

// ResolvePartnerPrice uses the current rate for the selected group, including
// any independent media rate. ownerFee is zero when the customer bears the fee.
func ResolvePartnerPrice(purchase decimal.Decimal, rule *PartnerPriceRule, ownerFee decimal.Decimal) (PartnerPrice, error) {
	if purchase.IsNegative() || ownerFee.IsNegative() || !ownerFee.LessThan(decimal.NewFromInt(1)) {
		return PartnerPrice{}, errors.New("invalid partner purchase rate or fee")
	}
	sale := purchase.Mul(decimal.New(12, -1))
	if rule != nil {
		switch rule.Mode {
		case PartnerPricePercent:
			sale = purchase.Add(purchase.Mul(rule.Value))
		case PartnerPriceFixed:
			sale = purchase.Add(rule.Value)
		case PartnerPriceManual:
			switch {
			case rule.ReferenceRate.IsPositive():
				sale = purchase.Mul(rule.Value).DivRound(rule.ReferenceRate, UsageBillingMonetaryScale)
			case rule.ReferenceRate.IsZero() && purchase.IsZero():
				// A free independent media group can still have a manual price.
				sale = rule.Value
			default:
				return PartnerPrice{}, errors.New("manual price needs its original group purchase rate")
			}
		default:
			return PartnerPrice{}, errors.New("unknown partner price mode")
		}
	}
	// Only the fee floor is rounded upward. For a new setting the caller
	// must reject FloorApplied and show the minimum. For an existing setting
	// keep the original rule and flag the repricing for the owner.
	minimum := purchase
	if ownerFee.IsPositive() {
		net := decimal.NewFromInt(1).Sub(ownerFee)
		var remainder decimal.Decimal
		minimum, remainder = purchase.QuoRem(net, UsageBillingMonetaryScale)
		if remainder.IsPositive() {
			minimum = minimum.Add(decimal.New(1, -UsageBillingMonetaryScale))
		}
	}
	return PartnerPrice{Purchase: purchase, Minimum: minimum, Sale: decimal.Max(sale, minimum), FloorApplied: sale.LessThan(minimum)}, nil
}

// PartnerCharge uses actual completed units at the rates frozen on admission.
type PartnerCharge struct {
	Due       decimal.Decimal
	Wholesale decimal.Decimal
}

// PartnerChargePart uses the original cost before a group multiplier. For free
// Fast requests this is the Standard price, not the upstream priority price.
type PartnerChargePart struct {
	Base  decimal.Decimal
	Price PartnerPrice
}

// Price mixed text and media separately, then round once per accepted debit.
// Per-component rounding could create an extra cent or erase a small margin.
func CalculatePartnerCharge(parts ...PartnerChargePart) (PartnerCharge, error) {
	var due, wholesale decimal.Decimal
	for _, part := range parts {
		p := part.Price
		if part.Base.IsNegative() || p.Purchase.IsNegative() || p.Sale.LessThan(p.Purchase) {
			return PartnerCharge{}, errors.New("invalid partner charge")
		}
		due = due.Add(part.Base.Mul(p.Sale))
		wholesale = wholesale.Add(part.Base.Mul(p.Purchase))
	}
	return PartnerCharge{
		Due:       due.Round(UsageBillingMonetaryScale),
		Wholesale: wholesale.RoundCeil(UsageBillingMonetaryScale),
	}, nil
}

type PartnerSettlement struct {
	Paid  decimal.Decimal
	Main  decimal.Decimal
	Owner decimal.Decimal
}

// Settle uses the two amounts returned by the debit, including any frozen funds
// left after settling this request. Debt collected later is not another sale.
func (c PartnerCharge) Settle(balanceAfter, frozenAfter decimal.Decimal) (PartnerSettlement, error) {
	if c.Due.IsNegative() || c.Wholesale.IsNegative() || frozenAfter.IsNegative() {
		return PartnerSettlement{}, errors.New("invalid partner settlement")
	}
	available := balanceAfter.Add(frozenAfter).Add(c.Due)
	paid := decimal.Min(c.Due, decimal.Max(decimal.Zero, available))
	main := decimal.Min(paid, c.Wholesale)
	return PartnerSettlement{Paid: paid, Main: main, Owner: paid.Sub(main)}, nil
}
