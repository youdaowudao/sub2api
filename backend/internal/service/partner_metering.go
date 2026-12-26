package service

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// Use the same request-time cost components as the main gateway. In particular,
// a zero media purchase is valid even when a fixed markup makes the sale positive.
// Dividing the sale by a multiplier loses this case.
func pinPartnerCharge(k *APIKey, cost *CostBreakdown, at time.Time, image, video bool) error {
	if k == nil || k.PartnerSiteID == 0 {
		return nil
	}
	if cost == nil || k.Group == nil || k.Group.PartnerQuote == nil || k.GroupID == nil {
		return errors.New("partner price unavailable")
	}
	g := k.Group
	q := g.PartnerQuote
	if q.SiteID != k.PartnerSiteID || q.GroupID != *k.GroupID || g.ID != q.GroupID {
		return errors.New("mismatched site price")
	}
	basis := cost
	if cost.partnerStandard != nil {
		basis = cost.partnerStandard
	}
	// Components are unscaled. Apply the peak only to text and dependent
	// image tokens. Independent media and search have their own tariff.
	text := decimal.NewFromFloat(basis.TotalCost)
	search := decimal.NewFromFloat(basis.partnerSearchBase)
	imageBase, videoBase := decimal.Zero, decimal.Zero
	token := basis.BillingMode == string(BillingModeToken)
	imageBuy, videoBuy := q.Purchase, q.Purchase
	if g.ImageRateIndependent {
		imageBuy = decimal.NewFromFloat(q.PurchaseImage)
	}
	if g.VideoRateIndependent {
		videoBuy = decimal.NewFromFloat(q.PurchaseVideo)
	}
	switch {
	case video && !token:
		videoBase = text
	case image && !token:
		imageBase = text
	case independentImageTokenRateApplies(k, basis):
		imageBase = decimal.NewFromFloat(basis.ImageInputCost).Add(decimal.NewFromFloat(basis.ImageOutputCost))
	}
	text = decimal.Max(decimal.Zero, text.Sub(imageBase).Sub(videoBase).Sub(search))
	if !at.IsZero() {
		text = text.Mul(decimal.NewFromFloat(g.PeakMultiplierAt(at)))
	}
	total := text.Add(search).Mul(q.Purchase).Add(imageBase.Mul(imageBuy)).Add(videoBase.Mul(videoBuy))
	cost.partnerBill = &PartnerBilling{SiteID: q.SiteID, Wholesale: total.RoundCeil(UsageBillingMonetaryScale)}
	return nil
}

func partnerMediaBill(siteID int64, base, purchase float64) *PartnerBilling {
	if siteID == 0 {
		return nil
	}
	amount := decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(purchase))
	return &PartnerBilling{SiteID: siteID, Wholesale: amount.RoundCeil(UsageBillingMonetaryScale)}
}

func partnerVideoPurchase(g *Group) float64 {
	if g == nil || g.PartnerQuote == nil {
		return 0
	}
	if g.VideoRateIndependent {
		return g.PartnerQuote.PurchaseVideo
	}
	return g.PartnerQuote.Purchase.InexactFloat64()
}

// The task's raw total is already reconciled to actual seconds/reference usage.
// Fixed price, dynamic reconciliation and zero-price settlements use this path.
func (t *VideoRelayTask) PartnerSettlement(amounts VideoRelaySettlementAmounts) *PartnerBilling {
	return partnerMediaBill(t.PartnerSiteID, amounts.TotalCost, t.PartnerPurchaseRate)
}
