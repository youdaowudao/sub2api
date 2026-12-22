//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCalculateImageCost_8KGroupPrice(t *testing.T) {
	svc := &BillingService{}

	price8K := 0.42
	groupConfig := &ImagePriceConfig{Price8K: &price8K}
	cost := svc.CalculateImageCost("gemini-nano-banana-3", "8K", 2, groupConfig, 1.0)
	require.InDelta(t, 0.84, cost.TotalCost, 1e-6)
	free := 0.0
	groupConfig.Price8K = &free
	require.Zero(t, svc.CalculateImageCost("gemini-nano-banana-3", "8K", 2, groupConfig, 1).ActualCost)

}
