//go:build unit && !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestInflightEstimateExplicitGemini8KAndIndependentImageTokens(t *testing.T) {
	groupID := int64(30)
	group := &Group{ID: groupID, Platform: PlatformGemini, RateMultiplier: 1}
	svc := newInflightEstimateGateway(t, nil)
	key := &APIKey{User: &User{ID: 1}, GroupID: &groupID, Group: group}
	ctx := context.Background()
	req := InflightEstimateRequest{Model: "gemini-nano-banana-3", Kind: InflightEstimateToken, MaxTokens: 10}
	text, _ := svc.EstimateInflightReservation(ctx, key, req)
	req.ImageOutput, req.ImageSize, req.ImageEndpoint = true, ImageBillingSize8K, true
	image, ok := svc.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.GreaterOrEqual(t, image, 0.3402)
	require.Greater(t, image, text)

	group.ImageRateIndependent, group.ImageRateMultiplier = true, 4
	req.Model = "gemini-text-fixture"
	group.ModelPricing = []ChannelModelPricing{{
		Models: []string{req.Model}, BillingMode: BillingModeToken,
		InputPrice: f64p(1e-6), OutputPrice: f64p(2e-6), ImageOutputPrice: f64p(3e-6),
	}}
	req.ImageSize = ""
	req.ImageOutput = false
	text, ok = svc.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 10*2e-6, text, 1e-12)
	req.ImageOutput = true
	image, ok = svc.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 10*3e-6*4, image, 1e-12)
}

func TestInflightIndependentImageTokensMatchEndpointSettlement(t *testing.T) {
	ctx := context.Background()
	at := time.Now()
	const model = "gpt-image-2"
	groupID := int64(31)
	imagePrice, tokenPrice := 0.02, 1.0
	group := &Group{
		ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 1,
		ImageRateIndependent: true, ImageRateMultiplier: 2, ImageCountBilling: true,
		ImagePrice1K: &imagePrice, ImagePrice2K: &imagePrice, ImagePrice4K: &imagePrice,
		ModelPricing: []ChannelModelPricing{{
			Models: []string{model}, BillingMode: BillingModeToken,
			InputPrice: &tokenPrice, OutputPrice: &tokenPrice,
			ImageOutputPrice: &tokenPrice,
		}},
	}
	key := &APIKey{User: &User{ID: 1}, GroupID: &groupID, Group: group}
	gw := newInflightEstimateGateway(t, nil)
	openAI := &OpenAIGatewayService{cfg: gw.cfg, billingService: gw.billingService, resolver: gw.resolver}
	req := InflightEstimateRequest{Model: model, Kind: InflightEstimateImage, MaxTokens: 1000, Units: 1}
	estimate, ok := gw.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 0.04, estimate, 1e-9)
	result := &OpenAIForwardResult{ImageCount: 1, ImageEndpoint: true, ImageSize: ImageBillingSize2K}
	tokens := UsageTokens{OutputTokens: 1000, ImageOutputTokens: 900}
	cost, err := openAI.calculateOpenAIRecordUsageCost(ctx, result, key, []string{model}, 1, 2, 1, 1, tokens, "", nil, false, at)
	require.NoError(t, err)
	require.InDelta(t, estimate, cost.ActualCost, 1e-9)

	// Mixed OpenAI Responses/Chat/WS still settle both token components even
	// with the group's dedicated image-count switch enabled.
	req.Kind, req.ImageOutput = InflightEstimateToken, true
	result.ImageEndpoint = false
	estimate, ok = gw.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 2000, estimate, 1e-9)
	cost, err = openAI.calculateOpenAIRecordUsageCost(ctx, result, key, []string{model}, 1, 2, 1, 1, tokens, "", nil, false, at)
	require.NoError(t, err)
	require.InDelta(t, 100, cost.OutputCost, 1e-9)
	require.InDelta(t, 1900, cost.ActualCost, 1e-9)
	require.GreaterOrEqual(t, estimate, cost.ActualCost)

	// Actual Gemini compatibility results mark their image output as the
	// dedicated endpoint. Keep the original text fallback estimate rather
	// than adding the new independent image-token amount to a fixed fee.
	group.Platform = PlatformGemini
	req.GeminiCompatible = true
	estimate, ok = gw.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 1000, estimate, 1e-9)
	gemini := &ForwardResult{ImageCount: 1, ImageEndpoint: true, ImageSize: ImageBillingSize2K,
		Usage: ClaudeUsage{OutputTokens: 1000, ImageOutputTokens: 900}}
	cost = gw.calculateRecordUsageCost(ctx, gemini, key, model, 1, 2, at)
	require.InDelta(t, 0.04, cost.ActualCost, 1e-9)

	// No explicit token pricing card means real image settlement remains
	// per-image even if the image-count override is disabled.
	group.Platform = PlatformOpenAI
	group.ImageCountBilling = false
	group.ModelPricing = nil
	req.Kind, req.GeminiCompatible = InflightEstimateImage, false
	result.ImageEndpoint = true
	estimate, ok = gw.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 0.04, estimate, 1e-9)
	cost, err = openAI.calculateOpenAIRecordUsageCost(ctx, result, key, []string{model}, 1, 2, 1, 1, tokens, "", nil, false, at)
	require.NoError(t, err)
	require.InDelta(t, estimate, cost.ActualCost, 1e-9)
}

func TestInflightKnownGeminiImageModelWithoutDeclaredSize(t *testing.T) {
	ctx := context.Background()
	const model = "gemini-nano-banana-3"
	size, image := GeminiImageReservationIntent(model, []byte(`{"model":"gemini-nano-banana-3","input":"draw"}`))
	require.True(t, image)
	require.Empty(t, size)
	groupID := int64(32)
	group := &Group{ID: groupID, Platform: PlatformGemini, RateMultiplier: 1,
		ImageRateIndependent: true, ImageRateMultiplier: 2,
		ModelPricing: []ChannelModelPricing{{Models: []string{model}, BillingMode: BillingModeToken,
			InputPrice: f64p(1), OutputPrice: f64p(1), ImageOutputPrice: f64p(1)}},
	}
	key := &APIKey{User: &User{ID: 1}, GroupID: &groupID, Group: group}
	gw := newInflightEstimateGateway(t, nil)
	req := InflightEstimateRequest{Model: model, Kind: InflightEstimateToken, MaxTokens: 1000, GeminiCompatible: true}
	estimate, ok := gw.EstimateInflightReservation(ctx, key, req)
	require.True(t, ok)
	require.InDelta(t, 2000, estimate, 1e-9)
	result := &ForwardResult{ImageCount: 1, ImageEndpoint: true, ImageSize: ImageBillingSize2K,
		Usage: ClaudeUsage{OutputTokens: 1000, ImageOutputTokens: 900}}
	cost := gw.calculateRecordUsageCost(ctx, result, key, model, 1, 2, time.Now())
	require.InDelta(t, 1900, cost.ActualCost, 1e-9)
	require.GreaterOrEqual(t, estimate, cost.ActualCost)
}
