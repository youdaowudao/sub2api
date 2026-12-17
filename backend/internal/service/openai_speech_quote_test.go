//go:build unit && !red_old

package service

import (
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func speechQuoteFixture(price, rate float64) (*OpenAIGatewayService, *APIKey, context.Context, *openAIRecordUsageLogRepoStub, *openAIRecordUsageBillingRepoStub, *openAIUserGroupRateRepoStub) {
	usage := &openAIRecordUsageLogRepoStub{inserted: true}
	billing := &openAIRecordUsageBillingRepoStub{}
	rateRepo := &openAIUserGroupRateRepoStub{rate: &rate}
	svc := newOpenAIRecordUsageServiceWithBillingRepoForTest(usage, billing, &openAIRecordUsageUserRepoStub{}, &openAIRecordUsageSubRepoStub{}, rateRepo)
	svc.cfg.RunMode = config.RunModeStandard
	svc.resolver = NewModelPricingResolver(nil, svc.billingService)
	svc.userGroupRateResolver.cache = nil
	group := profitControlTestGroup(11, .2, 0)
	group.ModelPricing = []ChannelModelPricing{{Models: []string{"public-*"}, BillingMode: BillingModePerRequest, PerRequestPrice: &price}}
	user := &User{ID: 7, Balance: 100}
	key := &APIKey{ID: 13, UserID: user.ID, User: user, GroupID: &group.ID, Group: group}
	ctx := context.WithValue(profitControlTestCtx(group), ctxkey.UserID, user.ID)
	return svc, key, ctx, usage, billing, rateRepo
}

func TestOpenAISpeechQuoteFixedFundsAndProfitGate(t *testing.T) {
	svc, key, ctx, usage, billing, rates := speechQuoteFixture(4e-9, 10)
	key.Group.SubscriptionType = SubscriptionTypeSubscription
	at := time.Now()
	ctx, quote, err := svc.PrepareOpenAISpeechQuote(ctx, key, "public-speech", at)
	require.NoError(t, err)
	require.NotNil(t, quote)
	require.Equal(t, at, OpenAIPricingAtFromContext(ctx))
	require.Equal(t, 1, rates.calls, "quote and original profit gate must share the one user multiplier")
	require.Equal(t, float64(4e-8), quote.ReservationAmount())
	gate, ok := ctx.Value(openAIProfitControlGateCtxKey{}).(*openAIProfitControlGate)
	require.True(t, ok)
	require.InDelta(t, 8, gate.threshold, 1e-12)
	accountRate := 10.0
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, RateMultiplier: &accountRate,
		Credentials: map[string]any{"base_url": "https://fixture.invalid", "openai_capabilities": []string{"chat_completions", "audio_speech"}},
		Extra:       map[string]any{"quota_limit": 100.0}}
	vetoed, _ := OpenAIProfitControlVeto(ctx, account)
	require.True(t, vetoed, "existing profit gate rejects an account above the threshold")
	// After selecting an eligible account the fixed quote remains the same;
	// quota multiplication uses the original raw cost, not its rounded zero.
	require.NoError(t, quote.ValidateAccount(account))
	key.Group.ProfitControlEnabled = false
	key.Group.ModelPricing[0].PerRequestPrice = new(float64)
	key.Group.RateMultiplier = 99
	result := &OpenAIForwardResult{RequestID: "openai_speech:fixture-one", Model: "public-speech", UpstreamModel: "private-mapped", UpstreamResponseModel: "unrelated", UpstreamHeaders: http.Header{"X-Request-Id": []string{"same-upstream"}}}
	in := &OpenAIRecordUsageInput{Result: result, APIKey: key, User: key.User, Account: account, Subscription: &UserSubscription{ID: 21},
		InboundEndpoint: "/v1/audio/speech", UpstreamEndpoint: "/v1/audio/speech", SpeechQuote: quote,
		ChannelUsageFields: ChannelUsageFields{OriginalModel: "public-speech", ChannelMappedModel: "private-mapped", BillingModelSource: BillingModelSourceResponse}}
	require.NoError(t, svc.RecordUsage(ctx, in))
	require.Equal(t, 1, rates.calls, "usage must not resolve the multiplier again")
	require.Equal(t, 1, billing.calls)
	require.Equal(t, "openai_speech:fixture-one", billing.lastCmd.RequestID)
	require.Equal(t, float64(4e-8), billing.lastCmd.SubscriptionCost)
	require.Zero(t, billing.lastCmd.BalanceCost)
	require.Equal(t, float64(4e-8), billing.lastCmd.AccountQuotaCost)
	require.Equal(t, float64(4e-9), usage.lastLog.TotalCost)
	require.InDelta(t, 4e-8, usage.lastLog.ActualCost, 1e-16)
	require.Equal(t, string(BillingModePerRequest), *usage.lastLog.BillingMode)
	require.Equal(t, "public-speech", usage.lastLog.RequestedModel)
	// A different client or upstream id cannot collapse an event; issuing the
	// same mandatory usage again instead keeps its trusted local identifier.
	ctx = context.WithValue(ctx, ctxkey.ClientRequestID, "reused-client-id")
	require.NoError(t, svc.RecordUsage(ctx, in))
	require.Equal(t, "openai_speech:fixture-one", billing.lastCmd.RequestID)
	// Ordinary gates retain their normal multiplier resolution rather than
	// accidentally adopting a quote from another request.
	key.Group.ProfitControlEnabled = true
	ordinary := context.WithValue(profitControlTestCtx(key.Group), ctxkey.UserID, key.User.ID)
	ordinary, _ = svc.WithOpenAIRequestPricingContext(ordinary, key.GroupID)
	require.Equal(t, 2, rates.calls)
	ordinaryGate, _ := ordinary.Value(openAIProfitControlGateCtxKey{}).(*openAIProfitControlGate)
	require.NotNil(t, ordinaryGate)
	require.InDelta(t, 8, ordinaryGate.threshold, 1e-12)
	ordinaryUsage := OpenAIUsage{InputTokens: 100, OutputTokens: 50}
	expected := expectedOpenAICost(t, svc, "gpt-5.1", ordinaryUsage, 10)
	require.NoError(t, svc.RecordUsage(ordinary, &OpenAIRecordUsageInput{Result: &OpenAIForwardResult{RequestID: "ordinary-token-fixture", Model: "gpt-5.1", Usage: ordinaryUsage}, APIKey: key, User: key.User, Account: account, Subscription: &UserSubscription{ID: 21}, InboundEndpoint: "/v1/responses"}))
	require.Equal(t, 3, rates.calls)
	require.InDelta(t, expected.ActualCost, usage.lastLog.ActualCost, 1e-12, "ordinary token pricing stays on its original path")
}

func TestOpenAISpeechQuoteRejectsUnpricedOrUnboundUsage(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*ChannelModelPricing)
	}{
		{"missing", func(p *ChannelModelPricing) { p.PerRequestPrice = nil }},
		{"zero", func(p *ChannelModelPricing) { p.PerRequestPrice = new(float64) }},
		{"nonfinite", func(p *ChannelModelPricing) { x := math.Inf(1); p.PerRequestPrice = &x }},
		{"overflow", func(p *ChannelModelPricing) { x := 1e10; p.PerRequestPrice = &x }},
		{"token", func(p *ChannelModelPricing) { p.BillingMode = BillingModeToken }},
		{"video", func(p *ChannelModelPricing) { p.BillingMode = BillingModeVideo }},
		{"tier", func(p *ChannelModelPricing) { p.Intervals = []PricingInterval{{MinTokens: 1}} }},
		{"time", func(p *ChannelModelPricing) { p.TimePricing = &ChannelTimePricing{} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, key, ctx, _, _, rates := speechQuoteFixture(.1, 1)
			tc.edit(&key.Group.ModelPricing[0])
			_, quote, err := svc.PrepareOpenAISpeechQuote(ctx, key, "public-model", time.Now())
			require.ErrorIs(t, err, ErrOpenAISpeechPricingUnavailable)
			require.Nil(t, quote)
			require.Zero(t, rates.calls)
		})
	}
	svc, key, ctx, _, billing, _ := speechQuoteFixture(.1, 0)
	ctx, quote, err := svc.PrepareOpenAISpeechQuote(ctx, key, "public-model", time.Now())
	require.NoError(t, err)
	require.Zero(t, quote.ReservationAmount(), "a positive price and effective zero rate are valid")
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Credentials: map[string]any{"base_url": "https://fixture.invalid", "openai_capabilities": []string{"audio_speech"}}}
	in := &OpenAIRecordUsageInput{Result: &OpenAIForwardResult{RequestID: "ordinary-id", Model: "public-model"}, APIKey: key, User: key.User, Account: account, SpeechQuote: quote}
	require.Error(t, svc.RecordUsage(ctx, in))
	require.Zero(t, billing.calls)
	svc.usageBillingRepo = nil
	_, _, err = svc.PrepareOpenAISpeechQuote(ctx, key, "public-model", time.Now())
	require.ErrorIs(t, err, ErrBillingServiceUnavailable)
	in.Result.RequestID = "openai_speech:fixture"
	in.InboundEndpoint = "/v1/audio/speech"
	require.ErrorIs(t, svc.RecordUsage(ctx, in), ErrBillingServiceUnavailable)
	require.Zero(t, billing.calls, "speech cannot fall back to legacy, non-deduplicated billing")
}

func TestOpenAISpeechFinalChannelRestrictionUsesActualMappedAccount(t *testing.T) {
	svc, key, ctx, _, _, _ := speechQuoteFixture(.1, 1)
	ctx, _, err := svc.PrepareOpenAISpeechQuote(ctx, key, "public-speech", time.Now())
	require.NoError(t, err)
	for _, source := range []string{BillingModelSourceRequested, BillingModelSourceUpstream} {
		allowed := "public-speech"
		if source == BillingModelSourceUpstream {
			allowed = "allowed-provider"
		}
		groupQuote := VideoRelayQuoteGroup{ID: key.Group.ID, Platform: PlatformOpenAI, Channel: &VideoRelayQuoteChannel{ID: 1, RestrictModels: true, BillingModelSource: source,
			Mapping: map[string]map[string]string{PlatformOpenAI: {"public-speech": "intermediate"}}, Pricing: []ChannelModelPricing{{Platform: PlatformOpenAI, Models: []string{allowed}}}}}
		lookup := groupQuote.lookup()
		mapping := resolveMapping(lookup, key.Group.ID, "public-speech")
		routeCtx := context.WithValue(ctx, openAISpeechChannelMappingContextKey{}, openAISpeechChannelRoute{groupID: key.Group.ID, requested: "public-speech", mapping: mapping, lookup: lookup})
		account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Extra: map[string]any{"openai_passthrough": true},
			Credentials: map[string]any{"model_mapping": map[string]any{"intermediate": "allowed-provider"}}}
		require.True(t, OpenAISpeechAccountRoutingAllowed(routeCtx, account, "intermediate"))
		require.False(t, OpenAISpeechAccountRoutingAllowed(routeCtx, account, "other"))
		// A post-slot account snapshot with a changed mapping is checked with
		// the same already-read restriction snapshot; no new lookup is needed.
		account.Credentials = map[string]any{"model_mapping": map[string]any{"intermediate": "blocked-provider"}}
		require.Equal(t, source == BillingModelSourceRequested, OpenAISpeechAccountRoutingAllowed(routeCtx, account, "intermediate"))
	}
}

func TestCompositeSpeechQuoteUsesOriginalPriceAndUsage(t *testing.T) {
	svc, key, ctx, usage, billing, rates := speechQuoteFixture(0.125, 2)
	key.Group.Platform = PlatformComposite
	key.Group.ProfitControlEnabled = false
	key.Group.ModelPricing[0].Platform = PlatformOpenAI
	ctx = WithResolvedTargetPlatform(ctx, PlatformOpenAI)
	ctx, quote, err := svc.PrepareOpenAISpeechQuote(ctx, key, "public-speech", time.Now())
	require.NoError(t, err)
	require.Equal(t, 0.25, quote.ReservationAmount())
	account := &Account{ID: 42, Platform: PlatformOpenAI, Type: AccountTypeAPIKey,
		Credentials: map[string]any{"base_url": "https://fixture.invalid", "openai_capabilities": []string{"audio_speech"}}}
	require.NoError(t, svc.RecordUsage(ctx, &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{RequestID: "openai_speech:composite-fixture", Model: "public-speech", UpstreamModel: "private-mapped"},
		APIKey: key, User: key.User, Account: account, SpeechQuote: quote, QuotaPlatform: QuotaPlatform(ctx, key),
		InboundEndpoint: "/v1/audio/speech", UpstreamEndpoint: "/v1/audio/speech",
	}))
	require.Equal(t, 1, rates.calls)
	require.Equal(t, 0.25, billing.lastCmd.BalanceCost)
	require.Equal(t, 0.25, usage.lastLog.ActualCost)
}
