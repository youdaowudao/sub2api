//go:build unit && !red_old

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type enterpriseBillingFixture struct {
	BillingCache
	EnterpriseQuotaCache
	UserRepository
	UsageBillingRepository
	reads        int
	failure      error
	status       string
	charged      *UsageBillingCommand
	deductedFrom int64
	deducted     float64
	invalidated  int64
	reservedFor  int64
}

func (f *enterpriseBillingFixture) EnterpriseAdmission(context.Context, int64, int64) (*float64, string, error) {
	balance := 100.0
	return &balance, f.status, nil
}

func (f *enterpriseBillingFixture) ReserveEnterpriseQuota(context.Context, int64, string, time.Duration, bool) (bool, error) {
	return false, f.failure
}

func (f *enterpriseBillingFixture) EnterpriseQuota(context.Context, int64) (EnterpriseQuotaState, error) {
	f.reads++
	return EnterpriseQuotaState{}, nil
}

func (f *enterpriseBillingFixture) InvalidateEnterpriseQuota(_ context.Context, memberID int64) error {
	if f.failure != nil {
		return f.failure
	}
	f.invalidated = memberID
	f.status = EnterpriseQuotaExceeded
	return nil
}

func (f *enterpriseBillingFixture) DeductUserBalance(_ context.Context, userID int64, amount float64) error {
	f.deductedFrom = userID
	f.deducted += amount
	return nil
}

func (f *enterpriseBillingFixture) ReserveInflightBalance(_ context.Context, userID int64, _ string, _ float64, _ float64, _ time.Duration) (bool, float64, error) {
	f.reservedFor = userID
	return false, 1, nil
}

func (f *enterpriseBillingFixture) ReleaseInflightBalance(context.Context, int64, string) error {
	return nil
}

func (f *enterpriseBillingFixture) GetUserBalance(context.Context, int64) (float64, error) {
	return 1, nil
}

func (f *enterpriseBillingFixture) Apply(_ context.Context, cmd *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	if f.charged != nil {
		return &UsageBillingApplyResult{}, nil
	}
	f.charged = cmd
	remaining := 98.8
	return &UsageBillingApplyResult{Applied: true, NewBalance: &remaining, EnterpriseQuotaExhausted: true}, nil
}

func TestEnterpriseQuotaRedisWriteFailure(t *testing.T) {
	ctx := context.Background()
	fixture := &enterpriseBillingFixture{failure: errors.New("redis write failed")}
	cfg := &config.Config{}
	cfg.Billing.InflightReservation.Enabled = true
	billing := NewBillingCacheService(fixture, fixture, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	user := &User{ID: 9, EnterpriseID: 4}
	admit := func(keyID int64) error {
		return billing.CheckBillingEligibility(ctx, user, &APIKey{ID: keyID}, nil, nil, "")
	}
	for range 100 {
		require.ErrorIs(t, admit(1), ErrEnterpriseQuotaUnavailable)
	}
	require.Zero(t, fixture.reads)
	fixture.status = EnterpriseQuotaAllowed
	require.NoError(t, admit(1))
	params := &postUsageBillingParams{
		User: user, APIKey: &APIKey{ID: 1}, Account: &Account{ID: 5},
		Cost: &CostBreakdown{ActualCost: 1.2, TotalCost: 1.2},
	}
	deps := &billingDeps{billingCacheService: billing, deferredService: &DeferredService{}}
	applied, err := applyUsageBilling(ctx, "charge", nil, params, deps, fixture)
	require.NoError(t, err)
	require.True(t, applied)
	require.Equal(t, user.ID, fixture.charged.UserID)
	require.Equal(t, user.EnterpriseID, fixture.charged.BalancePayerID())
	require.Equal(t, 1.2, fixture.charged.BalanceCost)
	require.Equal(t, user.EnterpriseID, fixture.deductedFrom)
	applied, err = applyUsageBilling(ctx, "charge", nil, params, deps, fixture)
	require.NoError(t, err)
	require.False(t, applied)
	require.Equal(t, 1.2, fixture.deducted)
	require.ErrorIs(t, admit(2), ErrEnterpriseQuotaUnavailable)
	require.Zero(t, fixture.reads)
	require.NoError(t, billing.CheckBillingEligibility(ctx, &User{ID: 12}, nil, nil, nil, ""))

	t.Run("personal_circuit_recovers", func(t *testing.T) {
		billing.circuitBreaker = newBillingCircuitBreaker(config.CircuitBreakerConfig{
			Enabled: true, FailureThreshold: 1, HalfOpenRequests: 3, ResetTimeoutSeconds: 1,
		})
		billing.circuitBreaker.OnFailure(fixture.failure)
		billing.circuitBreaker.openedAt = time.Now().Add(-2 * time.Second)
		user = &User{ID: 11, EnterpriseID: 4}
		fixture.status = EnterpriseQuotaAllowed
		require.NoError(t, admit(1))
		fixture.status = EnterpriseQuotaExceeded
		require.ErrorIs(t, admit(2), ErrEnterpriseQuotaExceeded)
		fixture.status = ""
		require.ErrorIs(t, admit(3), ErrEnterpriseQuotaUnavailable)
		require.NoError(t, billing.CheckBillingEligibility(ctx, &User{ID: 12}, nil, nil, nil, ""))
		require.Equal(t, billingCircuitClosed, billing.circuitBreaker.state)
	})

	t.Run("fixed_charge_uses_company_message", func(t *testing.T) {
		_, err := billing.ReserveFixedCharge(ctx, user, nil, nil, nil, 2)
		require.ErrorIs(t, err, ErrEnterpriseBalanceInsufficient)
		_, err = billing.ReserveFixedCharge(ctx, &User{ID: 12}, nil, nil, nil, 2)
		require.ErrorIs(t, err, ErrInsufficientBalance)
		_, err = billing.ReserveInflight(ctx, user, nil, nil, 0.5)
		require.ErrorIs(t, err, ErrEnterpriseBalanceInsufficient)
		require.Equal(t, user.EnterpriseID, fixture.reservedFor)
	})

	t.Run("second_instance_observes_invalidation", func(t *testing.T) {
		shared := &enterpriseBillingFixture{status: EnterpriseQuotaAllowed}
		first := NewBillingCacheService(shared, shared, nil, nil, nil, nil, cfg, nil)
		second := NewBillingCacheService(shared, shared, nil, nil, nil, nil, cfg, nil)
		t.Cleanup(first.Stop)
		t.Cleanup(second.Stop)
		otherKey := &APIKey{ID: 2}
		require.NoError(t, second.CheckBillingEligibility(ctx, params.User, otherKey, nil, nil, ""))
		applied, err := applyUsageBilling(ctx, "second-instance", nil, params, &billingDeps{billingCacheService: first, deferredService: &DeferredService{}}, shared)
		require.NoError(t, err)
		require.True(t, applied)
		require.Equal(t, params.User.ID, shared.invalidated)
		require.Equal(t, params.User.EnterpriseID, shared.deductedFrom)
		require.ErrorIs(t, second.CheckBillingEligibility(ctx, params.User, otherKey, nil, nil, ""), ErrEnterpriseQuotaExceeded)
	})
}
