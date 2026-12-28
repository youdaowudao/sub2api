package service

import (
	"context"
	"strings"

	"github.com/shopspring/decimal"
)

// The site owner can edit only the public presentation and the pricing rule.
// A revision and the displayed purchase price bind confirmation to the quote.
type PartnerGroupEdit struct {
	GroupID     int64            `json:"group_id"`
	DisplayName string           `json:"display_name"`
	Description string           `json:"description"`
	Position    int              `json:"position"`
	Enabled     bool             `json:"enabled"`
	Mode        PartnerPriceMode `json:"mode"`
	Amount      decimal.Decimal  `json:"amount"`
	Purchase    decimal.Decimal  `json:"purchase"`
	Revision    int64            `json:"revision"`
}

type PartnerGroupRow struct {
	ImageRateIndependent bool    `json:"image_rate_independent"`
	ImageRateMultiplier  float64 `json:"image_rate_multiplier"`
	Platform             string  `json:"platform"`
	AllowImageGeneration bool    `json:"allow_image_generation"`
	CatalogEvent         int64   `json:"-"`
	PartnerGroupEdit
	GroupName    string          `json:"group_name"`
	Reference    decimal.Decimal `json:"reference_rate"`
	Sale         decimal.Decimal `json:"sale"`
	Minimum      decimal.Decimal `json:"minimum"`
	Profit       decimal.Decimal `json:"profit"`
	FloorApplied bool            `json:"floor_applied"`
}

type AssistantGroupEdit struct {
	Previous map[string]int64 `json:"previous"`
	Next     map[string]int64 `json:"next"`
}

type PartnerGroupCatalog struct {
	AssistantGroups map[string]int64  `json:"assistant_groups"`
	Groups          []PartnerGroupRow `json:"groups"`
}

func (row *PartnerGroupRow) quote() error {
	rule := PartnerPriceRule{Mode: row.Mode, Value: row.Amount, ReferenceRate: row.Reference}
	price, err := ResolvePartnerPrice(row.Purchase, &rule)
	if err != nil {
		return err
	}
	row.Sale, row.Minimum, row.FloorApplied = price.Sale, price.Minimum, price.FloorApplied
	row.Profit = decimal.Zero
	if row.Sale.IsPositive() {
		row.Profit = decimal.NewFromInt(1).Sub(row.Purchase.DivRound(row.Sale, UsageBillingMonetaryScale)).Mul(decimal.NewFromInt(100)).Round(2)
	}
	return nil
}

func (s *PartnerService) PartnerGroups(ctx context.Context, owner int64) (*PartnerGroupCatalog, error) {
	cat, err := s.sites.PartnerGroupCatalog(ctx, owner)
	if err != nil {
		return nil, err
	}
	for i := range cat.Groups {
		if err := cat.Groups[i].quote(); err != nil {
			return nil, err
		}
	}
	if cat.AssistantGroups == nil {
		cat.AssistantGroups = map[string]int64{}
	}
	return cat, nil
}

func preparePartnerGroups(cat *PartnerGroupCatalog, edits []PartnerGroupEdit) ([]PartnerGroupRow, error) {
	if len(edits) == 0 {
		return nil, InvalidPartnerSetting("groups")
	}
	current := make(map[int64]PartnerGroupRow, len(cat.Groups))
	for _, row := range cat.Groups {
		current[row.GroupID] = row
	}
	saved := make([]PartnerGroupRow, 0, len(edits))
	for _, edit := range edits {
		old, found := current[edit.GroupID]
		if !found || old.Revision != edit.Revision || !old.Purchase.Equal(edit.Purchase) {
			return nil, InvalidPartnerSetting("groups")
		}
		delete(current, edit.GroupID)
		edit.DisplayName = strings.TrimSpace(edit.DisplayName)
		row := PartnerGroupRow{PartnerGroupEdit: edit, Platform: old.Platform, AllowImageGeneration: old.AllowImageGeneration, ImageRateIndependent: old.ImageRateIndependent, ImageRateMultiplier: old.ImageRateMultiplier, GroupName: old.GroupName, Reference: old.Purchase}
		// Cosmetic edits must not silently rebase an existing manual price.
		// For a manual price the confirmed number is the current sale, which
		// can differ from the original entry after a main-site price change.
		changed := old.Mode != edit.Mode || !old.Amount.Equal(edit.Amount)
		if edit.Mode == PartnerPriceManual && old.Mode == edit.Mode {
			changed = !old.Sale.Equal(edit.Amount)
		}
		if !changed {
			row.Amount, row.Reference = old.Amount, old.Reference
		}
		if err := row.quote(); err != nil {
			return nil, InvalidPartnerSetting("price")
		}
		if changed && row.FloorApplied {
			return nil, InvalidPartnerSetting("minimum sale " + row.Minimum.String())
		}
		row.Revision++
		saved = append(saved, row)
	}
	return saved, nil
}

func (s *PartnerService) SavePartnerGroups(ctx context.Context, owner int64, edits []PartnerGroupEdit, assistant ...*AssistantGroupEdit) ([]PartnerGroupRow, error) {
	var rows []PartnerGroupRow
	err := s.sites.InTransaction(ctx, func(tx context.Context) error {
		catalog, err := s.PartnerGroups(tx, owner)
		if err != nil {
			return err
		}
		if len(assistant) > 0 && assistant[0] != nil && len(edits) == 0 {
			rows = []PartnerGroupRow{}
		} else {
			rows, err = preparePartnerGroups(catalog, edits)
		}
		if err != nil {
			return err
		}
		var change *AssistantGroupEdit
		if len(assistant) > 0 {
			change = assistant[0]
		}
		if change != nil {
			if err = validateSiteChoices(catalog, rows, change); err != nil {
				return err
			}
		}
		return s.sites.StorePartnerGroups(tx, owner, rows, change)
	})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 && rows[0].CatalogEvent != 0 {
		notifyPartnerQuote(owner, rows[0].CatalogEvent)
	}
	return rows, nil
}

// Validate the offer after applying the entire batch, including visibility changes.
// A retired target may remain stored for later reactivation, but can never bypass
// the available-groups filter when a customer actually connects.
func validateSiteChoices(cat *PartnerGroupCatalog, rows []PartnerGroupRow, change *AssistantGroupEdit) error {
	if change.Next == nil || change.Previous == nil || len(change.Previous) != len(cat.AssistantGroups) || len(change.Next) != len(connectApps) {
		return InvalidPartnerSetting("assistant_groups")
	}
	for app, id := range cat.AssistantGroups {
		if change.Previous[app] != id {
			return InvalidPartnerSetting("assistant_groups")
		}
	}
	active := map[int64]PartnerGroupRow{}
	for _, g := range cat.Groups {
		active[g.GroupID] = g
	}
	for _, g := range rows {
		active[g.GroupID] = g
	}
	for app, id := range change.Next {
		if _, ok := connectApps[app]; !ok || id < -1 || id > maxQuickImportGroupID {
			return InvalidPartnerSetting("assistant_groups")
		}
		if id <= 0 || cat.AssistantGroups[app] == id {
			continue
		}
		row, exists := active[id]
		if !exists || !row.Enabled || !canConnectApp(app, &Group{Platform: row.Platform, AllowImageGeneration: row.AllowImageGeneration}) {
			return InvalidPartnerSetting("assistant_groups")
		}
	}
	return nil
}
