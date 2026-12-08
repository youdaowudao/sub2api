//go:build unit

package service

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Signal only after the real in-memory settings repository has saved delivery.
// Receiving SMTP DATA alone is too early to exercise the old daily dedup key.
type batch5DeliverySettings struct {
	*notificationEmailMemorySettingRepo
	delivered chan string
}

func (s *batch5DeliverySettings) Set(ctx context.Context, key, value string) error {
	if err := s.notificationEmailMemorySettingRepo.Set(ctx, key, value); err != nil {
		return err
	}
	if strings.HasPrefix(key, notificationEmailDeliveryKeyPrefix) {
		s.delivered <- key
	}
	return nil
}

type batch5BalanceBillingRepo struct {
	UsageBillingRepository
	balance float64
	seen    map[string]bool
	cmds    []*UsageBillingCommand
}

func (r *batch5BalanceBillingRepo) Apply(_ context.Context, cmd *UsageBillingCommand) (*UsageBillingApplyResult, error) {
	r.cmds = append(r.cmds, cmd)
	key := strconv.FormatInt(cmd.APIKeyID, 10) + ":" + cmd.RequestID
	if r.seen[key] {
		return &UsageBillingApplyResult{Applied: false}, nil
	}
	r.seen[key] = true
	r.balance -= cmd.BalanceCost
	balance := r.balance
	return &UsageBillingApplyResult{Applied: true, NewBalance: &balance}, nil
}

func batch5BalanceFixture(t *testing.T) (*BalanceNotifyService, *batch5DeliverySettings, *notificationEmailTestSMTPServer, *batch5BalanceBillingRepo, *billingDeps) {
	t.Helper()
	ctx := context.Background()
	smtp := startNotificationEmailTestSMTPServer(t)
	settings := &batch5DeliverySettings{
		notificationEmailMemorySettingRepo: newNotificationEmailMemorySettingRepo(),
		delivered:                          make(chan string, 16),
	}
	require.NoError(t, settings.SetMultiple(ctx, smtp.settings()))
	require.NoError(t, settings.SetMultiple(ctx, map[string]string{
		SettingKeyBalanceLowNotifyEnabled:   "true",
		SettingKeyBalanceLowNotifyThreshold: "10",
	}))
	email := NewEmailService(settings, nil)
	notify := NewBalanceNotifyService(email, settings, nil)
	notify.SetNotificationEmailService(NewNotificationEmailService(settings, email))
	t.Cleanup(notify.Stop)
	repo := &batch5BalanceBillingRepo{balance: 12, seen: make(map[string]bool)}
	deps := &billingDeps{balanceNotifyService: notify, deferredService: &DeferredService{}}
	return notify, settings, smtp, repo, deps
}

func batch5BalanceParams(keyID int64, cost float64) *postUsageBillingParams {
	return &postUsageBillingParams{
		Cost: &CostBreakdown{ActualCost: cost, TotalCost: cost},
		// Deliberately stale: the committed NewBalance must determine crossing.
		User:    &User{ID: 7, Email: "balance@example.com", Balance: 0, BalanceNotifyEnabled: true},
		APIKey:  &APIKey{ID: keyID},
		Account: &Account{ID: 9, Type: AccountTypeAPIKey},
	}
}

func batch5WaitDelivery(t *testing.T, settings *batch5DeliverySettings) string {
	t.Helper()
	select {
	case key := <-settings.delivered:
		return key
	case <-time.After(5 * time.Second):
		t.Fatal("balance notification did not finish saving its delivery record")
		return ""
	}
}

func TestBalanceNotifyNewDeductionCrossingSameDay(t *testing.T) {
	for _, second := range []struct {
		name, request string
		keyID         int64
	}{
		{name: "new_request", request: "second-request", keyID: 13},
		{name: "same_request_different_key", request: "first-request", keyID: 14},
	} {
		t.Run(second.name, func(t *testing.T) {
			notify, settings, smtp, repo, deps := batch5BalanceFixture(t)
			applied, err := applyUsageBilling(context.Background(), " first-request ", nil, batch5BalanceParams(13, 4), deps, repo)
			require.NoError(t, err)
			require.True(t, applied)
			firstKey := batch5WaitDelivery(t, settings)
			require.Equal(t, "first-request", repo.cmds[0].RequestID)
			require.InDelta(t, 8, repo.balance, 1e-9)

			// A recharge restores the threshold before a different committed debit.
			repo.balance = 12
			applied, err = applyUsageBilling(context.Background(), " "+second.request+" ", nil, batch5BalanceParams(second.keyID, 4), deps, repo)
			require.NoError(t, err)
			require.True(t, applied)
			applied, err = applyUsageBilling(context.Background(), second.request, nil, batch5BalanceParams(second.keyID, 4), deps, repo)
			require.NoError(t, err)
			require.False(t, applied, "replaying the committed debit must not notify or charge again")
			notify.usageNotifications.pool.StopAndWait()
			require.Equal(t, int64(2), smtp.messageCount(), "a new threshold crossing on the same UTC day must alert again")
			require.InDelta(t, 8, repo.balance, 1e-9)
			select {
			case secondKey := <-settings.delivered:
				require.NotEqual(t, firstKey, secondKey)
			default:
				t.Fatal("second notification was not persisted")
			}
			require.Empty(t, settings.delivered, "the duplicate debit must not save another delivery")
		})
	}
}

func TestBatch5BalanceNotificationPreservesNonCrossingAndDisabledPaths(t *testing.T) {
	for _, scenario := range []string{"below", "equal", "user_disabled", "global_disabled", "subscription", "simple_only"} {
		t.Run(scenario, func(t *testing.T) {
			notify, settings, smtp, repo, deps := batch5BalanceFixture(t)
			params := batch5BalanceParams(13, 4)
			switch scenario {
			case "below":
				repo.balance = 9
			case "equal":
				repo.balance = 14
			case "user_disabled":
				params.User.BalanceNotifyEnabled = false
			case "global_disabled":
				require.NoError(t, settings.Set(context.Background(), SettingKeyBalanceLowNotifyEnabled, "false"))
			case "subscription":
				params.IsSubscriptionBill = true
			case "simple_only":
				params.SimpleModeKeyRateLimitOnly = true
			}
			applied, err := applyUsageBilling(context.Background(), scenario, nil, params, deps, repo)
			require.NoError(t, err)
			require.True(t, applied)
			notify.usageNotifications.pool.StopAndWait()
			require.Zero(t, smtp.messageCount())
			require.Empty(t, settings.delivered)
		})
	}
}

func TestBatch5UnkeyedBalanceNotificationRetainsDailyDedup(t *testing.T) {
	notify, settings, smtp, _, _ := batch5BalanceFixture(t)
	user := batch5BalanceParams(13, 4).User
	notify.CheckBalanceAfterDeduction(context.Background(), user, 12, 4)
	batch5WaitDelivery(t, settings)
	notify.CheckBalanceAfterDeduction(context.Background(), user, 12, 4)
	require.Equal(t, int64(1), smtp.messageCount())
	require.Empty(t, settings.delivered)
}
