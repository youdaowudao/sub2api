package service

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPartnerWalletDestinations(t *testing.T) {
	main := context.Background()
	site := WithPartnerHost(main, &PartnerHost{ID: 4, Enabled: true})
	paused := WithPartnerHost(main, &PartnerHost{ID: 4})
	for _, kind := range []string{RedeemTypeBalance, RedeemTypePartnerStock, RedeemTypePartnerCredit, RedeemTypeInvitation} {
		require.Equal(t, kind == RedeemTypePartnerStock, partnerRedemptionAllowed(main, kind, redeemIntoPartnerWallet))
		require.Equal(t, kind == RedeemTypePartnerCredit, partnerRedemptionAllowed(site, kind, enforceRedeemRateLimit))
		require.False(t, partnerRedemptionAllowed(site, kind, redeemIntoPartnerWallet))
		require.False(t, partnerRedemptionAllowed(paused, kind, enforceRedeemRateLimit))
	}
	for _, kind := range []string{RedeemTypePartnerStock, RedeemTypePartnerCredit} {
		require.False(t, partnerRedemptionAllowed(main, kind, enforceRedeemRateLimit))
		require.False(t, partnerRedemptionAllowed(main, kind, bypassRedeemRateLimit))
		require.False(t, partnerRedemptionAllowed(site, kind, bypassRedeemRateLimit))
	}
	require.True(t, partnerRedemptionAllowed(main, RedeemTypeBalance, enforceRedeemRateLimit))
	require.True(t, partnerRedemptionAllowed(main, RedeemTypeBalance, bypassRedeemRateLimit))
	for _, value := range []float64{-1, 0, math.NaN(), math.Inf(1), 1e-9} {
		require.False(t, validPartnerFaceValue(value))
	}
	for _, value := range []float64{0.00000001, 0.01, 500, 1000.59} {
		require.True(t, validPartnerFaceValue(value))
	}
}
