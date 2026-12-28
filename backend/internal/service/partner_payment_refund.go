package service

import (
	"context"
	"math"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

// Customer identity cannot be read with a main-site UserRepository scope, and
// the site owner's personal balance is never the source of a stock refund.
func (s *PaymentService) canRefundPartner(ctx context.Context, o *dbent.PaymentOrder, amount float64) error {
	const q = `SELECT balance >= $3::numeric FROM partner_wallets w
 JOIN partner_sites s ON s.id=w.site_id WHERE w.site_id=$1 AND s.owner_id=$2`
	const customer = `SELECT balance >= $3::numeric FROM users
 WHERE partner_site_id=$1 AND id=$2 AND deleted_at IS NULL`
	sql := q
	if o.OrderType == PartnerCustomerOrder {
		sql = customer
	}
	rows, err := s.entClient.QueryContext(ctx, sql, paidSiteID(o), o.UserID, decimal.NewFromFloat(amount).String())
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var enough bool
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return err
		}
		return ErrPartnerSiteNotFound
	}
	if err = rows.Scan(&enough); err != nil {
		return err
	}
	if !enough {
		return infraerrors.Conflict("PARTNER_REFUND_SHORT", "原到账账户可用余额不足，请核对退款金额")
	}
	return rows.Err()
}

func partnerRefundQuote(o *dbent.PaymentOrder, net float64) error {
	if paidSiteID(o) <= 0 || math.IsNaN(net) || math.IsInf(net, 0) || net <= 0 || net > o.Amount || decimal.NewFromFloat(net).Exponent() < -2 {
		return infraerrors.BadRequest("INVALID_AMOUNT", "请核对原单净到账与退款金额")
	}
	return nil
}

func PartnerManualRefundAmount(o *dbent.PaymentOrder) float64 {
	if o == nil || !isPartnerOrder(o.OrderType) || o.RefundAmount <= 0 || o.Status == OrderStatusRefundFailed {
		return 0
	}
	return calculateGatewayRefundAmount(o.Amount, o.PayAmount, o.RefundAmount, PaymentOrderCurrency(o))
}

// Hold the exact original credit and write the administrator's instruction
// atomically. No refund is ever sent to the provider by a partner order.
func (s *PaymentService) executePartnerRefund(ctx context.Context, p *RefundPlan) (*RefundResult, error) {
	o := p.Order
	if !isPartnerOrder(o.OrderType) || p.GatewayAmount <= 0 || p.GatewayAmount != calculateGatewayRefundAmount(o.Amount, o.PayAmount, p.RefundAmount, PaymentOrderCurrency(o)) {
		return nil, infraerrors.BadRequest("INVALID_AMOUNT", "请刷新原订单并核对退款金额")
	}
	if err := partnerRefundQuote(o, p.RefundAmount); err != nil {
		return nil, err
	}
	if p.OrderID != o.ID || o.Status != OrderStatusCompleted && o.Status != OrderStatusRefundRequested && o.Status != OrderStatusRefundFailed {
		return nil, infraerrors.Conflict("CONFLICT", "订单已变化，请刷新后重试")
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	held, err := tx.PaymentOrder.Update().Where(paymentorder.IDEQ(o.ID), paymentorder.StatusEQ(o.Status), paymentorder.UpdatedAtEQ(o.UpdatedAt)).
		SetStatus(OrderStatusRefundPending).ClearFailedAt().ClearFailedReason().ClearRefundAt().SetRefundAmount(p.RefundAmount).SetRefundReason(p.Reason).SetForceRefund(false).Save(ctx)
	if err != nil {
		return nil, err
	}
	if held != 1 {
		return nil, infraerrors.Conflict("CONFLICT", "原单已经进入退款处理")
	}
	entry, err := applyPartnerPayment(ctx, tx.Client(), o, decimal.NewFromFloat(-p.RefundAmount))
	if err != nil {
		return nil, err
	}
	p.DeductionType = o.OrderType
	p.BalanceToDeduct = p.RefundAmount
	if err = createPaymentAuditLogTx(ctx, tx.Client(), o.ID, "PARTNER_REFUND_RESERVED:"+strconv.FormatInt(entry, 10), map[string]any{
		"entry_id": entry,
		"site_id":  paidSiteID(o), "wallet": o.OrderType, "user_id": o.UserID, "balanceDeducted": p.BalanceToDeduct,
		"refundAmount": p.RefundAmount, "gatewayAmount": p.GatewayAmount, "reason": p.Reason,
	}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if o.OrderType == PartnerCustomerOrder {
		s.invalidateRefundBalanceCache(ctx, o.UserID)
	}
	return &RefundResult{Success: true, BalanceDeducted: p.BalanceToDeduct, Warning: "已从原到账账户扣回，请按原收款记录手动退款并登记结果。"}, nil
}

// Original channels and third-party shops are reconciled by an administrator.
// The version is the pending record the administrator actually inspected.
func (s *PaymentService) ResolvePartnerRefund(ctx context.Context, id int64, expectedVersion time.Time, paid bool) (*RefundResult, error) {
	o, err := s.entClient.PaymentOrder.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !isPartnerOrder(o.OrderType) || o.Status != OrderStatusRefundPending || paidSiteID(o) <= 0 || !o.UpdatedAt.Equal(expectedVersion) || o.RefundAmount <= 0 || o.RefundAmount > o.Amount {
		return nil, infraerrors.Conflict("CONFLICT", "原退款单已变化，请刷新后重新核对")
	}
	p := s.refundFinalizePlan(o)
	p.BalanceToDeduct = o.RefundAmount
	p.DeductionType = o.OrderType

	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	status := OrderStatusRefundFailed

	if paid {
		status = OrderStatusRefunded
		if p.RefundAmount < p.Order.Amount {
			status = OrderStatusPartiallyRefunded
		}
	}
	q := tx.PaymentOrder.Update().Where(paymentorder.IDEQ(p.OrderID), paymentorder.StatusEQ(OrderStatusRefundPending), paymentorder.UpdatedAtEQ(expectedVersion), paymentorder.RefundAmountEQ(o.RefundAmount)).
		SetStatus(status)
	if paid {
		q.SetRefundAt(time.Now()).ClearFailedAt().ClearFailedReason()
	} else {
		q.SetFailedAt(time.Now()).SetFailedReason("管理员确认未退款，已归还原账户")
	}
	n, err := q.Save(ctx)
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, infraerrors.Conflict("CONFLICT", "该笔退款已经处理")
	}
	if !paid {
		// The order loaded before dispatch still has its original status.
		copyOrder := *p.Order
		copyOrder.Status = OrderStatusRefundPending
		if _, err = applyPartnerPayment(ctx, tx.Client(), &copyOrder, decimal.NewFromFloat(p.BalanceToDeduct)); err != nil {
			return nil, err
		}
	}
	event := "PARTNER_REFUND_PAID"
	if !paid {
		event = "PARTNER_REFUND_VOID:" + strconv.FormatInt(expectedVersion.UnixMicro(), 10)
	}
	if err = createPaymentAuditLogTx(ctx, tx.Client(), p.OrderID, event, map[string]any{
		"site_id": paidSiteID(p.Order), "wallet": p.Order.OrderType, "amount": p.RefundAmount, "reason": p.Reason, "manual": true, "paid": paid,
		"balanceDeducted": p.BalanceToDeduct, "gatewayAmount": p.GatewayAmount,
	}); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if !paid {
		if p.Order.OrderType == PartnerCustomerOrder && p.BalanceToDeduct > 0 {
			s.invalidateRefundBalanceCache(ctx, p.Order.UserID)
		}
		return &RefundResult{Success: true, Warning: "已确认未退款，扣款已原路归还"}, nil
	}
	return &RefundResult{Success: true, BalanceDeducted: p.BalanceToDeduct}, nil
}
