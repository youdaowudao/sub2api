package repository

import (
	"context"
	"encoding/json"
	"fmt"

	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

const partnerQuoteField = "partner_offer"

// Attach to the same group SELECT used for listing, binding or displaying a
// customer's key. The owner projection must not escape this repository.
func withPartnerOffer(ctx context.Context, q *dbent.GroupQuery) *dbent.GroupQuery {
	siteID := service.PartnerSiteID(ctx)
	if siteID == 0 {
		return q
	}
	return q.Where(func(sel *entsql.Selector) {
		// The only formatted value is the trusted numeric site ID, never a host.
		// Keep the outer reference qualified: g.id inside the subquery is a
		// different binding even when the ORM used "groups" as the outer name.
		expr := fmt.Sprintf(`(SELECT (jsonb_build_object(
		'public',`+partnerDefaultVisible+`,'group_id',g.id,'group_name',g.name,'purchase',g.rate_multiplier::text,
		'display_name',COALESCE(NULLIF(p.display_name,''),g.name),
		'description',COALESCE(p.description,g.description,''),
		'position',COALESCE(p.position,g.sort_order),'enabled',COALESCE(p.enabled,true),
		'mode',COALESCE(p.mode,'percent'),'amount',COALESCE(p.amount,0.2)::text,
		'reference_rate',COALESCE(p.reference_rate,g.rate_multiplier)::text,
		'revision',COALESCE(p.revision,0)
	))::text
			FROM groups g LEFT JOIN partner_group_prices p ON p.group_id=g.id AND p.site_id=%d
			WHERE g.id=%s AND COALESCE(p.enabled,true) AND `+partnerOfferPredicate+`)`, siteID, sel.C("id"))
		sel.AppendSelectExprAs(entsql.Expr(expr), partnerQuoteField)
	})
}

func customerPartnerGroup(ctx context.Context, m *dbent.Group) (*service.Group, error) {
	return readPartnerGroup(ctx, m, false)
}

// The positive auth cache retains the active offer and its default publicity.
// A platform administrator can hide or restore it on a hot key by changing the
// existing site policy. Customer JSON and binding requests always filter first.
func readPartnerGroup(ctx context.Context, m *dbent.Group, forAuth bool) (*service.Group, error) {
	if m == nil {
		return nil, nil
	}
	if service.PartnerSiteID(ctx) == 0 {
		return groupEntityToService(m), nil
	}
	value, err := m.Value(partnerQuoteField)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	var data []byte
	switch x := value.(type) {
	case string:
		data = []byte(x)
	case []byte:
		data = x
	default:
		return nil, fmt.Errorf("invalid offer projection type %T", value)
	}
	var row struct {
		service.PartnerGroupRow
		Public bool `json:"public"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return nil, err
	}
	if !forAuth && !service.PartnerFromContext(ctx).MayOfferGroup(m.ID, row.Public) {
		return nil, nil
	}
	g, err := service.PublicPartnerGroup(ctx, row.PartnerGroupRow, groupEntityToService(m))
	if err != nil {
		return nil, err
	}
	g.PartnerQuote.DefaultVisible = row.Public
	return g, nil
}

func withKeyListOffer(ctx context.Context) func(*dbent.GroupQuery) {
	return func(q *dbent.GroupQuery) { withPartnerOffer(ctx, q) }
}

func customerKey(ctx context.Context, m *dbent.APIKey) (*service.APIKey, error) {
	k := apiKeyEntityToService(m)
	if service.PartnerSiteID(ctx) == 0 || m.Edges.Group == nil {
		return k, nil
	}
	var err error
	k.Group, err = customerPartnerGroup(ctx, m.Edges.Group)
	if err != nil {
		return nil, err
	}
	return k, nil
}
