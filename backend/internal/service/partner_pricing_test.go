//go:build !red_old

package service

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestPartnerPricing(t *testing.T) {
	t.Run("group", testPartnerGroupPricing)
	t.Run("mixed text and media", func(t *testing.T) {
		d := decimal.RequireFromString
		// The two half-unit wholesale components should only round up once.
		price := PartnerPrice{Purchase: d("0.5"), Sale: d("1")}
		small := PartnerChargePart{Base: d("0.00000001"), Price: price}
		free := PartnerChargePart{Base: d("0.00000004"), Price: PartnerPrice{Sale: d("0.1")}}
		c, err := CalculatePartnerCharge(small, small, free)
		if err != nil || !c.Wholesale.Equal(d("0.00000001")) || !c.Due.Equal(d("0.00000002")) {
			t.Fatalf("mixed pricing %+v %v", c, err)
		}
	})
	t.Run("split", testPartnerBillingSplit)
	t.Run("batch", testPartnerBatchFollowsCustomerBalanceOrder)
}

func testPartnerGroupPricing(t *testing.T) {
	d := decimal.RequireFromString
	manual := &PartnerPriceRule{Mode: PartnerPriceManual, ReferenceRate: d("0.3"), Value: d("1")}
	offset := &PartnerPriceRule{Mode: PartnerPriceFixed, Value: d("0.02")}
	percent := &PartnerPriceRule{Mode: PartnerPricePercent, Value: d("0.5")}
	for _, tt := range []struct {
		name, buy, fee, sale string
		rule                 *PartnerPriceRule
		floor                bool
	}{
		{"manual on unchanged zero media rate", "0", "0", "0.02", &PartnerPriceRule{Mode: PartnerPriceManual, Value: d("0.02")}, false},
		{"initial group", "0.8", "0", "0.96", nil, false},
		{"no markup", "2.1", "0", "2.1", &PartnerPriceRule{Mode: PartnerPricePercent}, false},
		{"no artificial price limit", "4", "0", "40004", &PartnerPriceRule{Mode: PartnerPricePercent, Value: d("10000")}, false},
		{"percent", "0.8", "0", "1.2", percent, false},
		{"fixed", "0.8", "0", "0.9", &PartnerPriceRule{Mode: PartnerPriceFixed, Value: d("0.1")}, false},
		{"manual preserves entered price", "0.3", "0", "1", manual, false},
		{"manual tracks a new purchase price", "0.9", "0", "3", manual, false},
		{"free independent media", "0", "0", "0", nil, false},
		{"free independent media fixed markup", "0", "0", "0.02", offset, false},
		{"free independent media manual ratio", "0", "0", "0", manual, false},
		{"no markup with fee", "0.8", "0.016", "0.81300814", &PartnerPriceRule{Mode: PartnerPricePercent}, true},
		{"fixed covers fee", "0.8", "0.016", "0.82", offset, false},
		{"floor rises when group price rises", "2", "0.016", "2.03252033", offset, true},
		{"floor goes away without overwriting markup", "2", "0", "2.02", offset, false},
		{"exact fee boundary", "0.984", "0.016", "1", &PartnerPriceRule{Mode: PartnerPriceFixed, Value: d("0.016")}, false},
		{"rate below cost", "1", "0", "1", &PartnerPriceRule{Mode: PartnerPriceFixed, Value: d("-0.01")}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			price, err := ResolvePartnerPrice(d(tt.buy), tt.rule, d(tt.fee))
			if err != nil || price.FloorApplied != tt.floor || !price.Sale.Equal(d(tt.sale)) || !price.Purchase.Equal(d(tt.buy)) {
				t.Fatalf("quote=%+v error=%v want %s floor=%v", price, err, tt.sale, tt.floor)
			}
			net := decimal.NewFromInt(1).Sub(d(tt.fee))
			if price.Minimum.Mul(net).LessThan(price.Purchase) || !price.Minimum.Sub(decimal.New(1, -UsageBillingMonetaryScale)).Mul(net).LessThan(price.Purchase) {
				t.Fatalf("minimum %s is not the first rate covering purchase", price.Minimum)
			}
		})
	}
	for _, input := range []struct {
		purchase, fee string
		rule          *PartnerPriceRule
	}{
		{"-1", "0", nil}, {"1", "1", nil}, {"1", "-0.01", nil}, {"1", "0", &PartnerPriceRule{Mode: "other"}},
		{"0.8", "0", &PartnerPriceRule{Mode: PartnerPriceManual, Value: d("1.2")}},
	} {
		if _, err := ResolvePartnerPrice(d(input.purchase), input.rule, d(input.fee)); err == nil {
			t.Fatal("accepted an invalid quote")
		}
	}
}

func testPartnerBillingSplit(t *testing.T) {
	d := decimal.RequireFromString
	for _, tt := range []struct {
		name, base, purchase, sale string
		balanceAfter, frozenAfter  string
		due, paid, main, owner     string
	}{
		{"default", "100", "0.8", "0.96", "4", "0", "96", "96", "80", "16"},
		{"debt", "100", "0.8", "0.96", "-66", "0", "96", "30", "30", "0"},
		{"partial margin", "100", "0.8", "0.96", "-10", "0", "96", "86", "80", "6"},
		{"existing debt", "100", "0.8", "0.96", "-97", "0", "96", "0", "0", "0"},
		{"ordinary during hold", "100", "0.8", "0.9", "-70", "80", "90", "90", "80", "10"},
		{"capture after ordinary request", "100", "0.75", "0.8", "-70", "0", "80", "10", "10", "0"},
		{"released part of image hold", "50", "0.8", "0.96", "52", "0", "48", "48", "40", "8"},
		{"zero rate", "1", "0", "0", "0", "0", "0", "0", "0", "0"},
		{"fixed on free media", "100", "0", "0.1", "0", "0", "10", "10", "0", "10"},
		{"retail half unit, remainder to main", "0.000000025", "0.5", "1", "0", "0", "0.00000003", "0.00000003", "0.00000002", "0.00000001"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			price := PartnerPrice{Purchase: d(tt.purchase), Sale: d(tt.sale)}
			c, err := CalculatePartnerCharge(PartnerChargePart{Base: d(tt.base), Price: price})
			if err != nil || !c.Due.Equal(d(tt.due)) {
				t.Fatalf("charge=%+v err=%v", c, err)
			}
			out, err := c.Settle(d(tt.balanceAfter), d(tt.frozenAfter))
			if err != nil || !out.Paid.Equal(d(tt.paid)) || !out.Main.Equal(d(tt.main)) || !out.Owner.Equal(d(tt.owner)) || !out.Paid.Equal(out.Main.Add(out.Owner)) {
				t.Fatalf("settlement=%+v err=%v", out, err)
			}
		})
	}
	if _, err := CalculatePartnerCharge(PartnerChargePart{Base: d("-1")}); err == nil {
		t.Fatal("negative cost")
	}
	if _, err := (PartnerCharge{}).Settle(decimal.Zero, d("-1")); err == nil {
		t.Fatal("invalid frozen balance")
	}
}

func testPartnerBatchFollowsCustomerBalanceOrder(t *testing.T) {
	// ApplyBatch returns the final balance. Restore the running balance for each accepted debit.
	d := decimal.RequireFromString
	post := d("-54")
	frozen := d("10")
	cmd := PartnerCharge{Due: d("96"), Wholesale: d("80")}
	initial := post.Add(cmd.Due.Mul(decimal.NewFromInt(2)))
	want := []PartnerSettlement{
		{Paid: d("96"), Main: d("80"), Owner: d("16")},
		{Paid: d("52"), Main: d("52"), Owner: d("0")},
	}
	for i, expected := range want {
		initial = initial.Sub(cmd.Due)
		result, err := cmd.Settle(initial, frozen)
		if err != nil || !result.Main.Equal(expected.Main) || !result.Paid.Equal(expected.Paid) || !result.Owner.Equal(expected.Owner) {
			t.Fatalf("item %d amount mismatch %+v %v", i, result, err)
		}
	}
}
