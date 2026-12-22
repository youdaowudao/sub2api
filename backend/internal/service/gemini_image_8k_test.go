//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

const gemini8KBody = `{"contents":[{"role":"user","parts":[{"text":"draw"}]}],"generationConfig":{"responseModalities":["IMAGE"],"imageConfig":{"imageSize":" 8k "}}}`

func TestGeminiNative8KObservedImage(t *testing.T) {
	image := geminiImageResponse(`{"inlineData":{"mimeType":"image/png","data":"` + geminiTestPNG + `"}}`)
	for _, tc := range []struct {
		name, platform, model, response, want string
	}{
		{"observed", PlatformGemini, "nano-banana-3", image, "8K"},
		{"fallback count only", PlatformGemini, "gemini-3-pro-image", geminiImageResponse(`{"text":"blocked"}`), "2K"},
		{"antigravity key", PlatformAntigravity, "nano-banana-3", image, "8K"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newGeminiSkippedWriteService(http.StatusOK, tc.response)
			account := geminiDefaultPolicyAPIKeyAccount()
			account.Platform = tc.platform
			result, err := svc.ForwardNative(context.Background(), newGeminiImageTestContext(t), account, tc.model, "generateContent", false, []byte(gemini8KBody))
			require.NoError(t, err)
			require.Equal(t, 1, result.ImageCount)
			require.Equal(t, tc.want, result.ImageSize)
			if tc.want == "8K" {
				require.Equal(t, "8K", result.ImageInputSize)
			}
			ApplyForwardImageBillingResolution(result)
			require.Equal(t, tc.want, result.ImageSize)
			if tc.want == "8K" {
				require.Equal(t, "input", result.ImageSizeSource)
				require.Empty(t, result.ImageOutputSize)
				require.Empty(t, result.ImageSizeBreakdown)
			}
		})
	}
}

func TestGemini8KCompatibilityUnchanged(t *testing.T) {
	require.Equal(t, "8K", normalizeOpenAIImageSizeTier("8K"))
	svc, _ := newGeminiSkippedWriteService(http.StatusOK, geminiImageResponse(`{"text":"ok"}`))
	c := newGeminiImageTestContext(t)
	c.Request.URL.Path = "/v1/messages"
	result, err := svc.Forward(context.Background(), c, geminiDefaultPolicyAPIKeyAccount(), []byte(`{"model":"gemini-3-pro-image","max_tokens":32,"messages":[{"role":"user","content":"draw"}],"generationConfig":{"imageConfig":{"imageSize":"8K"}}}`))
	require.NoError(t, err)
	require.Equal(t, "8K", result.ImageInputSize)
	require.Equal(t, "2K", result.ImageSize)
	ApplyForwardImageBillingResolution(result)
	require.Equal(t, "2K", result.ImageSize)
}

func TestGemini8KGroupWithoutTierUsesModelPrice(t *testing.T) {
	svc := newGatewayRecordUsageServiceForTest(nil, nil, nil)
	price2K := 0.12
	for _, price4K := range []float64{0.27, 0} {
		key := &APIKey{Group: &Group{ID: 1, ImagePrice2K: &price2K, ImagePrice4K: &price4K}}
		cost := svc.calculateImageCost(context.Background(), &ForwardResult{ImageCount: 1, ImageSize: "8K"}, key, "nano-banana-3", 1)
		require.InDelta(t, 0.3402, cost.ActualCost, 1e-9)
	}
}

func TestGemini8KPriceCards(t *testing.T) {
	const model = "nano-banana-3"
	svc := newGatewayRecordUsageServiceForTest(nil, nil, nil)
	result := &ForwardResult{ImageCount: 1, ImageSize: "8K"}
	group := &Group{ID: 1}
	key := &APIKey{Group: group}
	require.InDelta(t, 0.3402, svc.calculateImageCost(context.Background(), result, key, model, 1).ActualCost, 1e-9)
	standard, high, zero, flat := 0.25, 0.45, 0.0, 0.11
	for _, source := range []string{"group", "channel"} {
		for _, tc := range []struct {
			name    string
			include bool
			price   *float64
			want    float64
		}{
			{"missing", false, nil, flat},
			{"unset", true, nil, flat},
			{"explicit", true, &high, high},
			{"zero uses default", true, &zero, flat},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				group.ModelPricing = nil
				svc.resolver = newOpenAIImageChannelPricingResolverForTest(t, group.ID, model, flat)
				card := svc.resolver.channelService.cache.Load().(*channelCache).pricingByGroupModel[channelModelKey{groupID: group.ID, model: model}]
				card.Models = []string{model}
				card.Intervals = []PricingInterval{{TierLabel: "4K", PerRequestPrice: &standard}}
				if tc.include {
					card.Intervals = append(card.Intervals, PricingInterval{TierLabel: "8K", PerRequestPrice: tc.price, InputPrice: &flat})
				}
				if source == "group" {
					group.ModelPricing = []ChannelModelPricing{*card}
					svc.resolver = NewModelPricingResolver(nil, svc.billingService)
				}
				cost := svc.calculateImageCost(context.Background(), result, key, model, 1)
				require.Equal(t, tc.want, cost.ActualCost)
				require.Equal(t, "8K", result.ImageSize)
				if source == "channel" && tc.price != nil && *tc.price == 0 {
					// 标签零价继续回落到上下文区间，不能先借同卡 4K 标签。
					contextual := 0.18
					card.Intervals = append([]PricingInterval{{TierLabel: "1K", PerRequestPrice: &contextual}}, card.Intervals...)
					withInput := *result
					withInput.Usage.InputTokens = 10
					require.Equal(t, contextual, svc.calculateImageCost(context.Background(), &withInput, key, model, 1).ActualCost)
				}
			})
		}
	}
}
