//go:build !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestPartnerGatewayPricedBeforeSettlement(t *testing.T) {
	ctx := WithPartnerHost(context.Background(), &PartnerHost{ID: 19})
	raw := &Group{ID: 57, Status: StatusActive, RateMultiplier: 0.8, ImageRateIndependent: true, ImageRateMultiplier: 0.3,
		VideoRateIndependent: true, VideoRateMultiplier: 0}
	offer := PartnerGroupRow{PartnerGroupEdit: PartnerGroupEdit{GroupID: raw.ID, Enabled: true, Mode: PartnerPricePercent, Amount: decimal.New(2, -1), Purchase: decimal.New(8, -1)}}
	g, err := PublicPartnerGroup(ctx, offer, raw)
	require.NoError(t, err)
	require.Equal(t, 0.8, raw.RateMultiplier)
	k := &APIKey{ID: 1, GroupID: &g.ID, Group: g, PartnerSiteID: 19}
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	verify := func(c *CostBreakdown, image, video bool, want float64) {
		t.Helper()
		require.NoError(t, pinPartnerCharge(k, c, now, image, video))
		cmd := buildUsageBillingCommand("site-test", nil, &postUsageBillingParams{Cost: c, APIKey: k, User: &User{ID: 1}, Account: &Account{ID: 1}})
		require.NotNil(t, cmd)
		require.NotNil(t, cmd.Partner)
		require.Equal(t, int64(19), cmd.Partner.SiteID)
		require.InDelta(t, want, cmd.Partner.Wholesale.InexactFloat64(), 1e-9)
		require.InDelta(t, c.ActualCost, cmd.BalanceCost, 1e-9)
	}
	// The customer's new rate is applied once. Standard Fast has a priority
	// total of 200 but only the Standard basis of 100 can be shared.
	c := &CostBreakdown{TotalCost: 200, ActualCost: 96, partnerStandard: &CostBreakdown{TotalCost: 100}}
	verify(c, false, false, 80)
	require.Equal(t, float64(200), c.TotalCost)
	verify(&CostBreakdown{TotalCost: 100, ActualCost: 96}, false, false, 80)
	require.Equal(t, 0.96, g.RateMultiplier)
	tariff := *k.Group.PartnerQuote
	actual := *k.Group
	actual.ID = 901
	tariff.GroupID = actual.ID
	actual.PartnerQuote = &tariff
	k.Group, k.GroupID = &actual, &actual.ID
	verify(&CostBreakdown{TotalCost: 200, ActualCost: 192}, false, false, 160)
	k.Group, k.GroupID = g, &g.ID
	verify(&CostBreakdown{TotalCost: 100, ActualCost: 36}, true, false, 30)
	c = &CostBreakdown{BillingMode: string(BillingModeToken), TotalCost: 100, InputCost: 50, ImageOutputCost: 50, ActualCost: 66}
	verify(c, true, false, 55)
	offer.Mode, offer.Amount = PartnerPriceFixed, decimal.New(1, -1)
	k.Group, err = PublicPartnerGroup(ctx, offer, raw)
	require.NoError(t, err)
	require.Equal(t, 0.1, k.Group.VideoRateMultiplier)
	verify(&CostBreakdown{TotalCost: 100, ActualCost: 10}, false, true, 0)
	k.PartnerSiteID = 20
	require.Error(t, pinPartnerCharge(k, c, now, false, false))
	require.False(t, g.OfferedToPartner(context.Background()))
	k.PartnerSiteID = 0
	main := &CostBreakdown{TotalCost: 10, ActualCost: 8}
	require.NoError(t, pinPartnerCharge(k, main, now, false, false))
	require.Nil(t, main.partnerBill)
}

func TestPartnerMediaSettlementKeepsOriginalQuote(t *testing.T) {
	task := &VideoRelayTask{PartnerSiteID: 27, PartnerPurchaseRate: 0.4}
	m := task.PartnerSettlement(VideoRelaySettlementAmounts{TotalCost: 22.5, ActualCost: 13.5})
	require.Equal(t, int64(27), m.SiteID)
	require.Equal(t, "9", m.Wholesale.String())
	task.PartnerSiteID = 0
	require.Nil(t, task.PartnerSettlement(VideoRelaySettlementAmounts{}))
}

type partnerCaptureObserver struct {
	UsageBillingRepository
	taken *BatchImageBalanceHoldCommand
}

func (r *partnerCaptureObserver) CaptureBatchImageBalance(_ context.Context, c *BatchImageBalanceHoldCommand) (*BatchImageBalanceHoldResult, error) {
	r.taken = c
	return &BatchImageBalanceHoldResult{}, nil
}

func TestPartnerBatchCaptureOnlyCountsCompletedImages(t *testing.T) {
	userKey := int64(89)
	frozen := float64(100)
	job := &BatchImageJob{BatchID: "batch-fixture", UserID: 71, APIKeyID: &userKey, HoldAmount: &frozen,
		PartnerSiteID: 92, PartnerPurchaseRate: 0.5, AccountRateMultiplier: 1.25, BaseUnitPrice: 8, BatchDiscountMultiplier: 0.75,
		ItemCount: 10, SuccessCount: 4}
	observer := &partnerCaptureObserver{}
	capture := func(expected *PartnerBilling) {
		t.Helper()
		require.NoError(t, captureBatchImageBalanceHold(context.Background(), observer, job, 30, "fixture"))
		require.Equal(t, float64(30), observer.taken.ActualAmount)
		if expected == nil {
			require.Nil(t, observer.taken.Partner)
			return
		}
		require.NotNil(t, observer.taken.Partner)
		require.Equal(t, expected.SiteID, observer.taken.Partner.SiteID)
		require.True(t, expected.Wholesale.Equal(observer.taken.Partner.Wholesale))
	}
	capture(&PartnerBilling{SiteID: 92, Wholesale: decimal.NewFromInt(15)})
	job.PartnerSiteID = 0
	capture(nil)
}

func TestPartnerRetailTokenBoundary(t *testing.T) {
	input, output := 0.000003, 0.000015
	base := 10000*input + 2000*output
	require.Greater(t, base, 0.06)
	quote := &PartnerQuote{SiteID: 17, GroupID: 71, Purchase: decimal.NewFromInt(1)}
	group := &Group{ID: 71, PartnerQuote: quote, RateMultiplier: 1.5}
	apiKey := &APIKey{PartnerSiteID: 17, Group: group, GroupID: &group.ID}
	cost := &CostBreakdown{TotalCost: base, ActualCost: base * group.RateMultiplier}
	require.NoError(t, pinPartnerCharge(apiKey, cost, time.Time{}, false, false))
	require.NotNil(t, cost.partnerBill)
	charge := PartnerCharge{Due: decimal.NewFromFloat(QuantizeUsageBillingAmount(cost.ActualCost)), Wholesale: cost.partnerBill.Wholesale}
	split, err := charge.Settle(decimal.NewFromInt(10), decimal.Zero)
	require.NoError(t, err)
	require.Equal(t, "0.09", split.Paid.String())
	require.Equal(t, "0.06", split.Main.String())
	require.Equal(t, "0.03", split.Owner.String())
	require.Equal(t, "0.06", partnerMediaBill(17, base, 1).Wholesale.String())
	require.Equal(t, "0.06000001", partnerMediaBill(17, 0.060000001, 1).Wholesale.String())
	require.Equal(t, "0.00000001", partnerMediaBill(17, 0.0000000001, 1).Wholesale.String())
}
