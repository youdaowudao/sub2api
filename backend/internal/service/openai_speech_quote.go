package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/shopspring/decimal"
)

var ErrOpenAISpeechPricingUnavailable = errors.New("speech requires a positive fixed per-request price for the requested model")

// OpenAISpeechQuote is a request-local, server-created fixed quote. Its raw
// total and charge are retained for the original usage command's branch and
// account-multiplier semantics. Only the in-flight amount is quantized here.
// Private fields prevent a forwarded response or a caller-provided price from
// altering the quote after selection.
type OpenAISpeechQuote struct {
	keyID, userID, groupID int64
	model                  string
	pricingAt              time.Time
	baseMultiplier         float64
	multiplier             float64
	cost                   CostBreakdown
}

type openAISpeechQuoteContextKey struct{}

func (s *OpenAIGatewayService) speechBillingReady() bool {
	return s != nil && s.cfg != nil && s.cfg.RunMode == config.RunModeStandard &&
		s.resolver != nil && s.billingService != nil && s.usageBillingRepo != nil &&
		s.usageLogRepo != nil && s.billingCacheService != nil && s.deferredService != nil
}

func validSpeechBillingAmount(amount float64) bool {
	if !videoRelayFiniteNonnegative(amount) {
		return false
	}
	// Reuse the existing usage SQL monetary precision and range checks; they
	// allow positive sub-quantum amounts and reject overflow after rounding.
	_, _, err := videoRelaySQLAmount(decimal.NewFromFloat(amount))
	return err == nil
}

// PrepareOpenAISpeechQuote resolves the single configured price on the already
// authenticated group. It neither consults a channel/embedded default price
// nor estimates both sides of a mapping. The original profit gate uses the
// same request time and resolved user multiplier from this quote.
func (s *OpenAIGatewayService) PrepareOpenAISpeechQuote(ctx context.Context, key *APIKey, model string, pricingAt time.Time) (context.Context, *OpenAISpeechQuote, error) {
	if !s.speechBillingReady() || key == nil || key.ID <= 0 || key.User == nil || key.User.ID <= 0 ||
		key.GroupID == nil || !IsGroupContextValid(key.Group) || key.Group.ID != *key.GroupID || !isVideoRelayGroupPlatform(key.Group.Platform) ||
		(key.UserID != 0 && key.UserID != key.User.ID) {
		return ctx, nil, ErrBillingServiceUnavailable
	}
	if strings.TrimSpace(model) == "" {
		return ctx, nil, ErrOpenAISpeechPricingUnavailable
	}
	group := key.Group
	card := matchGroupModelPricing(group, model)
	if card == nil || card.BillingMode != BillingModePerRequest || card.PerRequestPrice == nil ||
		*card.PerRequestPrice <= 0 || !validSpeechBillingAmount(*card.PerRequestPrice) || len(card.Intervals) != 0 || card.TimePricing != nil {
		return ctx, nil, ErrOpenAISpeechPricingUnavailable
	}
	if current, ok := ctx.Value(ctxkey.Group).(*Group); ok && IsGroupContextValid(current) && current.ID != group.ID {
		return ctx, nil, ErrBillingServiceUnavailable
	}
	if current, ok := ctx.Value(ctxkey.UserID).(int64); ok && current != 0 && current != key.User.ID {
		return ctx, nil, ErrBillingServiceUnavailable
	}
	if pricingAt.IsZero() {
		pricingAt = timezone.Now()
	}
	base := group.RateMultiplier
	if key.PartnerSiteID == 0 {
		base = s.ResolveUserGroupRateMultiplier(ctx, key.User.BalancePayerID(), group.ID, group.RateMultiplier)
	}
	multiplier, _ := computePeakAwareMultipliers(key, base, pricingAt)
	if !videoRelayFiniteNonnegative(base) || !videoRelayFiniteNonnegative(multiplier) {
		return ctx, nil, ErrOpenAISpeechPricingUnavailable
	}
	resolved := s.resolver.resolveConfiguredPricing(card, model, PricingSourceGroup)
	cost, err := s.billingService.CalculateCostUnified(CostInput{
		Ctx: ctx, Model: model, GroupID: key.GroupID, Group: group, RequestCount: 1,
		RateMultiplier: multiplier, PricingAt: pricingAt, Resolver: s.resolver, Resolved: resolved,
	})
	if err != nil || cost == nil || cost.BillingMode != string(BillingModePerRequest) ||
		cost.TotalCost <= 0 || !validSpeechBillingAmount(cost.TotalCost) || !validSpeechBillingAmount(cost.ActualCost) {
		return ctx, nil, ErrOpenAISpeechPricingUnavailable
	}
	quote := &OpenAISpeechQuote{keyID: key.ID, userID: key.User.ID, groupID: group.ID, model: model,
		pricingAt: pricingAt, baseMultiplier: base, multiplier: multiplier, cost: *cost}
	// The authenticated group and user are the same ones the regular gate
	// reads. Internal tests/callers without a context copy use the supplied key.
	ctx = context.WithValue(ctx, ctxkey.Group, group)
	ctx = context.WithValue(ctx, ctxkey.UserID, key.User.ID)
	ctx = context.WithValue(ctx, openAIPricingAtCtxKey{}, pricingAt)
	ctx = context.WithValue(ctx, openAISpeechQuoteContextKey{}, quote)
	return s.withOpenAIProfitControlGate(ctx, key.GroupID), quote, nil
}

func (q *OpenAISpeechQuote) ReservationAmount() float64 {
	if q == nil {
		return 0
	}
	return QuantizeUsageBillingAmount(q.cost.ActualCost)
}

// ValidateAccount guards the account quota's multiplier-before-rounding
// amount before generation. The separate original profit gate still controls
// account eligibility, including its own validation of the raw multiplier.
func (q *OpenAISpeechQuote) ValidateAccount(account *Account) error {
	if q == nil || account == nil || account.IsShadow() ||
		!account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityAudioSpeech) ||
		!validSpeechBillingAmount(q.cost.TotalCost*account.BillingRateMultiplier()) {
		return ErrOpenAISpeechPricingUnavailable
	}
	return nil
}

func isOpenAISpeechUsageEndpoint(endpoint string) bool {
	return endpoint == "/v1/audio/speech" || endpoint == "/audio/speech"
}

func (q *OpenAISpeechQuote) matchesUsage(in *OpenAIRecordUsageInput) bool {
	if q == nil || !videoRelayFiniteNonnegative(q.baseMultiplier) || in == nil || in.APIKey == nil || in.User == nil || in.Result == nil || in.APIKey.GroupID == nil ||
		in.APIKey.Group == nil || in.APIKey.Group.ID != q.groupID || !isVideoRelayGroupPlatform(in.APIKey.Group.Platform) || in.APIKey.ID != q.keyID || in.User.ID != q.userID ||
		*in.APIKey.GroupID != q.groupID || in.Result.Model != q.model ||
		(in.OriginalModel != "" && in.OriginalModel != q.model) ||
		(!isOpenAISpeechUsageEndpoint(in.InboundEndpoint) && !isOpenAISpeechUsageEndpoint(in.UpstreamEndpoint)) ||
		!strings.HasPrefix(in.Result.RequestID, openAISpeechBillingRequestIDPrefix) ||
		len(in.Result.RequestID) <= len(openAISpeechBillingRequestIDPrefix) || in.Result.Stream || in.Result.OpenAIWSMode ||
		in.Result.ImageCount > 0 || in.Result.VideoCount > 0 || in.Result.AudioUsage != nil {
		return false
	}
	return q.ValidateAccount(in.Account) == nil
}

// The original channel cache lookup is shared across this speech request's
// model mapping, candidate restriction and final post-slot restriction. No
// second channel resolve or DB operation is required when the account snapshot
// is refreshed by the existing profit gate.
type openAISpeechChannelMappingContextKey struct{}
type openAISpeechChannelRoute struct {
	groupID   int64
	requested string
	mapping   ChannelMappingResult
	lookup    *channelLookup
}

func (s *OpenAIGatewayService) ResolveOpenAISpeechChannelMapping(ctx context.Context, groupID *int64, model string) (context.Context, ChannelMappingResult) {
	route := openAISpeechChannelRoute{requested: model, mapping: ChannelMappingResult{MappedModel: model}}
	if groupID != nil {
		route.groupID = *groupID
		if s.channelService != nil {
			// Same cached lookup and resolver as ResolveChannelMappingAndRestrict.
			route.lookup, _ = s.channelService.lookupGroupChannel(ctx, *groupID)
			if route.lookup != nil {
				route.mapping = resolveMapping(route.lookup, *groupID, model)
			}
		}
	}
	return context.WithValue(ctx, openAISpeechChannelMappingContextKey{}, route), route.mapping
}

func OpenAISpeechAccountRoutingAllowed(ctx context.Context, account *Account, forwardModel string) bool {
	route, ok := ctx.Value(openAISpeechChannelMappingContextKey{}).(openAISpeechChannelRoute)
	quote, quoteOK := ctx.Value(openAISpeechQuoteContextKey{}).(*OpenAISpeechQuote)
	if !ok || !quoteOK || quote == nil || quote.groupID != route.groupID || quote.model != route.requested ||
		account == nil || !account.IsModelSupported(forwardModel) {
		return false
	}
	expectedModel := route.requested
	if route.mapping.Mapped && strings.TrimSpace(route.mapping.MappedModel) != "" {
		expectedModel = strings.TrimSpace(route.mapping.MappedModel)
	}
	if forwardModel != expectedModel {
		return false
	}
	upstream := resolveOpenAISpeechUpstreamModel(account, forwardModel)
	if upstream == "" {
		return false
	}
	if route.lookup == nil {
		return true
	}
	if route.mapping.BillingModelSource == BillingModelSourceUpstream {
		return !checkRestricted(route.lookup, route.groupID, upstream)
	}
	billingModel := billingModelForRestriction(route.mapping.BillingModelSource, route.requested, route.mapping.MappedModel)
	return billingModel == "" || !checkRestricted(route.lookup, route.groupID, billingModel)
}
