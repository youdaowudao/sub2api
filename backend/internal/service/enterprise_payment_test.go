//go:build unit && !red_old

package service

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	"github.com/stretchr/testify/require"
)

func TestEnterpriseBankPaymentRestrictions(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	svc := &PaymentService{entClient: client}
	_, err := svc.validateOrderInput(ctx, CreateOrderRequest{PaymentType: enterpriseBankType, OrderType: payment.OrderTypeBalance, Amount: 100}, &PaymentConfig{})
	require.Error(t, err)
	owner, err := client.User.Create().SetEmail("bank@example.test").SetPasswordHash("fixture").Save(ctx)
	require.NoError(t, err)
	actor := EnterpriseIdentity{UserID: owner.ID, CompanyID: owner.ID, Role: EnterpriseOwner}
	now := time.Now()
	order, err := client.PaymentOrder.Create().SetUserID(owner.ID).SetUserEmail(owner.Email).SetUserName("bank").
		SetPaymentType(enterpriseBankType).SetPaymentTradeNo("").SetOrderType(payment.OrderTypeBalance).SetPaidAt(now).SetExpiresAt(now).
		SetOutTradeNo("BANK-case").SetRechargeCode("PAY-bank").SetAmount(10000).SetPayAmount(12500).
		SetStatus(OrderStatusCompleted).SetClientIP("").SetSrcHost("").Save(ctx)
	require.NoError(t, err)
	_, err = svc.VerifyOrderPublic(ctx, order.OutTradeNo)
	require.Error(t, err)
	_, _, err = svc.PrepareRefund(ctx, order.ID, 100, "", false, false)
	require.Error(t, err)
	tx, err := client.Tx(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, svc.checkDailyLimit(ctx, tx, actor, 60, 100))
}

func TestEnterprisePaymentOrderOwnership(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	owner, err := client.User.Create().SetEmail("owner@example.com").SetPasswordHash("fixture").Save(ctx)
	require.NoError(t, err)
	person := func(email, role string) EnterpriseIdentity {
		member, err := client.User.Create().SetEmail(email).SetPasswordHash("fixture").SetEnterpriseID(owner.ID).SetEnterpriseRole(role).Save(ctx)
		require.NoError(t, err)
		return EnterpriseIdentity{UserID: member.ID, CompanyID: owner.ID, Role: role}
	}
	staff := person("employee@example.com", EnterpriseMember)
	admin := person("admin@example.com", EnterpriseAdmin)
	self := EnterpriseIdentity{UserID: owner.ID, CompanyID: owner.ID, Role: EnterpriseOwner}
	svc := &PaymentService{entClient: client}
	create := func(actor EnterpriseIdentity) (int64, string, error) {
		req := CreateOrderRequest{UserID: owner.ID, Actor: actor, PaymentType: payment.TypeAlipay, OrderType: payment.OrderTypeBalance}
		order, err := svc.createOrderInTx(ctx, req, &User{ID: owner.ID, Email: owner.Email}, nil, &PaymentConfig{MaxPendingOrders: 1}, 20, 20, 0, 20, 0, nil)
		if err != nil {
			return 0, "", err
		}
		require.Equal(t, owner.ID, order.UserID)
		require.NotEmpty(t, order.RechargeCode)
		return order.ID, order.OutTradeNo, nil
	}
	id, number, err := create(staff)
	require.NoError(t, err)
	_, _, err = create(staff)
	require.Error(t, err)
	_, _, err = create(admin)
	require.NoError(t, err)
	_, _, err = create(self)
	require.NoError(t, err)
	orders, total, err := svc.GetActorOrders(ctx, staff, OrderListParams{})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, id, orders[0].ID)
	_, err = svc.GetActorOrder(ctx, id, admin)
	require.Error(t, err)
	_, err = svc.VerifyActorOrder(ctx, number, admin)
	require.Error(t, err)
	_, err = svc.CancelActorOrder(ctx, id, admin)
	require.Error(t, err)
	original, err := svc.GetActorOrder(ctx, id, self)
	require.NoError(t, err)
	require.Equal(t, OrderStatusPending, original.Status)
	require.Equal(t, "employee@example.com", PaymentOperatorEmail(original))
	_, total, err = svc.GetActorOrders(ctx, self, OrderListParams{})
	require.NoError(t, err)
	require.Equal(t, 3, total)
}

func TestEnterpriseAlertCrossesOnlyOnRealCharges(t *testing.T) {
	require.True(t, NewEnterpriseChargeAlert(1, 89, 10, 6, 100, "fixed", 0).Company)
	require.False(t, NewEnterpriseChargeAlert(1, 96, 0, 3, 100, "fixed", 0).Company)
	require.False(t, NewEnterpriseChargeAlert(1, 90, 10, 10, 100, "fixed", 0).Company)
	require.True(t, NewEnterpriseChargeAlert(1, 0.1, 0.2, 0.01, 0.31, "fixed", 0).Company)
	var settings *cachedGatewayForwardingSettings
	require.Equal(t, 10.0, settings.enterpriseThresholdOrDefault())
	settings = &cachedGatewayForwardingSettings{enterpriseThreshold: 25}
	require.Equal(t, 25.0, settings.enterpriseThresholdOrDefault())
}

func TestEnterpriseAlertFirstSettlementAfterStartup(t *testing.T) {
	previous, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	t.Cleanup(func() { gatewayForwardingCache.Store(previous) })
	gatewayForwardingCache.Store((*cachedGatewayForwardingSettings)(nil))
	repo := &forwardedIPMigrationRepoStub{values: map[string]string{SettingKeyBalanceLowNotifyThreshold: "100", settingKeyForwardedClientIPModeV2: "true"}}
	settings := NewSettingService(repo, &config.Config{})
	require.NoError(t, settings.loadStartupSettings(context.Background(), true))
	alert := NewEnterpriseChargeAlert(1, 99, 0, 6, 0, "fixed", 0)
	require.True(t, alert.Company)
	require.Equal(t, 100.0, alert.Threshold)
	cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings)
	require.Zero(t, cached.expiresAt)
}

func TestEnterpriseVideoAlertKey(t *testing.T) {
	svc := &VideoRelayService{}
	sources := &VideoRelayBillingSources{}
	sources.User.EnterpriseID = 17
	key := func(id string) string {
		task := &VideoRelayTask{TaskID: id, APIKeyID: 7}
		return svc.videoRelayBillingParams(task, sources, VideoRelaySettlementAmounts{ActualCost: 1}).DeductionKey
	}
	require.NotEmpty(t, key("one"))
	require.NotEqual(t, key("one"), key("two"))
	first := key("one")
	require.Equal(t, first, key("one"))
	sources.User.EnterpriseID = 0
	require.Empty(t, key("one"))
}

func TestEnterpriseAlertMailScopesAndDedup(t *testing.T) {
	alert := NewEnterpriseChargeAlert(1, 89, 10, 6, 100, "fixed", 0)
	limit := 8.0
	alert.Members = []EnterpriseMemberAlert{{ID: 2, Threshold: 3, DailyLimit: &limit, DailyUsed: 6}, {ID: 3, Threshold: 3, TotalLimit: &limit, TotalUsed: 6}}
	recipients := []EnterpriseAlertRecipient{
		{ID: 1, Role: EnterpriseOwner, Email: "owner@example.com", Extra: []NotifyEmailEntry{{Email: "ADMIN@example.com", Verified: true}}},
		{ID: 2, Role: EnterpriseAdmin, Email: "admin@example.com"},
		{ID: 3, Role: EnterpriseMember, Email: "member@example.com"},
	}
	messages := alert.mail(recipients, "charge-1")
	require.Len(t, messages, 3)
	require.Equal(t, NotificationEmailEventEnterpriseBalance, messages[0].Event)
	require.Equal(t, NotificationEmailEventEnterpriseQuota, messages[1].Event)
	require.Equal(t, NotificationEmailEventEnterpriseQuota, messages[2].Event)
	require.Equal(t, "member@example.com", messages[2].RecipientEmail)
	require.NotContains(t, messages[2].Variables, "current_balance")
	require.Equal(t, "2", messages[2].Variables["total_remaining"])
	require.NotEqual(t, messages[0].ReminderKey, alert.mail(recipients, "charge-2")[0].ReminderKey)
	require.Equal(t, messages[0].ReminderKey, alert.mail(recipients, "charge-1")[0].ReminderKey)
}

type closedEnterprisePayer struct{ UserRepository }

func (closedEnterprisePayer) GetByID(context.Context, int64) (*User, error) {
	return nil, ErrUserNotFound
}

func (closedEnterprisePayer) GetByIDIncludeDeleted(_ context.Context, id int64) (*User, error) {
	now := time.Now()
	return &User{ID: id, DeletedAt: &now}, nil
}

func TestEnterpriseTransferUncreditedRefund(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	svc := &PaymentService{entClient: client, userRepo: closedEnterprisePayer{}}
	order := createCompletedRefundableOrderForTest(t, ctx, client, "uncredited")
	order, err := client.PaymentOrder.UpdateOneID(order.ID).SetStatus(OrderStatusFailed).SetFailedAt(time.Now()).Save(ctx)
	require.NoError(t, err)
	_, err = client.RedeemCode.Create().SetCode(order.RechargeCode).SetValue(order.Amount).SetType(RedeemTypeBalance).SetStatus(StatusUsed).SetUsedBy(order.UserID).Save(ctx)
	require.NoError(t, err)
	_, _, err = svc.PrepareRefund(ctx, order.ID, order.Amount, "test", false, true)
	require.Error(t, err)
	plan, _, err := svc.PrepareRefund(ctx, order.ID, order.Amount, "test", false, false)
	require.NoError(t, err)
	require.Error(t, svc.claimUncreditedRefund(ctx, plan))
	latest, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusFailed, latest.Status)
	_, err = client.ExecContext(ctx, "UPDATE redeem_codes SET status=$1,used_by=NULL WHERE code=$2", StatusUnused, order.RechargeCode)
	require.NoError(t, err)
	require.NoError(t, svc.claimUncreditedRefund(ctx, plan))
	require.Error(t, svc.claimUncreditedRefund(ctx, plan))
	code, err := client.RedeemCode.Query().Only(ctx)
	require.NoError(t, err)
	require.Equal(t, StatusDisabled, code.Status)
	svc.restoreStatus(ctx, plan)
	latest, err = client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusFailed, latest.Status)
	_, err = (&RedeemService{}).RedeemForActor(ctx, EnterpriseIdentity{UserID: 1}, "PAY-123-100")
	require.Error(t, err)
}

func TestEnterpriseTransferCheckPaymentRejectsUnverifiedReceipt(t *testing.T) {
	ctx := context.Background()
	client := newPaymentOrderLifecycleTestClient(t)
	user, err := client.User.Create().SetEmail("closed@example.test").SetPasswordHash("fixture").Save(ctx)
	require.NoError(t, err)
	order, err := client.PaymentOrder.Create().SetUserID(user.ID).SetUserEmail(user.Email).SetUserName("closed").
		SetAmount(50).SetPayAmount(50).SetFeeRate(0).SetRechargeCode("PAY-closed").SetOutTradeNo("sub2_closed").
		SetPaymentType(payment.TypeAlipay).SetPaymentTradeNo("").SetOrderType(payment.OrderTypeBalance).
		SetStatus(OrderStatusExpired).SetExpiresAt(time.Now().Add(-time.Hour)).SetClientIP("127.0.0.1").SetSrcHost("example.test").Save(ctx)
	require.NoError(t, err)
	registry := payment.NewRegistry()
	provider := &paymentOrderLifecycleQueryProvider{resp: &payment.QueryOrderResponse{
		TradeNo: "upstream-ref", Status: payment.ProviderStatusPaid, Amount: 49,
	}}
	registry.Register(provider)
	svc := &PaymentService{entClient: client, registry: registry, providersLoaded: true, userRepo: closedEnterprisePayer{}}
	checkRejected := func() {
		t.Helper()
		require.Error(t, svc.RetryFulfillment(ctx, order.ID))
		latest, err := client.PaymentOrder.Get(ctx, order.ID)
		require.NoError(t, err)
		require.Nil(t, latest.PaidAt)
		require.Empty(t, latest.PaymentTradeNo)
		require.Equal(t, OrderStatusExpired, latest.Status)
	}
	checkRejected()
	require.Equal(t, 1, provider.queryCalls)
	// EasyPay and WeChat may echo the merchant order number when their
	// lookup has no upstream transaction number.
	provider.resp.Amount = order.PayAmount
	provider.resp.TradeNo = order.OutTradeNo
	checkRejected()
	require.Equal(t, 2, provider.queryCalls)

	// With the original gateway number available, a verified receipt
	// reaches the old order but fulfillment cannot credit the closed wallet.
	const original = "gateway-payment-id"
	_, err = client.PaymentOrder.UpdateOneID(order.ID).SetPaymentTradeNo(original).Save(ctx)
	require.NoError(t, err)
	codes := &paymentOrderLifecycleRedeemRepo{codesByCode: map[string]*RedeemCode{
		order.RechargeCode: {ID: 1, Code: order.RechargeCode, Type: RedeemTypeBalance, Value: order.Amount, Status: StatusUnused},
	}}
	svc.redeemService = NewRedeemService(codes, svc.userRepo, nil, nil, nil, client, nil, nil)
	require.NoError(t, svc.RetryFulfillment(ctx, order.ID))
	latest, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.NotNil(t, latest.PaidAt)
	require.Equal(t, original, latest.PaymentTradeNo)
	require.Equal(t, OrderStatusFailed, latest.Status)
	require.Empty(t, codes.useCalls)
}

func TestEnterpriseTransferFailedRefundRemainsUncredited(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "closed-refund",
		`{"refundID":"rf_test","deductionHeld":true,"uncredited":true,"refundAmount":100}`)
	svc := &PaymentService{entClient: client, userRepo: closedEnterprisePayer{}}
	plan := svc.refundFinalizePlan(order)
	detail, err := svc.latestRefundPendingDetail(ctx, order.ID)
	require.NoError(t, err)
	detail.applyTo(plan)
	_, err = svc.finalizeRefundFailed(ctx, plan, sql.ErrNoRows)
	require.NoError(t, err)
	latest, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusFailed, latest.Status)
	_, _, err = svc.PrepareRefund(ctx, order.ID, order.Amount, "retry", false, true)
	require.Error(t, err)
}
