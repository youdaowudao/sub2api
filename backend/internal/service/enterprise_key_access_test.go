//go:build unit && !red_old

package service

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseKeyAccess(t *testing.T) {
	ctx := context.Background()
	owner := &User{ID: 4, EnterpriseID: 4}
	actor := &User{ID: 7, EnterpriseID: 4, Concurrency: 1, EnterpriseKeyAccess: &EnterpriseKeyAccess{MemberGroups: []int64{1, 3}}}
	a, b, c := int64(1), int64(2), int64(3)
	gateway := &GatewayService{groupRepo: &mockGroupRepoForGateway{groups: map[int64]*Group{
		a: {ID: a, ClaudeCodeOnly: true, FallbackGroupID: &b},
		b: {ID: b, Status: StatusActive, Platform: PlatformAnthropic, Hydrated: true, ClaudeCodeOnly: true, FallbackGroupID: &c},
		c: {ID: c, Status: StatusActive, Platform: PlatformAnthropic, Hydrated: true, RPMLimit: 9, RateMultiplier: 0.8},
	}}}
	_, selected, err := gateway.resolveGatewayGroup(WithEnterpriseGatewayUser(ctx, actor), &a)
	require.NoError(t, err)
	require.Equal(t, c, *selected)
	redirect := gateway.groupRepo.(*mockGroupRepoForGateway)
	reads := redirect.getByIDLiteCalls
	target, err := gateway.ResolveEnterpriseFallback(ctx, actor, redirect.groups[b])
	require.NoError(t, err)
	require.Equal(t, c, target.ID)
	require.Equal(t, 0.8, target.RateMultiplier)
	require.Equal(t, reads+1, redirect.getByIDLiteCalls)
	actor.EnterpriseKeyAccess.MemberGroups = []int64{a, b}
	_, err = gateway.ResolveEnterpriseFallback(ctx, actor, redirect.groups[c])
	require.ErrorIs(t, err, ErrEnterpriseFallbackGroup)
	_, _, err = gateway.resolveGatewayGroup(WithEnterpriseGatewayUser(ctx, actor), &a)
	require.ErrorIs(t, err, ErrEnterpriseFallbackGroup)
	actor.EnterpriseKeyAccess.MemberGroups = nil
	actor.EnterpriseKeyAccess.Restricted = true
	actor.EnterpriseKeyAccess.CompanyGroups = []int64{a}
	_, _, err = gateway.resolveGatewayGroup(WithEnterpriseGatewayUser(ctx, actor), &a)
	require.ErrorIs(t, err, ErrEnterpriseFallbackGroup)
	_, selected, err = gateway.resolveGatewayGroup(WithEnterpriseGatewayUser(ctx, owner), &a)
	require.NoError(t, err)
	require.Equal(t, c, *selected)

	// Zero remains unlimited for individual users. A company owner who
	// allocated every slot is rejected before trying a Redis reservation.
	slots := &ConcurrencyService{}
	_, err = slots.AcquireUserSlot(WithEnterpriseGatewayUser(ctx, owner), owner.ID, 0)
	require.ErrorIs(t, err, ErrEnterpriseNoConcurrency)
	personal, err := slots.AcquireUserSlot(ctx, 5, 0)
	require.NoError(t, err)
	require.True(t, personal.Acquired)
	personal.ReleaseFunc()
	relay := &VideoRelayService{gateway: &OpenAIGatewayService{}}
	require.Nil(t, relay.CheckSubmitMode(&APIKey{User: actor, Group: &Group{}}))
	require.NotNil(t, relay.CheckSubmitMode(&APIKey{User: actor, Group: &Group{SubscriptionType: SubscriptionTypeSubscription}}))

	t.Run("member_price", testEnterpriseMemberPrice)
	t.Run("subscription_group", func(t *testing.T) {
		subscription := &Group{ID: a, SubscriptionType: SubscriptionTypeSubscription}
		require.False(t, CanUserBindGroupFromSnapshot(actor, subscription, map[int64]bool{a: true}))
		require.True(t, CanUserBindGroupFromSnapshot(owner, subscription, map[int64]bool{a: true}))
	})
}

type enterpriseRateFixture struct {
	UserGroupRateRepository
	users []int64
}

func (r *enterpriseRateFixture) GetByUserAndGroup(_ context.Context, id, _ int64) (*float64, error) {
	r.users = append(r.users, id)
	rate := 0.5
	return &rate, nil
}

func testEnterpriseMemberPrice(t *testing.T) {
	const company = int64(4)
	actor := &User{ID: 7, EnterpriseID: company, EnterpriseRole: EnterpriseAdmin}
	group := profitControlTestGroup(11, 0.2, 0)
	key := &APIKey{ID: 10, UserID: actor.ID, User: actor, GroupID: &group.ID, Group: group}
	rates := &enterpriseRateFixture{}
	resolver := newUserGroupRateResolver(rates, nil, time.Minute, nil, "")
	gateway := &GatewayService{userGroupRateResolver: resolver}
	ctx := WithEnterpriseGatewayUser(profitControlTestCtx(group), actor)
	now := time.Now()
	got, _, _ := gateway.recordUsageMultipliers(ctx, key, actor, now)
	require.Equal(t, 0.5, got)
	estimate := inflightEstimateDeps{userGroupRate: gateway.ResolveUserGroupRateMultiplier}
	got, _ = estimate.rates(ctx, key, now)
	require.Equal(t, 0.5, got)
	other := &User{ID: 8, EnterpriseID: company}
	got, _, _ = gateway.recordUsageMultipliers(ctx, key, other, now)
	require.Equal(t, 0.5, got)
	require.Equal(t, []int64{company}, rates.users)
	require.Equal(t, company, gatewayRateUserID(ctx, 0))
	require.Equal(t, actor.ID, gatewayRateUserID(context.Background(), actor.ID))
	priced, _ := WithGatewayTokenRequestPricing(context.WithValue(ctx, ctxkey.UserID, actor.ID))
	priced = gateway.withGatewayProfitControlGate(priced, key.GroupID)
	profitGate, ok := priced.Value(openAIProfitControlGateCtxKey{}).(*openAIProfitControlGate)
	require.True(t, ok)
	require.InDelta(t, 0.4, profitGate.threshold, 1e-12)

	openai, speechKey, speechCtx, usage, billing, _ := speechQuoteFixture(2, 1)
	openai.userGroupRateResolver = newUserGroupRateResolver(rates, nil, time.Minute, nil, "")
	openaiGate := openai.resolveOpenAIProfitControlGate(ctx, key.GroupID)
	require.NotNil(t, openaiGate)
	require.InDelta(t, 0.4, openaiGate.threshold, 1e-12)
	speechKey.User = actor
	speechCtx = WithEnterpriseGatewayUser(speechCtx, actor)
	speechCtx, quote, err := openai.PrepareOpenAISpeechQuote(speechCtx, speechKey, "public-speech", now)
	require.NoError(t, err)
	require.Equal(t, 1.0, quote.ReservationAmount())
	require.Equal(t, actor.ID, quote.userID)
	require.Equal(t, actor.ID, speechCtx.Value(ctxkey.UserID))
	gate, ok := speechCtx.Value(openAIProfitControlGateCtxKey{}).(*openAIProfitControlGate)
	require.True(t, ok)
	require.InDelta(t, 0.4, gate.threshold, 1e-12)
	require.NoError(t, openai.RecordUsage(ctx, &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{RequestID: "member-price", Usage: OpenAIUsage{InputTokens: 100}, Model: "gpt-5.1"},
		APIKey: key, User: actor, Account: &Account{ID: 30, Platform: PlatformOpenAI},
	}))
	require.Equal(t, actor.ID, usage.lastLog.UserID)
	require.Equal(t, 0.5, usage.lastLog.RateMultiplier)
	require.Equal(t, company, billing.lastCmd.PayerID)
	require.Equal(t, actor.ID, billing.lastCmd.UserID)
	require.Equal(t, []int64{company, company}, rates.users)
}
