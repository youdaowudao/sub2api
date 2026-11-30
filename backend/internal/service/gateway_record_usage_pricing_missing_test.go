//go:build unit && !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGatewayServiceRecordUsage_EmptyImageSizeDefaultsBeforeBillingAndPersistence(t *testing.T) {
	imagePrice2K := 0.19
	groupID := int64(901)
	usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
	svc := newGatewayRecordUsageServiceForTest(usageRepo, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{})

	err := svc.RecordUsage(context.Background(), &RecordUsageInput{
		Result: &ForwardResult{
			RequestID:      "gateway_image_default_size",
			Model:          "gemini-image",
			ImageCount:     1,
			ImageInputSize: "auto",
			Duration:       time.Second,
		},
		APIKey: &APIKey{
			ID:      801,
			GroupID: i64p(groupID),
			Group: &Group{
				ID:             groupID,
				RateMultiplier: 1.0,
				ImagePrice2K:   &imagePrice2K,
			},
		},
		User:    &User{ID: 601},
		Account: &Account{ID: 701},
	})

	require.NoError(t, err)
	require.NotNil(t, usageRepo.lastLog)
	require.Nil(t, usageRepo.lastLog.PricingMissingModel)
	require.Equal(t, 1, usageRepo.lastLog.ImageCount)
	require.NotNil(t, usageRepo.lastLog.ImageSize)
	require.Equal(t, ImageBillingSize2K, *usageRepo.lastLog.ImageSize)
	require.NotNil(t, usageRepo.lastLog.ImageInputSize)
	require.Equal(t, "auto", *usageRepo.lastLog.ImageInputSize)
	require.NotNil(t, usageRepo.lastLog.ImageSizeSource)
	require.Equal(t, ImageSizeSourceDefault, *usageRepo.lastLog.ImageSizeSource)
	require.InDelta(t, 0.19, usageRepo.lastLog.TotalCost, 1e-12)
	require.InDelta(t, 0.19, usageRepo.lastLog.ActualCost, 1e-12)
}

func TestGatewayServiceRecordUsage_PricingMissingUsesFinalCost(t *testing.T) {
	for _, tt := range []struct {
		name, model, upstream string
		search, images        int
		audio                 *AudioUsage
		missing               bool
		positive              bool
	}{
		{name: "unpriced", model: "not-priceable-alias", missing: true},
		{name: "unpriced_with_search", model: "not-priceable-alias", search: 1, missing: true, positive: true},
		{name: "mapped_to_priced", model: "not-priceable-alias", upstream: "claude-sonnet-4", positive: true},
		{name: "priced", model: "claude-sonnet-4", positive: true},
		{name: "default_image", model: "not-priceable-alias", images: 1, positive: true},
		{name: "default_audio", model: "not-priceable-alias", audio: &AudioUsage{Mode: "tts", DurationOrUnits: 1000}, positive: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			usageRepo := &openAIRecordUsageLogRepoStub{inserted: true}
			userRepo := &openAIRecordUsageUserRepoStub{}
			svc := newGatewayRecordUsageServiceForTest(usageRepo, userRepo, &openAIRecordUsageSubRepoStub{})
			err := svc.RecordUsage(context.Background(), &RecordUsageInput{
				Result: &ForwardResult{RequestID: "pricing-missing/" + tt.name, Model: tt.model, UpstreamModel: tt.upstream, Usage: ClaudeUsage{InputTokens: 20, OutputTokens: 10}, SearchCount: tt.search, ImageCount: tt.images, AudioUsage: tt.audio, Duration: time.Second},
				APIKey: &APIKey{ID: 1}, User: &User{ID: 2}, Account: &Account{ID: 3},
			})
			require.NoError(t, err)
			require.Equal(t, 1, usageRepo.calls)
			require.NotNil(t, usageRepo.lastLog)
			if tt.missing {
				require.NotNil(t, usageRepo.lastLog.PricingMissingModel)
				require.Equal(t, tt.model, *usageRepo.lastLog.PricingMissingModel)
			} else {
				require.Nil(t, usageRepo.lastLog.PricingMissingModel)
			}
			if tt.positive {
				require.Positive(t, usageRepo.lastLog.ActualCost)
				require.InDelta(t, usageRepo.lastLog.ActualCost, userRepo.lastAmount, 1e-12)
			} else {
				require.Zero(t, usageRepo.lastLog.ActualCost)
				require.Zero(t, userRepo.deductCalls)
			}
		})
	}
}

func TestGatewayServiceRecordUsage_PricingMissingAdoptedFreeResponse(t *testing.T) {
	usageRepo := &openAIRecordUsageBestEffortLogRepoStub{}
	svc, apiKey := newGatewayRecordUsageServiceWithResolverForTest(usageRepo)
	free := 0.0
	apiKey.Group.ModelPricing = []ChannelModelPricing{{Models: []string{"free-response-fixture"}, BillingMode: BillingModeToken, InputPrice: &free, OutputPrice: &free}}
	for _, model := range []string{"free-response-fixture", "not-priceable-alias"} {
		err := svc.RecordUsage(context.Background(), &RecordUsageInput{
			Result: &ForwardResult{RequestID: "pricing-free/" + model, Model: model, UpstreamResponseModel: "free-response-fixture", Usage: ClaudeUsage{InputTokens: 20, OutputTokens: 10}},
			APIKey: apiKey, User: &User{ID: 1}, Account: &Account{ID: 1, Platform: PlatformAnthropic},
			ChannelUsageFields: ChannelUsageFields{OriginalModel: model, BillingModelSource: BillingModelSourceResponse},
		})
		require.NoError(t, err)
		require.NotNil(t, usageRepo.lastLog)
		require.Zero(t, usageRepo.lastLog.ActualCost)
		require.Nil(t, usageRepo.lastLog.PricingMissingModel)
	}
}
