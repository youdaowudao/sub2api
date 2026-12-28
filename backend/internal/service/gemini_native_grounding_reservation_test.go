//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGeminiNativeGroundingReservation(t *testing.T) {
	groupID := int64(77)
	price, zero := 14.0, 0.0
	group := &Group{
		ID: groupID, Platform: PlatformGemini, RateMultiplier: 2.2, SearchPricePer1k: &price,
		ModelPricing: []ChannelModelPricing{{
			Models: []string{"gemini-3-flash-preview", "gemini-2.5-flash"}, BillingMode: BillingModeToken,
			InputPrice: testPtrFloat64(0.50 / 1_000_000), OutputPrice: testPtrFloat64(3.00 / 1_000_000),
		}},
	}
	gateway := newInflightEstimateGateway(t, nil)
	key := &APIKey{User: &User{ID: 1}, GroupID: &groupID, Group: group}
	for _, tc := range []struct {
		model string
		price *float64
		want  float64
	}{
		{"gemini-3-flash-preview", &price, 0.0308},
		{"gemini-2.5-flash", &price, 0},
		{"gemini-3-flash-preview", nil, 0},
		{"gemini-3-flash-preview", &zero, 0},
	} {
		group.SearchPricePer1k = tc.price
		req := InflightEstimateRequest{Model: tc.model, BodyBytes: 400, MaxTokens: 300}
		base, priced := gateway.EstimateInflightReservation(t.Context(), key, req)
		require.True(t, priced)
		req.GeminiGrounding, req.SearchCalls = true, 1
		estimate, priced := gateway.EstimateInflightReservation(t.Context(), key, req)
		require.True(t, priced)
		require.InDelta(t, tc.want, estimate-base, 1e-12, tc.model)
	}
	group.SearchPricePer1k = &price
	req := InflightEstimateRequest{Model: "gemini-3-flash-preview", BodyBytes: 400, MaxTokens: 300}
	deps := inflightEstimateDeps{billing: gateway.billingService, resolver: gateway.resolver}
	base := deps.estimateOne(t.Context(), key, req.Model, req.Model, req, 2.2, 2.2)
	req.GeminiGrounding, req.SearchCalls = true, 1
	require.Equal(t, base, deps.estimateOne(t.Context(), key, req.Model, "gemini-2.5-flash", req, 2.2, 2.2))
	group.Platform = PlatformOpenAI
	require.Equal(t, base, deps.estimateOne(t.Context(), key, req.Model, req.Model, req, 2.2, 2.2))
	group.Platform = PlatformGemini
	req.Model = "gemini-3-unknown"
	require.Zero(t, deps.estimateOne(t.Context(), key, req.Model, req.Model, req, 2.2, 2.2))
}
