//go:build unit

package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

type batch5PaymentProvider struct {
	paymentOrderLifecycleQueryProvider
	failure error
}

func (p *batch5PaymentProvider) QueryOrder(ctx context.Context, tradeNo string) (*payment.QueryOrderResponse, error) {
	if p.failure != nil {
		p.queryCalls++
		return nil, p.failure
	}
	return p.paymentOrderLifecycleQueryProvider.QueryOrder(ctx, tradeNo)
}

func batch5PaymentFixture(t *testing.T, status string, expiresAt time.Time) (*PaymentService, *dbent.PaymentOrder, *batch5PaymentProvider, *float64) {
	t.Helper()
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, status, expiresAt)
	order, err := client.PaymentOrder.UpdateOneID(order.ID).
		SetOrderType(payment.OrderTypeBalance).
		ClearPlanID().ClearSubscriptionGroupID().ClearSubscriptionDays().ClearPaidAt().
		// A changed upstream trade number would refresh UpdatedAt during
		// reconciliation and accidentally satisfy the old five-minute guard.
		SetPaymentTradeNo("batch5-paid").
		SetExpiresAt(expiresAt).SetUpdatedAt(expiresAt).Save(ctx)
	require.NoError(t, err)
	credited := new(float64)
	userRepo := &mockUserRepo{getByIDUser: &User{ID: order.UserID, Balance: 0}}
	userRepo.updateBalanceFn = func(_ context.Context, id int64, amount float64) error {
		require.Equal(t, order.UserID, id)
		*credited += amount
		return nil
	}
	provider := &batch5PaymentProvider{paymentOrderLifecycleQueryProvider: paymentOrderLifecycleQueryProvider{
		resp: &payment.QueryOrderResponse{TradeNo: "batch5-paid", Status: payment.ProviderStatusPaid, Amount: order.PayAmount},
	}}
	registry := payment.NewRegistry()
	registry.Register(provider)
	svc := &PaymentService{
		entClient: client, registry: registry, providersLoaded: true, userRepo: userRepo,
		redeemService: NewRedeemService(&paymentFulfillmentRedeemRepo{}, userRepo, nil, &paymentFulfillmentRedeemCacheStub{}, nil, client, nil, nil),
		resumeService: NewPaymentResumeService([]byte("0123456789abcdef0123456789abcdef")),
	}
	return svc, order, provider, credited
}

func batch5PaymentAuditCount(t *testing.T, svc *PaymentService, orderID int64, action string) int {
	t.Helper()
	count, err := svc.entClient.PaymentAuditLog.Query().Where(
		paymentauditlog.OrderIDEQ(strconv.FormatInt(orderID, 10)), paymentauditlog.ActionEQ(action),
	).Count(context.Background())
	require.NoError(t, err)
	return count
}

func TestBatch5LatePaymentEntryPointsCreditOnce(t *testing.T) {
	for _, entry := range []string{"notification", "user_verify", "signed_resolve"} {
		t.Run(entry, func(t *testing.T) {
			ctx := context.Background()
			svc, order, provider, credited := batch5PaymentFixture(t, OrderStatusExpired, time.Now().Add(-24*time.Hour))
			token, err := svc.resumeService.CreateToken(ResumeTokenClaims{
				OrderID: order.ID, UserID: order.UserID, PaymentType: order.PaymentType,
				CanonicalReturnURL: "https://app.example.com/payment/result",
			})
			require.NoError(t, err)
			for range 2 {
				switch entry {
				case "notification":
					err = svc.HandlePaymentNotification(ctx, &payment.PaymentNotification{
						OrderID: order.OutTradeNo, TradeNo: "batch5-paid", Amount: order.PayAmount, Status: payment.NotificationStatusSuccess,
					}, payment.TypeAlipay)
				case "user_verify":
					_, err = svc.VerifyOrderByOutTradeNo(ctx, order.OutTradeNo, order.UserID)
				case "signed_resolve":
					_, err = svc.GetPublicOrderByResumeToken(ctx, token)
				}
				require.NoError(t, err)
			}
			require.InDelta(t, order.Amount, *credited, 1e-9, "late payment and replay must credit exactly once")
			got, err := svc.entClient.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, OrderStatusCompleted, got.Status)
			require.Equal(t, "batch5-paid", got.PaymentTradeNo)
			require.Equal(t, 1, batch5PaymentAuditCount(t, svc, order.ID, "RECHARGE_SUCCESS"))
			if entry != "notification" {
				require.Equal(t, 1, provider.queryCalls, "completed replay must not query or fulfill again")
			}
		})
	}
}

func TestBatch5ExpiryQueryFailureThenPaid(t *testing.T) {
	ctx := context.Background()
	svc, order, provider, credited := batch5PaymentFixture(t, OrderStatusPending, time.Now().Add(-time.Minute))
	provider.failure = errors.New("synthetic upstream query failure")
	count, err := svc.ExpireTimedOutOrders(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
	got, err := svc.entClient.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusPending, got.Status)
	require.Zero(t, provider.cancelCalls)
	require.Zero(t, batch5PaymentAuditCount(t, svc, order.ID, "ORDER_EXPIRED"))
	require.Zero(t, *credited)

	provider.failure = nil
	count, err = svc.ExpireTimedOutOrders(ctx)
	require.NoError(t, err)
	require.Zero(t, count, "a paid order is fulfilled, not counted as expired")
	got, err = svc.entClient.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, got.Status)
	require.InDelta(t, order.Amount, *credited, 1e-9)
	require.Equal(t, 2, provider.queryCalls)
	require.Zero(t, provider.cancelCalls)
}

func TestBatch5LateSubscriptionNotificationDoesNotExtendTwice(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createPaymentFulfillmentSubscriptionOrder(t, ctx, client, OrderStatusExpired, time.Now().Add(-24*time.Hour))
	var err error
	order, err = client.PaymentOrder.UpdateOneID(order.ID).ClearPaidAt().SetExpiresAt(time.Now().Add(-24 * time.Hour)).SetUpdatedAt(time.Now().Add(-24 * time.Hour)).Save(ctx)
	require.NoError(t, err)
	subs := newSubscriptionUserSubRepoStub()
	groups := &subscriptionGroupRepoStub{group: &Group{ID: 7, Status: StatusActive, SubscriptionType: SubscriptionTypeSubscription}}
	svc := &PaymentService{entClient: client, groupRepo: groups, subscriptionSvc: NewSubscriptionService(groups, subs, nil, nil, nil)}
	notification := &payment.PaymentNotification{OrderID: order.OutTradeNo, TradeNo: "batch5-subscription", Amount: order.PayAmount, Status: payment.NotificationStatusSuccess}
	require.NoError(t, svc.HandlePaymentNotification(ctx, notification, payment.TypeAlipay))
	first, err := subs.GetByUserIDAndGroupID(ctx, order.UserID, *order.SubscriptionGroupID)
	require.NoError(t, err)
	expiresAt := first.ExpiresAt
	require.NoError(t, svc.HandlePaymentNotification(ctx, notification, payment.TypeAlipay))
	assertPaymentSubscriptionExpiry(t, subs, order, expiresAt)
	require.Equal(t, 1, subs.createCalls)
	require.Equal(t, 1, batch5PaymentAuditCount(t, svc, order.ID, "SUBSCRIPTION_ASSIGNED"))
}
