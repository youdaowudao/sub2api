//go:build unit && !red_old

package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func paymentAmountToleranceForCurrency(currency string) float64 {
	return paymentAmountToleranceDecimalForCurrency(currency).InexactFloat64()
}

func TestPaymentAmountDiffExceedsTolerance_IEEE754OneCentBoundaries(t *testing.T) {
	t.Parallel()

	// 20.01 - 20.00 in IEEE-754 float64 is 0.010000000000001563 (> 0.01),
	// which previously rejected exact 1-cent floating fee offsets (#9521).
	for _, tc := range []struct {
		name     string
		actual   float64
		expected float64
		currency string
		exceeds  bool
	}{
		{name: "exact match", actual: 20.00, expected: 20.00, currency: "CNY", exceeds: false},
		{name: "20.01 vs 20.00 exact 1-cent upper boundary", actual: 20.01, expected: 20.00, currency: "CNY", exceeds: false},
		{name: "19.99 vs 20.00 exact 1-cent lower boundary", actual: 19.99, expected: 20.00, currency: "CNY", exceeds: false},
		{name: "100.01 vs 100.00 exact 1-cent upper boundary", actual: 100.01, expected: 100.00, currency: "USD", exceeds: false},
		{name: "20.02 vs 20.00 exceeds 1-cent tolerance", actual: 20.02, expected: 20.00, currency: "CNY", exceeds: true},
		{name: "19.98 vs 20.00 exceeds 1-cent tolerance", actual: 19.98, expected: 20.00, currency: "CNY", exceeds: true},
		{name: "KWD 0.0005 exact boundary", actual: 10.0005, expected: 10.000, currency: "KWD", exceeds: false},
		{name: "KWD 0.001 exceeds 3-decimal tolerance", actual: 10.001, expected: 10.000, currency: "KWD", exceeds: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.exceeds, paymentAmountDiffExceedsTolerance(tc.actual, tc.expected, tc.currency))
		})
	}

	assert.False(t, paymentAmountExceedsByMoreThanTolerance(20.01, 20.00, "CNY"))
	assert.True(t, paymentAmountExceedsByMoreThanTolerance(20.02, 20.00, "CNY"))
	assert.Equal(t, 20.40, calculateGatewayRefundAmount(20.00, 20.40, 20.01, "CNY"))
}
