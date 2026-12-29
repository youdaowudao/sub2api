//go:build !red_old

package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestPartnerFallbackKeepsBoundTariff(t *testing.T) {
	up := &service.Group{ID: 5, RateMultiplier: 2.40}
	original := &service.Group{ID: 3, RateMultiplier: 0.96, PartnerQuote: &service.PartnerQuote{SiteID: 8, GroupID: 3}}
	k := &service.APIKey{PartnerSiteID: 8, GroupID: &original.ID, Group: original}
	routed := cloneAPIKeyWithGroup(k, up)
	require.Equal(t, up.ID, *routed.GroupID)
	require.Equal(t, 0.96, routed.Group.RateMultiplier)
	require.NotSame(t, original.PartnerQuote, routed.Group.PartnerQuote)
	require.Equal(t, up.ID, routed.Group.PartnerQuote.GroupID)
	require.Equal(t, original.ID, original.PartnerQuote.GroupID)
	require.Equal(t, 2.40, up.RateMultiplier)
	require.Same(t, original, k.Group)
	main := cloneAPIKeyWithGroup(&service.APIKey{Group: original}, up)
	require.Same(t, up, main.Group)
}
