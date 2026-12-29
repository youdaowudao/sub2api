package service

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/ent/paymentorder"
	"github.com/Wei-Shaw/sub2api/internal/payment"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const (
	PartnerStockOrder    = "partner_stock"
	PartnerCustomerOrder = "partner_customer"
	partnerOrderSite     = "partner_site_id"
)

func isPartnerOrder(kind string) bool {
	return kind == PartnerStockOrder || kind == PartnerCustomerOrder
}

// Only the authenticated main-site owner can buy stock. A customer at a
// partner host has one online destination, even on an old balance form.
func scopePartnerPayment(ctx context.Context, req *CreateOrderRequest) error {
	if host := PartnerFromContext(ctx); host != nil {
		if req.OrderType != payment.OrderTypeBalance && req.OrderType != PartnerCustomerOrder {
			return infraerrors.BadRequest("INVALID_ORDER_TYPE", "本站只支持客户余额充值")
		}
		if !host.Enabled || !host.OnlinePayment || host.ID <= 0 {
			return infraerrors.Forbidden("PARTNER_PAYMENT_CLOSED", "本站未开启在线充值")
		}
		req.OrderType = PartnerCustomerOrder
	} else if req.OrderType == PartnerCustomerOrder {
		return infraerrors.BadRequest("INVALID_ORDER_TYPE", "请回原分站充值")
	}
	return nil
}

// The payment fee is a deduction from this receipt, never an extra charge
// on payment or consumption. Use the same rounding as the gateway.
func partnerNetCredit(paid, rate float64, currency string) (float64, error) {
	if math.IsNaN(paid) || math.IsInf(paid, 0) || paid <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate >= 100 {
		return 0, infraerrors.BadRequest("INVALID_AMOUNT", "请核对付款金额和手续费")
	}
	amount := decimal.NewFromFloat(paid)
	fee := amount.Mul(decimal.NewFromFloat(rate)).Shift(-2).RoundCeil(int32(payment.CurrencyMaxFractionDigits(currency)))
	net := amount.Sub(fee)
	if !net.IsPositive() || !net.Round(2).Equal(net) {
		return 0, infraerrors.BadRequest("INVALID_AMOUNT", "本笔净到账金额必须为正且符合余额精度")
	}
	return net.InexactFloat64(), nil
}

// The identity comes from the authenticated request. A site ID from a
// return URL or from form data is never used to choose a wallet.
func partnerOrderBinding(ctx context.Context, client *dbent.Client, req CreateOrderRequest) (int64, float64, error) {
	const q = `SELECT s.id,CASE WHEN $2::bigint=0 THEN '' ELSE COALESCE((SELECT value FROM settings WHERE key=$3),'') END
        FROM partner_sites s JOIN users u ON u.id=$1
        WHERE u.deleted_at IS NULL AND u.status='active' AND
        (($2::bigint=0 AND s.owner_id=u.id AND u.partner_site_id IS NULL) OR
        (s.id=$2 AND u.partner_site_id=s.id AND s.state='active' AND s.online_payment))`
	rows, err := client.QueryContext(ctx, q, req.UserID, PartnerSiteID(ctx), SettingKeyPartnerPolicy)
	if err != nil {
		return 0, 0, fmt.Errorf("load partner recipient: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var siteID int64
	var raw string
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return 0, 0, err
		}
		return 0, 0, ErrPartnerSiteNotFound
	}
	if err = rows.Scan(&siteID, &raw); err != nil {
		return 0, 0, err
	}
	if req.OrderType == PartnerStockOrder {
		return siteID, 0, nil
	}
	policy := ParsePartnerPolicy(raw)
	if !policy.Enabled || !policy.CollectionEnabled {
		return 0, 0, infraerrors.Forbidden("PARTNER_PAYMENT_CLOSED", "本站未开启在线充值")
	}
	return siteID, policy.CollectionRate, nil
}

func paidSiteID(o *dbent.PaymentOrder) int64 {
	if o == nil || !isPartnerOrder(o.OrderType) {
		return 0
	}
	id, _ := strconv.ParseInt(psSnapshotStringValue(o.ProviderSnapshot[partnerOrderSite]), 10, 64)
	return id
}

func paymentSiteMatches(ctx context.Context, o *dbent.PaymentOrder) bool {
	if o.OrderType == PartnerCustomerOrder {
		return PartnerSiteID(ctx) > 0 && PartnerSiteID(ctx) == paidSiteID(o)
	}
	return PartnerFromContext(ctx) == nil
}

// No internal personal balance code is generated. The conditional order update
// owns the credit; losing the lease or failing to credit rolls back both.
func (s *PaymentService) fulfillPartnerOrder(ctx context.Context, o *dbent.PaymentOrder) (bool, error) {
	if o.Status == OrderStatusCompleted {
		return false, nil
	}
	if o.PaidAt == nil || (o.Status != OrderStatusPaid && o.Status != OrderStatusFailed && o.Status != OrderStatusRecharging) {
		return false, infraerrors.BadRequest("INVALID_STATUS", "该订单尚未付款或已进入退款流程")
	}
	lease, err := s.acquirePaymentFulfillmentLease(ctx, o)
	if err != nil || lease == nil {
		return false, err
	}
	if err = s.bookPartnerPayment(ctx, o, lease); err != nil {
		s.markFailed(ctx, o.ID, lease, err)
		return false, err
	}
	if o.OrderType == PartnerCustomerOrder {
		s.invalidateRefundBalanceCache(ctx, o.UserID)
	}
	s.writeAuditLog(ctx, o.ID, "PARTNER_PAYMENT_POSTED", "system", map[string]any{
		"site_id": paidSiteID(o), "target": o.OrderType, "paid": o.PayAmount, "credited": o.Amount, "fee_rate": o.FeeRate,
	})
	return true, nil
}

func (s *PaymentService) bookPartnerPayment(ctx context.Context, o *dbent.PaymentOrder, lease *paymentFulfillmentLease) error {
	siteID := paidSiteID(o)
	if siteID <= 0 || !isPartnerOrder(o.OrderType) || o.Amount <= 0 {
		return fmt.Errorf("invalid partner recipient for order %d", o.ID)
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	n, err := client.PaymentOrder.Update().Where(
		paymentorder.IDEQ(o.ID), paymentorder.UserIDEQ(o.UserID), paymentorder.OrderTypeEQ(o.OrderType),
		paymentorder.StatusEQ(OrderStatusRecharging), paymentorder.UpdatedAtEQ(lease.version),
	).SetStatus(OrderStatusCompleted).SetCompletedAt(time.Now()).Save(ctx)
	if err != nil {
		return err
	}
	if n != 1 {
		return infraerrors.Conflict("CONFLICT", "订单已经由其他请求处理")
	}
	if _, err = applyPartnerPayment(ctx, client, o, decimal.NewFromFloat(o.Amount)); err != nil {
		return err
	}
	return tx.Commit()
}

// The original order determines the payer and site, including after a pause.
// A missing target must abort the transaction, never leave a completed order.
func applyPartnerPayment(ctx context.Context, client *dbent.Client, o *dbent.PaymentOrder, delta decimal.Decimal) (int64, error) {
	const stock = `WITH moved AS (
 UPDATE partner_wallets w SET balance=w.balance+$3::numeric
 FROM partner_sites s WHERE s.id=$1 AND s.owner_id=$2 AND w.site_id=s.id AND w.balance+$3::numeric>=0
 RETURNING w.site_id,w.balance
 )
 INSERT INTO partner_wallet_entries(site_id,kind,actor_id,amount,balance_after,payment_order_id)
 SELECT site_id,$4,$2,$3,balance,$5 FROM moved RETURNING id`
	const customer = `WITH credited AS (
 UPDATE users u SET balance=u.balance+$3::numeric,
 total_recharged=greatest(0,u.total_recharged+$3::numeric),updated_at=now()
 WHERE u.partner_site_id=$1 AND u.id=$2 AND u.deleted_at IS NULL AND ($3::numeric>0 OR u.balance>=-$3::numeric)
 RETURNING u.id,u.balance,u.balance+COALESCE(u.frozen_balance,0) AS funds
 )
 INSERT INTO partner_customer_payments(site_id,customer_id,order_id,kind,amount,balance_after,repaid)
 SELECT $1,id,$5,$4,$3,balance,
 CASE WHEN $3>0 AND funds<$3 THEN partner_collect_usage_debt($1,id,least($3,$3-funds)) ELSE 0 END
 FROM credited RETURNING id`
	dest := paidSiteID(o)
	if !isPartnerOrder(o.OrderType) || dest <= 0 || delta.IsZero() {
		return 0, infraerrors.BadRequest("INVALID_PAYMENT_TARGET", "原单入账信息不完整")
	}
	query := customer
	if o.OrderType == PartnerStockOrder {
		query = stock
	}
	kind := o.OrderType
	if o.OrderType == PartnerStockOrder {
		kind = "stock_payment"
	}
	if delta.IsNegative() {
		kind = "payment_refund"
	} else if psIsRefundStatus(o.Status) {
		kind = "refund_return"
	}
	rows, err := client.QueryContext(ctx, query, dest, o.UserID, delta.String(), kind, o.ID)
	if err != nil {
		return 0, fmt.Errorf("post partner payment: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return 0, err
		}
		return 0, infraerrors.Conflict("PARTNER_PAYMENT_TARGET", "请核对原单的到账账户及可用余额")
	}
	var entry int64
	if err = rows.Scan(&entry); err != nil {
		return 0, err
	}
	return entry, rows.Err()
}
