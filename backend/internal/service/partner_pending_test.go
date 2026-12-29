//go:build !red_old

package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestPartnerStreamPriceAndAccess(t *testing.T) {
	ctx := context.Background()
	a := &PartnerHost{ID: 16, OwnerID: 20, Enabled: true, PriceRevision: 3}
	b := &PartnerHost{ID: 18, OwnerID: 25, Enabled: true, PriceRevision: 7}
	live := WatchPartnerTurns(a)
	defer live.Close()
	other := WatchPartnerTurns(b)
	defer other.Close()
	first, ok := live.Current(ctx)
	require.True(t, ok)
	notifyPartnerQuote(20, 6)
	notifyPartnerQuote(20, 4)
	current, ok := live.Current(ctx)
	require.True(t, ok)
	require.Equal(t, int64(3), PartnerFromContext(first).PriceRevision)
	require.Equal(t, int64(6), PartnerFromContext(current).PriceRevision)
	unchanged, ok := other.Current(ctx)
	require.True(t, ok)
	require.Equal(t, int64(7), PartnerFromContext(unchanged).PriceRevision)
	notifyPartnerPolicy(&PartnerPolicy{Enabled: true, GroupOffers: map[int64]bool{12: false}})
	next, ok := live.Current(ctx)
	require.True(t, ok)
	require.False(t, PartnerFromContext(next).MayOfferGroup(12, true))
	require.True(t, PartnerFromContext(first).MayOfferGroup(12, true))
	notifyPartnerState(16, false)
	_, ok = live.Current(ctx)
	require.False(t, ok)
	_, ok = other.Current(ctx)
	require.True(t, ok)
	var main *PartnerTurns
	original, ok := main.Current(ctx)
	require.True(t, ok)
	require.Equal(t, ctx, original)
}

func TestPartnerWarmTariffChangesReservation(t *testing.T) {
	oldCache := 0
	resolver := inflightEstimateDeps{userGroupRate: func(_ context.Context, userID, groupID int64, defaultRate float64) float64 {
		oldCache++
		return 1.2
	}}
	g := &Group{ID: 90, RateMultiplier: 0.96, PartnerQuote: &PartnerQuote{SiteID: 22, GroupID: 90}}
	key := &APIKey{GroupID: &g.ID, Group: g, User: &User{ID: 72}}
	ctx := context.Background()
	at := time.Now()
	old, _ := resolver.rates(ctx, key, at)
	require.Equal(t, 1.2, old)
	key.PartnerSiteID = 22
	current, _ := resolver.rates(ctx, key, at)
	require.Equal(t, 0.96, current)
	require.Equal(t, 1, oldCache)
}
