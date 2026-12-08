//go:build unit && !red_old

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyUsageBillingSetsBalanceNotifyDeductionKey(t *testing.T) {
	repo := &simpleModeUsageBillingRepoStub{}
	p := &postUsageBillingParams{
		Cost:                       &CostBreakdown{ActualCost: 3.25, TotalCost: 3.25},
		User:                       &User{ID: 7},
		APIKey:                     &APIKey{ID: 13, Quota: 100, RateLimit5h: 10},
		Account:                    &Account{ID: 9, Type: AccountTypeAPIKey},
		APIKeyService:              &apiKeyQuotaUpdaterStub{},
		SimpleModeKeyRateLimitOnly: true,
	}

	_, err := applyUsageBilling(context.Background(), "req-42", nil, p, &billingDeps{deferredService: &DeferredService{}}, repo)
	require.NoError(t, err)
	require.Equal(t, "13:req-42", p.DeductionKey)
}
