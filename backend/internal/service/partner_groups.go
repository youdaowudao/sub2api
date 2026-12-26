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
	CatalogEvent int64 `json:"-"`
	PartnerGroupEdit
	GroupName    string          `json:"group_name"`
	Reference    decimal.Decimal `json:"reference_rate"`
	Sale         decimal.Decimal `json:"sale"`
	Minimum      decimal.Decimal `json:"minimum"`
	Profit       decimal.Decimal `json:"profit"`
	FloorApplied bool            `json:"floor_applied"`
}

type PartnerGroupCatalog struct {
	OwnerFee decimal.Decimal   `json:"owner_fee"`
	Groups   []PartnerGroupRow `json:"groups"`
}

func (row *PartnerGroupRow) quote(fee decimal.Decimal) error {
	rule := PartnerPriceRule{Mode: row.Mode, Value: row.Amount, ReferenceRate: row.Reference}
	price, err := ResolvePartnerPrice(row.Purchase, &rule, fee)
	if err != nil {
		return err
	}
	row.Sale, row.Minimum, row.FloorApplied = price.Sale, price.Minimum, price.FloorApplied
	row.Profit = decimal.Zero
	if row.Sale.IsPositive() {
		row.Profit = decimal.NewFromInt(1).Sub(fee).Sub(row.Purchase.DivRound(row.Sale, UsageBillingMonetaryScale)).Mul(decimal.NewFromInt(100)).Round(2)
	}
	return nil
}

func (s *PartnerService) PartnerGroups(ctx context.Context, owner int64) (*PartnerGroupCatalog, error) {
	cat, err := s.sites.PartnerGroupCatalog(ctx, owner)
	if err != nil {
		return nil, err
	}
	for i := range cat.Groups {
		if err := cat.Groups[i].quote(cat.OwnerFee); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

func preparePartnerGroups(cat *PartnerGroupCatalog, fee decimal.Decimal, edits []PartnerGroupEdit) ([]PartnerGroupRow, error) {
	if len(edits) == 0 || !fee.Equal(cat.OwnerFee) {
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
		row := PartnerGroupRow{PartnerGroupEdit: edit, GroupName: old.GroupName, Reference: old.Purchase}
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
		if err := row.quote(fee); err != nil {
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

func (s *PartnerService) SavePartnerGroups(ctx context.Context, owner int64, fee decimal.Decimal, edits []PartnerGroupEdit) ([]PartnerGroupRow, error) {
	var rows []PartnerGroupRow
	err := s.sites.InTransaction(ctx, func(tx context.Context) error {
		catalog, err := s.PartnerGroups(tx, owner)
		if err != nil {
			return err
		}
		rows, err = preparePartnerGroups(catalog, fee, edits)
		if err != nil {
			return err
		}
		return s.sites.StorePartnerGroups(tx, owner, rows)
	})
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 && rows[0].CatalogEvent != 0 {
		notifyPartnerQuote(owner, rows[0].CatalogEvent)
	}
	return rows, nil
}
