//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBatch6TaggedGroupPricePreservesRelayScope(t *testing.T) {
	group := &Group{ModelPricing: []ChannelModelPricing{{
		Models: []string{"video-model"}, BillingMode: BillingModeVideo,
		VideoRules: []VideoRelayPriceRule{{}},
	}}}
	for _, model := range []string{"video-model", "video-model:tenant"} {
		require.Nil(t, matchGroupModelPricingForRelay(group, model, false), "text pricing must skip relay-only rules")
		price := matchGroupModelPricingForRelay(group, model, true)
		require.NotNil(t, price, "relay scope must survive both literal and tag-stripped lookup")
		require.Equal(t, BillingModeVideo, price.BillingMode)
	}
}
