//go:build unit && !red_old

package service

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoRelayBillingAmountText(t *testing.T) {
	task := &VideoRelayTask{HoldAmountText: "999999999999.12345678", BillingState: VideoRelayCharged}
	require.NoError(t, task.SetVideoRelayAmountTexts())
	b := VideoRelayCustomerBilling(task)
	require.Equal(t, "999999999999.12345678", b.MaximumAmount)
	require.Equal(t, b.MaximumAmount, *b.ChargedAmount)
	require.Equal(t, "0.00000000", *b.RefundedAmount)
	actual := "999999999999.12345677"
	task.ChargedAmountText = &actual
	require.NoError(t, task.SetVideoRelayAmountTexts())
	b = VideoRelayCustomerBilling(task)
	require.Equal(t, "0.00000001", *b.RefundedAmount)
	task.ChargedAmountText = nil
	task.BillingState = VideoRelayRefunded
	b = VideoRelayCustomerBilling(task)
	require.Equal(t, b.MaximumAmount, *b.RefundedAmount)
	require.Equal(t, "0.00000000", *b.ChargedAmount)
	task.BillingState = VideoRelayHeld
	b = VideoRelayCustomerBilling(task)
	require.Nil(t, b.ChargedAmount)
	require.Nil(t, b.RefundedAmount)
}

func TestVideoRelaySettlementAmountGuard(t *testing.T) {
	task := &VideoRelayTask{HoldAmountText: "5.00000000", HoldAmount: 5, TotalCost: 4, RateMultiplier: 1.25}
	got, err := ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 2.5})
	require.NoError(t, err)
	require.Equal(t, 2.5, got.ActualCost)
	for _, p := range []VideoRelaySettlementAmounts{{TotalCost: 4, ActualCost: 5.00000001}, {TotalCost: 4.1, ActualCost: 5}, {TotalCost: 1, ActualCost: math.NaN()}, {TotalCost: -1, ActualCost: 0}} {
		_, err := ResolveVideoRelaySettlementAmounts(task, &p)
		require.Error(t, err)
	}
	task.HoldAmountText = "10000000.00000000"
	_, err = ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 2.5})
	require.Error(t, err)
	task.HoldAmountText = "5.00000000"
	task.TotalCostText = "1.99999999"
	_, err = ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 1})
	require.Error(t, err)
	task.TotalCostText = "4.00000000"
	task.RateMultiplier = 0
	_, err = ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 1})
	require.Error(t, err)
	_, err = ResolveVideoRelaySettlementAmounts(task, &VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 0})
	require.NoError(t, err)
}

func TestVideoRelayQuotedInsufficientBalance(t *testing.T) {
	q := videoRelayReservationQuote(4.98, false, nil, 6, "720p", 1)
	member := videoRelayBalanceFailure(q, ErrEnterpriseBalanceInsufficient)
	require.Equal(t, 402, member.Status)
	require.Equal(t, "4.98000000", member.BillingDetail.RequiredAmount)
	require.Nil(t, member.BillingDetail.AvailableBalance)
	require.Nil(t, member.BillingDetail.Shortfall)
	err := videoRelayBalanceFailure(q, &VideoRelayInsufficientBalance{Available: "4.00000000"})
	require.Equal(t, "4.98000000", err.BillingDetail.RequiredAmount)
	require.Equal(t, "0.98000000", *err.BillingDetail.Shortfall)
	require.Equal(t, "0.00000000", *err.BillingDetail.ReferenceMaxAmount)
	require.Equal(t, 402, err.Status)
	err = videoRelayBalanceFailure(q, &VideoRelayInsufficientBalance{Available: "5.00000000"})
	require.Nil(t, err.BillingDetail.Shortfall)
	require.Contains(t, err.Message, "余额已变化")
	q = videoRelayReservationQuote(4.98, true, nil, 6, "720p", 1)
	require.Nil(t, q.BaseAmount)
	require.Nil(t, q.ReferenceMaxAmount)
}

func TestVideoRelayBillingUsesLockedSources(t *testing.T) {
	accountRate := 2.0
	sources := &VideoRelayBillingSources{
		User:    User{ID: 7},
		Key:     APIKey{ID: 11, UserID: 7, Quota: 9, RateLimit5h: 8},
		Account: Account{ID: 13, Type: AccountTypeAPIKey, RateMultiplier: &accountRate, Extra: map[string]any{"quota_limit": 30.0}},
	}
	svc := NewVideoRelayService(nil, &OpenAIGatewayService{}, &APIKeyService{})
	task := &VideoRelayTask{UserID: 7, APIKeyID: 11, AccountID: 13, HoldAmount: 5, TotalCost: 3}
	params := svc.videoRelayBillingParams(task, sources, VideoRelaySettlementAmounts{TotalCost: 2, ActualCost: 2.5})
	require.Same(t, &sources.User, params.User)
	require.Same(t, &sources.Key, params.APIKey)
	require.Same(t, &sources.Account, params.Account)
	require.Equal(t, 2.5, params.Cost.ActualCost)
	require.Equal(t, 2.0, params.Cost.TotalCost)
	require.Equal(t, accountRate, params.AccountRateMultiplier)
	command := buildUsageBillingCommand(task.UsageRequestID(), nil, params)
	require.Equal(t, 2.5, command.APIKeyQuotaCost)
	require.Equal(t, 2.5, command.APIKeyRateLimitCost)
	require.Equal(t, 4.0, command.AccountQuotaCost)
}

func TestVideoRelayReferenceQuote(t *testing.T) {
	p := 0.5
	rules := []VideoRelayPriceRule{{Resolution: "720p", MinSeconds: 4, MaxSeconds: 8, Unit: VideoRelayPricePerSecond, Price: &p}}
	q := videoRelayReservationQuote(6, true, rules, 6, "720p", 1.5)
	require.Equal(t, "4.50000000", *q.BaseAmount)
	require.Equal(t, "1.50000000", *q.ReferenceMaxAmount)
	require.Nil(t, videoRelayReservationQuote(4, true, rules, 6, "720p", 1.5).BaseAmount)
	require.Nil(t, videoRelayReservationQuote(6, true, rules, 6, "480p", 1.5).BaseAmount)
}
