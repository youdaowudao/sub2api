//go:build unit && !red_old

package handler

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	batch6WSPublicModel = "gpt-5.6-sol"
	batch6WSOpenAIModel = "gpt-5.4"
	batch6WSGrokModel   = "grok-4.3"
)

// Keep the existing quota read/write observer. Only the next OpenAI quota read
// changes after the client has observed and settled the first logical turn.
type batch6WSPoolQuotaCache struct {
	*wsLogicalQuotaCache
	openAIExhausted atomic.Bool
	exhaustedReads  atomic.Int32
}

func (c *batch6WSPoolQuotaCache) GetUserPlatformQuotaCache(ctx context.Context, userID int64, platform string) (*service.UserPlatformQuotaCacheEntry, bool, error) {
	entry, hit, err := c.wsLogicalQuotaCache.GetUserPlatformQuotaCache(ctx, userID, platform)
	if err == nil && entry != nil && platform == service.PlatformOpenAI && c.openAIExhausted.Load() {
		entry.DailyUsageUSD = *entry.DailyLimitUSD
		c.exhaustedReads.Add(1)
	}
	return entry, hit, err
}

type batch6WSPoolFixture struct {
	request openAIResponsesWSUsageLogCase
	keys    *wsGroupPricingAPIKeyRepoStub
	cache   *batch6WSPoolQuotaCache
	quota   *wsLogicalQuotaRepo
	rpm     *wsLogicalTurnRPMProbe
	bills   *compatStreamUsageBillingRepo
}

func newBatch6WSPoolFixture() batch6WSPoolFixture {
	keys := newWSGroupPricingAPIKeyRepoStub(1)
	keys.apiKey.User.Balance = 100
	keys.apiKey.User.RPMLimit = 100
	keys.group.RPMLimit = 100
	keys.group.Platform = service.PlatformComposite
	cache := &batch6WSPoolQuotaCache{wsLogicalQuotaCache: &wsLogicalQuotaCache{
		wsLogicalTurnReservationProbe: &wsLogicalTurnReservationProbe{
			preOutputRecoveryBillingCache: &preOutputRecoveryBillingCache{newHandlerInflightCache(100)},
		},
	}}
	quota := &wsLogicalQuotaRepo{}
	rpm := &wsLogicalTurnRPMProbe{}
	bills := &compatStreamUsageBillingRepo{}
	resolver := service.NewCompositeRouteResolver(nil)
	resolver.SetModelOwnershipResolver(func(context.Context, int64, string) (service.CompositeModelOwnership, error) {
		return service.CompositeModelOwnership{
			Matched:               true,
			CandidatePlatforms:    []string{service.PlatformOpenAI, service.PlatformGrok},
			RequiredClaimStrength: service.CompositeClaimExplicit,
		}, nil
	})
	openAIPrice, grokPrice := 0.04, 0.09
	channel := &openAIWSUsageHandlerChannelRepoStub{
		channels: []service.Channel{{
			ID: 7701, Name: "ws-pool-platform-mapping", Status: service.StatusActive,
			GroupIDs: []int64{wsGroupPricingGroupID},
			ModelMapping: map[string]map[string]string{
				service.PlatformOpenAI: {batch6WSPublicModel: batch6WSOpenAIModel},
				service.PlatformGrok:   {batch6WSPublicModel: batch6WSGrokModel},
			},
			BillingModelSource: service.BillingModelSourceChannelMapped,
			ModelPricing: []service.ChannelModelPricing{
				{Platform: service.PlatformOpenAI, Models: []string{batch6WSOpenAIModel}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &openAIPrice},
				{Platform: service.PlatformGrok, Models: []string{batch6WSGrokModel}, BillingMode: service.BillingModePerRequest, PerRequestPrice: &grokPrice},
			},
		}},
		groupPlatforms: map[int64]string{wsGroupPricingGroupID: service.PlatformComposite},
	}
	return batch6WSPoolFixture{
		keys: keys, cache: cache, quota: quota, rpm: rpm, bills: bills,
		request: openAIResponsesWSUsageLogCase{
			firstPayload: wsGroupPricingFirst, secondPayload: wsGroupPricingSecond,
			ingressMode:  service.OpenAIWSIngressModeHTTPBridge,
			standardMode: true, standardInflight: true,
			apiKeyService: newWSGroupPricingAPIKeyService(keys), apiKeyCredential: wsGroupPricingKey,
			group: &keys.group, compositeResolver: resolver, channelRepo: channel,
			standardBillingCache: cache, standardQuotaRepo: quota, standardRPMCache: rpm, standardBillingRepo: bills,
			accountVariants: func(primary service.Account) []service.Account {
				primary.GroupIDs = []int64{wsGroupPricingGroupID}
				primary.Priority = 1
				primary.Credentials["model_mapping"] = map[string]any{
					batch6WSPublicModel: batch6WSOpenAIModel, batch6WSOpenAIModel: batch6WSOpenAIModel,
				}
				replacement := primary
				replacement.ID++
				replacement.Name = "grok-ws-pool-replacement"
				replacement.Platform = service.PlatformGrok
				replacement.Priority = 2
				replacement.Credentials = map[string]any{
					"api_key": "grok-pool-test", "base_url": primary.Credentials["base_url"],
					"model_mapping": map[string]any{batch6WSPublicModel: batch6WSGrokModel, batch6WSGrokModel: batch6WSGrokModel},
				}
				return []service.Account{primary, replacement}
			},
		},
	}
}

func TestBatch6WSPoolNextTurnRejectsActualPlatformQuota(t *testing.T) {
	fixture := newBatch6WSPoolFixture()
	var requests atomic.Int32
	fixture.request.onUpstreamRequest = func(*service.ConcurrencyService, []byte) { requests.Add(1) }
	fixture.request.afterCompleted = func(turn int) {
		if turn != 1 {
			return
		}
		require.Eventually(t, func() bool {
			fixture.quota.mu.Lock()
			defer fixture.quota.mu.Unlock()
			return len(fixture.quota.events) == 1
		}, time.Second, time.Millisecond)
		fixture.cache.openAIExhausted.Store(true)
	}
	fixture.request.secondTurnCloseExpected = true
	fixture.request.secondTurnErrorMessage = "Daily usage quota exhausted for this platform"
	fixture.request.closeStatus = coderws.StatusPolicyViolation
	fixture.request.closeReason = "generation rejected before forwarding"

	runOpenAIResponsesWebSocketUsageLogCase(t, fixture.request)

	require.Positive(t, fixture.cache.exhaustedReads.Load(), "the second response.create must read the selected OpenAI platform quota")
	require.Equal(t, int32(1), requests.Load(), "the rejected logical turn must make zero upstream requests")
	fixture.quota.mu.Lock()
	events := append([]wsLogicalQuotaEvent(nil), fixture.quota.events...)
	fixture.quota.mu.Unlock()
	require.Len(t, events, 1, "the rejected logical turn must not be settled")
	require.Equal(t, service.PlatformOpenAI, events[0].platform)
	require.InDelta(t, 0.04, events[0].cost, 1e-12)
	require.Eventually(t, func() bool { return fixture.cache.count() == 0 }, time.Second, time.Millisecond)
}

func TestBatch6WSPoolSecondTurnFailoverRebindsPlatformAndMapping(t *testing.T) {
	fixture := newBatch6WSPoolFixture()
	fixture.request.standardBridgeRetryAt = 2
	fixture.request.secondPayload = `{"type":"response.create","model":"gpt-5.6-sol","input":[{"role":"user","content":"continue this conversation"}],"stream":false}`
	got := runOpenAIResponsesWebSocketUsageLogCase(t, fixture.request)

	require.Len(t, got.upstreamPayloads, 3, "two logical turns contain one pre-output 429 and one retry")
	for i, want := range []string{batch6WSOpenAIModel, batch6WSOpenAIModel, batch6WSGrokModel} {
		require.Equal(t, want, gjson.GetBytes(got.upstreamPayloads[i], "model").String(), "physical attempt %d must use its actual platform's channel mapping", i+1)
	}
	require.Len(t, got.logs, 2, "a failed pre-output attempt must not add a bill")
	for i, wantModel := range []string{batch6WSOpenAIModel, batch6WSGrokModel} {
		log := got.logs[i]
		require.Equal(t, int64(9901+i), log.AccountID)
		require.NotNil(t, log.GroupID)
		require.Equal(t, wsGroupPricingGroupID, *log.GroupID, "failover must retain the authenticated group")
		require.Equal(t, batch6WSPublicModel, log.RequestedModel)
		require.NotNil(t, log.UpstreamModel)
		require.Equal(t, wantModel, *log.UpstreamModel)
		require.NotNil(t, log.ChannelID)
		require.Equal(t, int64(7701), *log.ChannelID)
		require.NotNil(t, log.ModelMappingChain)
		require.Equal(t, batch6WSPublicModel+"→"+wantModel, *log.ModelMappingChain)
	}
	fixture.quota.mu.Lock()
	events := append([]wsLogicalQuotaEvent(nil), fixture.quota.events...)
	fixture.quota.mu.Unlock()
	fixture.cache.mu.Lock()
	cacheEvents := append([]wsLogicalQuotaEvent(nil), fixture.cache.events...)
	reads := append([]wsLogicalQuotaEvent(nil), fixture.cache.reads...)
	fixture.cache.mu.Unlock()
	require.Len(t, events, 2)
	require.Equal(t, events, cacheEvents)
	for i, wantPlatform := range []string{service.PlatformOpenAI, service.PlatformGrok} {
		require.Equal(t, fixture.keys.apiKey.UserID, events[i].userID)
		require.Equal(t, wantPlatform, events[i].platform, "settlement must use the successful attempt's platform")
		require.InDelta(t, []float64{0.04, 0.09}[i], events[i].cost, 1e-12)
	}
	grokRead := false
	for _, read := range reads {
		grokRead = grokRead || read.platform == service.PlatformGrok
	}
	require.True(t, grokRead, "the replacement platform quota must be checked")
	fixture.bills.mu.Lock()
	commands := append([]*service.UsageBillingCommand(nil), fixture.bills.commands...)
	fixture.bills.mu.Unlock()
	require.Len(t, commands, 2)
	require.NotEqual(t, commands[0].RequestID, commands[1].RequestID)
	for i, command := range commands {
		require.Equal(t, fixture.keys.apiKey.ID, command.APIKeyID)
		require.Equal(t, fixture.keys.apiKey.UserID, command.UserID)
		require.Equal(t, got.logs[i].AccountID, command.AccountID)
		require.InDelta(t, []float64{0.04, 0.09}[i], command.BalanceCost, 1e-12)
	}
	require.Equal(t, int32(2), fixture.rpm.count.Load(), "one user RPM increment per logical turn")
	require.Equal(t, int32(2), fixture.rpm.groupCount.Load(), "one group RPM increment per logical turn")
	require.Equal(t, int32(2), fixture.cache.reserves.Load(), "retry keeps the logical turn's existing reservation")
	require.Equal(t, 3, fixture.keys.lookupCount(), "retry must not authenticate the same logical turn again")
	require.Eventually(t, func() bool { return fixture.cache.count() == 0 }, time.Second, time.Millisecond)
}
