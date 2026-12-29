//go:build unit

package service

import (
	"context"
	"errors"
	"math"
	"strconv"
	"testing"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentauditlog"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type pendingRefundProviderTestDouble struct {
	refundProviderTestDouble
	queryStatus string
	refundCalls int
	lastQuery   payment.RefundQueryRequest
	refundErr   error
}

func (p *pendingRefundProviderTestDouble) Refund(context.Context, payment.RefundRequest) (*payment.RefundResponse, error) {
	p.refundCalls++
	if p.refundErr != nil {
		return nil, p.refundErr
	}
	return &payment.RefundResponse{RefundID: "rf_hold_" + strconv.Itoa(p.refundCalls), Status: payment.ProviderStatusPending}, nil
}

func (p *pendingRefundProviderTestDouble) QueryRefund(_ context.Context, req payment.RefundQueryRequest) (*payment.RefundResponse, error) {
	p.lastQuery = req
	return &payment.RefundResponse{RefundID: req.RefundID, Status: p.queryStatus}, nil
}

// refundHoldWallet 模拟退款前可用余额和实际扣减。
type refundHoldWallet struct {
	balance      float64
	deductCalls  int
	restoreCalls int
}

func (w *refundHoldWallet) repo(userID int64) *mockUserRepo {
	return &mockUserRepo{
		getByIDUser: &User{ID: userID, Balance: w.balance},
		deductAvailableBalanceFn: func(_ context.Context, _ int64, amount float64) (float64, error) {
			w.deductCalls++
			deducted := math.Min(amount, math.Max(w.balance, 0))
			w.balance -= deducted
			return deducted, nil
		},
		updateBalanceFn: func(_ context.Context, _ int64, amount float64) error {
			w.restoreCalls++
			w.balance += amount
			return nil
		},
	}
}

func TestRefundPendingKeepsBalanceDeductedUntilGatewaySettles(t *testing.T) {
	for _, tc := range []struct {
		name        string
		queryStatus string
		wantStatus  string
		wantBalance float64
		wantRestore int
	}{
		{name: "gateway succeeds", queryStatus: payment.ProviderStatusSuccess, wantStatus: OrderStatusRefunded, wantBalance: 0},
		{name: "gateway fails", queryStatus: payment.ProviderStatusFailed, wantStatus: OrderStatusRefundFailed, wantBalance: 100, wantRestore: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			order := createCompletedRefundableOrderForTest(t, ctx, client, "hold-flow")

			wallet := &refundHoldWallet{balance: 100}
			prov := &pendingRefundProviderTestDouble{queryStatus: tc.queryStatus}
			restore := replacePaymentProviderFactoryForTest(t, prov)
			defer restore()
			svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}

			plan, early, err := svc.PrepareRefund(ctx, order.ID, 0, "user asked", false, true)
			require.NoError(t, err)
			require.Nil(t, early)
			result, err := svc.ExecuteRefund(ctx, plan)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Contains(t, result.Warning, "pending confirmation")

			// pending 期间余额必须保持扣减，否则用户可先消费再等网关退款成功。
			require.Zero(t, wallet.balance)
			require.Zero(t, wallet.restoreCalls)
			reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, OrderStatusRefundPending, reloaded.Status)

			// pending 订单不能再次发起退款（会重复扣减并重复调用网关）。
			_, _, err = svc.PrepareRefund(ctx, order.ID, 0, "again", true, true)
			require.Equal(t, "REFUND_CONFIRMING", infraerrors.Reason(err))

			result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.queryStatus == payment.ProviderStatusSuccess, result.Success)
			if result.Success {
				require.Equal(t, 100.0, result.BalanceDeducted)
			}
			require.Equal(t, 1, wallet.deductCalls, "held deduction must not be applied twice")
			require.Equal(t, tc.wantRestore, wallet.restoreCalls)
			require.Equal(t, tc.wantBalance, wallet.balance)
			require.Equal(t, 1, prov.refundCalls)

			reloaded, err = client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantStatus, reloaded.Status)

			_, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.Equal(t, "INVALID_STATUS", infraerrors.Reason(err))
			require.Equal(t, tc.wantRestore, wallet.restoreCalls)
		})
	}
}

func TestRefundPreflightTimeoutRestoresBalance(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "preflight-timeout")
	wallet := &refundHoldWallet{balance: 100}
	prov := &pendingRefundProviderTestDouble{refundErr: context.DeadlineExceeded}
	defer replacePaymentProviderFactoryForTest(t, prov)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}
	plan, _, err := svc.PrepareRefund(ctx, order.ID, 20, "refund", false, true)
	require.NoError(t, err)
	result, err := svc.ExecuteRefund(ctx, plan)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Equal(t, 100.0, wallet.balance)
	require.Equal(t, 1, wallet.restoreCalls)
	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, reloaded.Status)
}

func TestRefundStopsWhenBalanceDropsBeforeDeduction(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "concurrent-spend")
	wallet := &refundHoldWallet{balance: 100}
	repo := wallet.repo(order.UserID)
	prov := &pendingRefundProviderTestDouble{}
	defer replacePaymentProviderFactoryForTest(t, prov)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: repo}
	plan, early, err := svc.PrepareRefund(ctx, order.ID, 100, "refund", false, true)
	require.NoError(t, err)
	require.Nil(t, early)
	wallet.balance = 25
	repo.getByIDUser.Balance = 25
	result, err := svc.ExecuteRefund(ctx, plan)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.True(t, result.RequireForce)
	require.Zero(t, prov.refundCalls)
	require.Equal(t, 25.0, wallet.balance)
	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, reloaded.Status)
}

func TestRefundRetryAfterPendingFailure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     string
		wantOrder  string
		wantMoney  float64
		wantReturn int
	}{
		{"success", payment.ProviderStatusSuccess, OrderStatusPartiallyRefunded, 90, 1},
		{"failure", payment.ProviderStatusFailed, OrderStatusRefundFailed, 100, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			client := newPaymentConfigServiceTestClient(t)
			ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
			order := createCompletedRefundableOrderForTest(t, ctx, client, "pending-retry")
			wallet := &refundHoldWallet{balance: 100}
			prov := &pendingRefundProviderTestDouble{queryStatus: payment.ProviderStatusFailed}
			defer replacePaymentProviderFactoryForTest(t, prov)()
			svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}

			start := func(amount float64) {
				t.Helper()
				plan, early, err := svc.PrepareRefund(ctx, order.ID, amount, "refund", false, true)
				require.NoError(t, err)
				require.Nil(t, early)
				result, err := svc.ExecuteRefund(ctx, plan)
				require.NoError(t, err)
				require.Contains(t, result.Warning, "pending confirmation")
			}
			start(20)
			first, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, OrderStatusRefundPending, first.Status)
			require.Equal(t, 80.0, wallet.balance)
			oldPlan := svc.refundFinalizePlan(first)
			detail, err := svc.latestRefundPendingDetail(ctx, order.ID)
			require.NoError(t, err)
			detail.applyTo(oldPlan)

			result, err := svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.False(t, result.Success)
			require.Equal(t, "rf_hold_1", prov.lastQuery.RefundID)
			require.Equal(t, 100.0, wallet.balance)
			require.Equal(t, 1, wallet.restoreCalls)

			start(10)
			second, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, OrderStatusRefundPending, second.Status)
			require.Equal(t, 90.0, wallet.balance)
			_, _, err = svc.PrepareRefund(ctx, order.ID, 10, "duplicate", true, true)
			require.Equal(t, "REFUND_CONFIRMING", infraerrors.Reason(err))
			require.Contains(t, err.Error(), "请查询退款状态")
			// 第一轮迟到的查询结果不能认领第二轮的待确认订单。
			_, err = svc.finalizePendingRefundSuccess(ctx, oldPlan)
			require.Equal(t, "CONFLICT", infraerrors.Reason(err))
			_, err = svc.finalizeRefundFailed(ctx, oldPlan, context.DeadlineExceeded)
			require.Equal(t, "CONFLICT", infraerrors.Reason(err))
			require.Equal(t, 90.0, wallet.balance)

			prov.queryStatus = tc.status
			result, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, "rf_hold_2", prov.lastQuery.RefundID)
			require.Equal(t, tc.status == payment.ProviderStatusSuccess, result.Success)
			if result.Success {
				require.Equal(t, 10.0, result.BalanceDeducted)
			}
			final, err := client.PaymentOrder.Get(ctx, order.ID)
			require.NoError(t, err)
			require.Equal(t, tc.wantOrder, final.Status)
			require.Equal(t, tc.wantMoney, wallet.balance)
			require.Equal(t, tc.wantReturn, wallet.restoreCalls)
			require.Equal(t, 2, wallet.deductCalls)
			require.Equal(t, 2, prov.refundCalls)
			require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_PENDING"))
			require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_FAILED"))
		})
	}
}

func TestRefundRetryRejectsStalePlan(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "stale-plan")
	wallet := &refundHoldWallet{balance: 100}
	prov := &pendingRefundProviderTestDouble{refundErr: errors.New("gateway failure")}
	defer replacePaymentProviderFactoryForTest(t, prov)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}
	first, _, err := svc.PrepareRefund(ctx, order.ID, 20, "first", false, true)
	require.NoError(t, err)
	stale, _, err := svc.PrepareRefund(ctx, order.ID, 20, "stale", false, true)
	require.NoError(t, err)
	result, err := svc.ExecuteRefund(ctx, first)
	require.NoError(t, err)
	require.False(t, result.Success)
	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, reloaded.Status)

	_, err = svc.ExecuteRefund(ctx, stale)
	require.Equal(t, "REFUND_ORDER_CHANGED", infraerrors.Reason(err))
	require.Equal(t, 1, prov.refundCalls)
	require.Equal(t, 1, wallet.deductCalls)
	require.Equal(t, 100.0, wallet.balance)
}

func TestRefundRetryAfterFailedRollback(t *testing.T) {
	t.Run("full debit", func(t *testing.T) { checkFailedRollbackRetry(t, 100, 20, 80) })
	t.Run("partial debit", func(t *testing.T) { checkFailedRollbackRetry(t, 25, 100, 0) })
}

func checkFailedRollbackRetry(t *testing.T, balance, requested, remaining float64) {
	t.Helper()
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	ensurePaymentAuditOrderActionUniqueIndex(t, ctx, client)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "failed-rollback")
	wallet := &refundHoldWallet{balance: balance}
	repo := wallet.repo(order.UserID)
	repo.updateBalanceFn = func(context.Context, int64, float64) error { return errors.New("rollback failed") }
	prov := &pendingRefundProviderTestDouble{refundErr: errors.New("gateway failure"), queryStatus: payment.ProviderStatusFailed}
	defer replacePaymentProviderFactoryForTest(t, prov)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: repo}
	retry := func() (*RefundResult, error) {
		t.Helper()
		plan, _, err := svc.PrepareRefund(ctx, order.ID, requested, "refund", true, true)
		require.NoError(t, err)
		return svc.ExecuteRefund(ctx, plan)
	}
	_, err := retry()
	require.Equal(t, "REFUND_FAILED", infraerrors.Reason(err))
	for _, tc := range []struct {
		amount float64
		deduct bool
	}{{10, true}, {25, true}, {requested, false}} {
		plan, _, err := svc.PrepareRefund(ctx, order.ID, tc.amount, "retry", true, tc.deduct)
		require.NoError(t, err)
		_, err = svc.ExecuteRefund(ctx, plan)
		require.Equal(t, "REFUND_DEDUCTION_MISMATCH", infraerrors.Reason(err))
		require.Equal(t, 1, prov.refundCalls)
		require.Equal(t, remaining, wallet.balance)
	}
	_, err = retry()
	require.NoError(t, err)
	prov.refundErr = nil
	_, err = retry()
	require.NoError(t, err)
	_, err = svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.NoError(t, err)
	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusRefundFailed, reloaded.Status)
	require.Equal(t, 1, wallet.deductCalls)
	require.Equal(t, remaining, wallet.balance)
	require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_ROLLBACK_FAILED"))
}

func TestRefundRetryStopsWhenDeductionCheckFails(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createCompletedRefundableOrderForTest(t, ctx, client, "check-failed")
	wallet := &refundHoldWallet{balance: 100}
	prov := &pendingRefundProviderTestDouble{}
	defer replacePaymentProviderFactoryForTest(t, prov)()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}
	plan, _, err := svc.PrepareRefund(ctx, order.ID, 20, "refund", false, true)
	require.NoError(t, err)
	_, err = client.ExecContext(ctx, "ALTER TABLE payment_audit_logs RENAME TO unavailable_audit_logs")
	require.NoError(t, err)
	_, err = svc.ExecuteRefund(ctx, plan)
	require.Equal(t, "REFUND_CHECK_FAILED", infraerrors.Reason(err))
	require.Zero(t, wallet.deductCalls)
	require.Zero(t, prov.refundCalls)
	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusCompleted, reloaded.Status)
}

func TestFinalizeRefundFailedRestoresHeldDeductionOnce(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "hold-failed-once",
		`{"refundID":"rf_test","deductionHeld":true,"deductionType":"balance","balanceDeducted":60}`)

	wallet := &refundHoldWallet{}
	svc := &PaymentService{entClient: client, userRepo: wallet.repo(order.UserID)}
	plan := svc.refundFinalizePlan(order)
	detail, err := svc.latestRefundPendingDetail(ctx, order.ID)
	require.NoError(t, err)
	detail.applyTo(plan)

	first, err := svc.finalizeRefundFailed(ctx, plan, context.DeadlineExceeded)
	require.NoError(t, err)
	require.False(t, first.Success)
	second, err := svc.finalizeRefundFailed(ctx, plan, context.DeadlineExceeded)
	require.Nil(t, second)
	require.Equal(t, "CONFLICT", infraerrors.Reason(err))

	require.Equal(t, 1, wallet.restoreCalls)
	require.Equal(t, 60.0, wallet.balance)
}

func TestQueryAndFinalizeRefundHeldDeductionWithoutBalanceDeduction(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	// 管理员选择不扣余额时，终态收敛也不能按旧逻辑补扣。
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "hold-no-deduct",
		`{"refundID":"rf_test","deductionHeld":true,"deductionType":"none","balanceDeducted":0}`)

	wallet := &refundHoldWallet{balance: 100}
	restore := replacePaymentProviderFactoryForTest(t, &pendingRefundProviderTestDouble{queryStatus: payment.ProviderStatusSuccess})
	defer restore()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}

	result, err := svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Zero(t, wallet.deductCalls)
	require.Equal(t, 100.0, wallet.balance)
}

type successRefundProviderTestDouble struct {
	refundProviderTestDouble
	refundCalls int
}

func (p *successRefundProviderTestDouble) Refund(context.Context, payment.RefundRequest) (*payment.RefundResponse, error) {
	p.refundCalls++
	return &payment.RefundResponse{RefundID: "rf_retry", Status: payment.ProviderStatusSuccess}, nil
}

func countRefundAuditsForTest(t *testing.T, ctx context.Context, client *dbent.Client, orderID int64, action string) int {
	t.Helper()
	n, err := client.PaymentAuditLog.Query().
		Where(paymentauditlog.OrderIDEQ(strconv.FormatInt(orderID, 10)), paymentauditlog.ActionEQ(action)).
		Count(ctx)
	require.NoError(t, err)
	return n
}

func TestFinalizeRefundFailedRecordsRollbackFailureWhenHeldDeductionCannotBeReturned(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "hold-return-fails",
		`{"refundID":"rf_test","deductionHeld":true,"deductionType":"balance","balanceDeducted":60}`)

	wallet := &refundHoldWallet{balance: 40}
	repo := wallet.repo(order.UserID)
	repo.updateBalanceFn = func(context.Context, int64, float64) error {
		wallet.restoreCalls++
		return errors.New("db unavailable")
	}
	restore := replacePaymentProviderFactoryForTest(t, &pendingRefundProviderTestDouble{queryStatus: payment.ProviderStatusFailed})
	defer restore()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: repo}

	result, err := svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.Contains(t, result.Warning, "refund deduction rollback failed")
	require.Equal(t, 1, wallet.restoreCalls)
	require.Equal(t, 40.0, wallet.balance)

	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusRefundFailed, reloaded.Status)
	require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_ROLLBACK_FAILED"))
	require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_FAILED"))

	// 扣减仍被保留：重试退款必须跳过扣减，否则同一笔退款会扣两次。
	retryProvider := &successRefundProviderTestDouble{}
	restoreRetry := replacePaymentProviderFactoryForTest(t, retryProvider)
	defer restoreRetry()
	changed, _, err := svc.PrepareRefund(ctx, order.ID, 60, "changed amount", true, true)
	require.NoError(t, err)
	_, err = svc.ExecuteRefund(ctx, changed)
	require.Equal(t, "REFUND_DEDUCTION_MISMATCH", infraerrors.Reason(err))
	require.Zero(t, retryProvider.refundCalls)
	plan, early, err := svc.PrepareRefund(ctx, order.ID, 0, "retry", true, true)
	require.NoError(t, err)
	require.Nil(t, early)
	retried, err := svc.ExecuteRefund(ctx, plan)
	require.NoError(t, err)
	require.True(t, retried.Success)
	require.Zero(t, wallet.deductCalls)
	require.Equal(t, 40.0, wallet.balance)
	require.Equal(t, 1, retryProvider.refundCalls)
}

func TestFinalizeRefundFailedReturnsHeldDeductionAtomically(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "hold-return-atomic",
		`{"refundID":"rf_test","deductionHeld":true,"deductionType":"balance","balanceDeducted":60}`)

	wallet := &refundHoldWallet{}
	restore := replacePaymentProviderFactoryForTest(t, &pendingRefundProviderTestDouble{queryStatus: payment.ProviderStatusFailed})
	defer restore()
	svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}

	result, err := svc.QueryAndFinalizeRefund(ctx, order.ID)
	require.NoError(t, err)
	require.False(t, result.Success)
	require.NotContains(t, result.Warning, "rollback failed")
	require.Equal(t, 1, wallet.restoreCalls)
	require.Equal(t, 60.0, wallet.balance)
	require.Equal(t, 1, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_FAILED"))
	require.Zero(t, countRefundAuditsForTest(t, ctx, client, order.ID, "REFUND_ROLLBACK_FAILED"))
}

func TestQueryAndFinalizeRefundRejectsUnreadablePendingAudit(t *testing.T) {
	ctx := context.Background()
	client := newPaymentConfigServiceTestClient(t)
	// 审计无法解析时不能退化为旧逻辑：成功会二次扣减，失败会吞掉保留的扣减。
	order := createPendingRefundOrderWithDetailForTest(t, ctx, client, "hold-bad-audit", `not-json`)

	for _, queryStatus := range []string{payment.ProviderStatusSuccess, payment.ProviderStatusFailed} {
		wallet := &refundHoldWallet{balance: 100}
		restore := replacePaymentProviderFactoryForTest(t, &pendingRefundProviderTestDouble{queryStatus: queryStatus})
		svc := &PaymentService{entClient: client, loadBalancer: &captureLoadBalancer{}, userRepo: wallet.repo(order.UserID)}

		result, err := svc.QueryAndFinalizeRefund(ctx, order.ID)
		restore()
		require.Error(t, err, queryStatus)
		require.Nil(t, result)
		require.Zero(t, wallet.deductCalls)
		require.Zero(t, wallet.restoreCalls)
		require.Equal(t, 100.0, wallet.balance)
	}

	reloaded, err := client.PaymentOrder.Get(ctx, order.ID)
	require.NoError(t, err)
	require.Equal(t, OrderStatusRefundPending, reloaded.Status)
}

func createCompletedRefundableOrderForTest(t *testing.T, ctx context.Context, client *dbent.Client, suffix string) *dbent.PaymentOrder {
	t.Helper()
	user, err := client.User.Create().
		SetEmail(suffix + "@example.com").
		SetPasswordHash("hash").
		SetUsername(suffix).
		Save(ctx)
	require.NoError(t, err)
	inst, err := client.PaymentProviderInstance.Create().
		SetProviderKey(payment.TypeStripe).
		SetName(suffix + "-provider").
		SetConfig("{}").
		SetSupportedTypes("stripe").
		SetEnabled(true).
		SetRefundEnabled(true).
		Save(ctx)
	require.NoError(t, err)
	order, err := client.PaymentOrder.Create().
		SetUserID(user.ID).
		SetUserEmail(user.Email).
		SetUserName(user.Username).
		SetAmount(100).
		SetPayAmount(100).
		SetFeeRate(0).
		SetRechargeCode("REFUND-" + suffix).
		SetOutTradeNo("sub2_" + suffix).
		SetPaymentType(payment.TypeStripe).
		SetPaymentTradeNo("pi_" + suffix).
		SetOrderType(payment.OrderTypeBalance).
		SetStatus(OrderStatusCompleted).
		SetExpiresAt(time.Now().Add(time.Hour)).
		SetPaidAt(time.Now()).
		SetClientIP("127.0.0.1").
		SetSrcHost("api.example.com").
		SetProviderInstanceID(strconv.FormatInt(inst.ID, 10)).
		Save(ctx)
	require.NoError(t, err)
	return order
}
