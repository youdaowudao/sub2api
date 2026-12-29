//go:build !red_old

package service

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func TestPartnerIncomePermissions(t *testing.T) {
	money := decimal.NewFromInt(12)
	v := true
	for _, tc := range []struct {
		action    string
		admin, ok bool
	}{
		{"transfer", false, true}, {"transfer", true, false}, {"withdraw", false, true}, {"withdraw", true, false},
		{"automatic", false, false}, {"automatic", true, false}, {"auto", false, true}, {"auto", true, false},
		{"approve", false, false}, {"approve", true, true}, {"reject", false, false}, {"reject", true, true}, {"paid", false, false}, {"paid", true, true},
		{"wallet", false, false}, {"wallet", true, true}, {"income", false, false}, {"income", true, true},
	} {
		op := FinanceCommand{Action: tc.action, Mode: "add", Amount: &money, RequestID: "test", PayoutID: 1, ExpectedState: "requested", Reason: "check", Automatic: &v}
		require.Equal(t, tc.ok, op.valid(tc.admin), tc.action)
	}
	for _, v := range []string{"-1", "0", "1e999999999", "1e-999999999", "0.000000001", "1.000000009"} {
		d := decimal.RequireFromString(v)
		require.False(t, FinanceCommand{Action: "transfer", Amount: &d, RequestID: "test"}.valid(false))
	}
	// Toggling transfers does not move a caller-specified amount. Its normal
	// payload omits money, but any decimal supplied still reaches the receipt.
	require.True(t, FinanceCommand{Action: "auto", Automatic: &v, RequestID: "test"}.valid(false))
	for _, raw := range []string{"1e999999999", "1e-999999999"} {
		n := decimal.RequireFromString(raw)
		for _, action := range []string{"auto", "payee", "approve", "paid", "reject"} {
			cmd := FinanceCommand{Action: action, Amount: &n, Payee: "synthetic", Automatic: &v, PayoutID: 1, ExpectedState: "requested", Reason: "receipt", RequestID: "test"}
			require.False(t, cmd.valid(action != "auto" && action != "payee"), action)
		}
	}
	d := decimal.RequireFromString("0.00000001")
	require.True(t, FinanceCommand{Action: "withdraw", Amount: &d, RequestID: "test"}.valid(false))
	s := NewPartnerService(nil, nil)
	ctx := WithPartnerHost(context.Background(), &PartnerHost{ID: 8, Enabled: true})
	for _, scope := range []PartnerScope{{ActorID: 1}, {ActorID: 1, Admin: true, SiteID: 2}} {
		_, err := s.Finance(ctx, scope, 1, 20)
		require.ErrorIs(t, err, ErrPartnerSiteNotFound)
		require.Error(t, s.ChangeFinance(ctx, scope, FinanceCommand{Action: "transfer", Amount: &d, RequestID: "test"}))
	}
	require.Error(t, s.ChangeFinance(context.Background(), PartnerScope{ActorID: 1, SiteID: 8}, FinanceCommand{Action: "transfer", Amount: &d, RequestID: "test"}))
}

type partnerFinanceFixture struct {
	PartnerRepository
	destination string
}

func (f partnerFinanceFixture) ReadFinance(_ context.Context, scope PartnerScope, _, _ int) (*PartnerFinance, error) {
	return &PartnerFinance{OwnerID: 2, Payouts: []PartnerPayout{{State: "approved", Destination: f.destination}}}, nil
}
func TestPartnerIncomeApplicationBinding(t *testing.T) {
	cipher := partnerFixtureCodec{}
	value, err := cipher.Encrypt(financeRecipientKey(2) + "synthetic")
	require.NoError(t, err)
	app := NewPartnerService(partnerFinanceFixture{destination: value}, nil)
	app.verificationCipher = cipher
	admin := PartnerScope{Admin: true, ActorID: 7, SiteID: 8}
	f, err := app.Finance(context.Background(), admin, 1, 20)
	require.NoError(t, err)
	require.Equal(t, "synthetic", f.Payouts[0].Destination)
	_, err = app.Finance(context.Background(), PartnerScope{ActorID: 2}, 1, 20)
	require.Error(t, err)
	value, err = cipher.Encrypt(financeRecipientKey(7) + "other")
	require.NoError(t, err)
	app.sites = partnerFinanceFixture{destination: value}
	_, err = app.Finance(context.Background(), admin, 1, 20)
	require.Error(t, err)
}

func TestPartnerIncomeDelay(t *testing.T) {
	require.Nil(t, ParsePartnerPolicy("{}").SettlementHours)
	require.Equal(t, 0, *ParsePartnerPolicy(`{"settlement_hours":0}`).SettlementHours)
	require.Equal(t, 48, *ParsePartnerPolicy(`{"settlement_hours":48}`).SettlementHours)
	hours := -1
	require.Error(t, PartnerPolicy{SettlementHours: &hours}.Validate())
}
