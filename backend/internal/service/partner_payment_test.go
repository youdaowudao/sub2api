//go:build !red_old

package service

import (
	"context"
	"testing"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestEnterprisePartnerStockPermission(t *testing.T) {
	owner := EnterpriseIdentity{UserID: 7, CompanyID: 7, Role: EnterpriseOwner}
	require.True(t, owner.AllowsPayment(PartnerStockOrder))
	require.False(t, owner.AllowsPayment(payment.OrderTypeSubscription))
	for _, role := range []string{EnterpriseAdmin, EnterpriseMember} {
		person := EnterpriseIdentity{UserID: 8, CompanyID: 7, Role: role}
		require.False(t, person.AllowsPayment(PartnerStockOrder))
		require.True(t, person.AllowsPayment(payment.OrderTypeBalance))
	}
}

func TestPartnerPaymentDestination(t *testing.T) {
	main := context.Background()
	host := &PartnerHost{ID: 8, Enabled: true, OnlinePayment: true}
	customer := WithPartnerHost(main, host)
	other := WithPartnerHost(main, &PartnerHost{ID: 9, Enabled: true, OnlinePayment: true})
	for _, tc := range []struct {
		ctx             context.Context
		input, expected string
	}{
		{main, payment.OrderTypeBalance, payment.OrderTypeBalance},
		{main, PartnerStockOrder, PartnerStockOrder},
		{customer, payment.OrderTypeBalance, PartnerCustomerOrder},
		{customer, PartnerCustomerOrder, PartnerCustomerOrder},
		{customer, PartnerStockOrder, ""},
		{customer, payment.OrderTypeSubscription, ""},
		{main, PartnerCustomerOrder, ""},
	} {
		req := CreateOrderRequest{OrderType: tc.input}
		err := scopePartnerPayment(tc.ctx, &req)
		if tc.expected == "" {
			require.Error(t, err)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, tc.expected, req.OrderType)
	}
	order := &dbent.PaymentOrder{OrderType: PartnerCustomerOrder, ProviderSnapshot: map[string]any{partnerOrderSite: "8"}}
	require.True(t, paymentSiteMatches(customer, order))
	require.False(t, paymentSiteMatches(other, order))
	require.False(t, paymentSiteMatches(main, order))
	order.ProviderSnapshot = nil
	require.False(t, paymentSiteMatches(customer, order))
	host.OnlinePayment = false
	require.Error(t, scopePartnerPayment(customer, &CreateOrderRequest{OrderType: payment.OrderTypeBalance}))
	for _, tc := range []struct{ paid, rate, credited float64 }{
		{100, 1.6, 98.40}, {100, 0, 100}, {3.01, 1.6, 2.96}, {25, 1.6, 24.60},
	} {
		net, err := partnerNetCredit(tc.paid, tc.rate, "CNY")
		require.NoError(t, err)
		require.Equal(t, tc.credited, net)
	}
	require.Zero(t, affiliateRebateBaseAmount(&dbent.PaymentOrder{OrderType: PartnerStockOrder, Amount: 100}))
	require.Zero(t, affiliateRebateBaseAmount(&dbent.PaymentOrder{OrderType: PartnerCustomerOrder, Amount: 98.4}))
}
