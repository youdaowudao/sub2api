//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageTokenRateKeepsTextOnlyBillsAndIndependentZeroes(t *testing.T) {
	key := &APIKey{Group: &Group{ImageRateIndependent: true, ImageRateMultiplier: 1.5}}
	textOnly := &CostBreakdown{BillingMode: string(BillingModeToken), InputCost: 10, TotalCost: 10, ActualCost: 4}
	applyIndependentImageTokenRate(key, textOnly, 0.4, 1.5)
	require.Equal(t, 4.0, textOnly.ActualCost)
	require.Equal(t, 0.4, imageUsageRateMultiplier(key, textOnly, 0.4, 1.5))

	mixed := &CostBreakdown{
		BillingMode: string(BillingModeToken), InputCost: 2, CacheCreationCost: 3, CacheReadCost: 4,
		ImageInputCost: 1, ImageOutputCost: 3, TotalCost: 13,
	}
	applyIndependentImageTokenRate(key, mixed, 0, 1.5)
	require.Equal(t, 6.0, mixed.ActualCost)
	require.Equal(t, 13.0, mixed.TotalCost)
}
