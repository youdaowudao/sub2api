package service

import (
	"context"
	"errors"
	"math"

	"github.com/shopspring/decimal"
)

// PartnerQuote is server-side information, pinned when a customer chooses the
// group. The purchase rule must never be serialized to the customer.
type PartnerQuote struct {
	SiteID   int64
	GroupID  int64
	Purchase decimal.Decimal
	Rule     PartnerPriceRule
	OwnerFee decimal.Decimal
}

func (p *PartnerQuote) rate(purchase float64) (float64, error) {
	if math.IsNaN(purchase) || math.IsInf(purchase, 0) {
		return 0, errors.New("invalid group price")
	}
	base := decimal.NewFromFloat(purchase)
	// The main group's hand-entered ratio also applies to independently
	// charged media. A manual quote is anchored to the original reference.
	quote, err := ResolvePartnerPrice(base, &p.Rule, p.OwnerFee)
	if err != nil {
		return 0, err
	}
	return quote.Sale.InexactFloat64(), nil
}

// PublicPartnerGroup produces a private copy for display and binding checks.
// A nil or stale offer never falls back to the main site's group presentation.
func PublicPartnerGroup(ctx context.Context, offer PartnerGroupRow, raw *Group) (*Group, error) {
	siteID := PartnerSiteID(ctx)
	if raw == nil || siteID == 0 || offer.GroupID != raw.ID || !raw.IsActive() || !offer.Enabled {
		return nil, ErrGroupNotAllowed
	}
	quote := &PartnerQuote{SiteID: siteID, GroupID: raw.ID, Purchase: offer.Purchase,
		Rule: PartnerPriceRule{Mode: offer.Mode, Value: offer.Amount, ReferenceRate: offer.Reference}}
	var err error
	g := *raw
	g.PartnerQuote = quote
	g.Name, g.Description, g.SortOrder = offer.DisplayName, offer.Description, offer.Position
	g.I18n = GroupI18n{}
	g.RateMultiplier, err = quote.rate(raw.RateMultiplier)
	if err != nil {
		return nil, err
	}
	if raw.ImageRateIndependent {
		g.ImageRateMultiplier, err = quote.rate(raw.ImageRateMultiplier)
		if err != nil {
			return nil, err
		}
	} else {
		g.ImageRateMultiplier = g.RateMultiplier
	}
	if raw.VideoRateIndependent {
		g.VideoRateMultiplier, err = quote.rate(raw.VideoRateMultiplier)
		if err != nil {
			return nil, err
		}
	} else {
		g.VideoRateMultiplier = g.RateMultiplier
	}
	return &g, nil
}

func (g *Group) OfferedToPartner(ctx context.Context) bool {
	id := PartnerSiteID(ctx)
	return id > 0 && g != nil && g.PartnerQuote != nil && g.PartnerQuote.SiteID == id &&
		g.PartnerQuote.GroupID == g.ID && g.IsActive()
}
