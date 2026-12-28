package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const enterpriseBankType = "enterprise_bank"

type EnterpriseBankReceipt struct {
	EnterpriseInvoiceDetails
	CompanyID int64           `json:"company_id"`
	RequestID string          `json:"-"`
	Paid      decimal.Decimal `json:"paid"`
	Credit    decimal.Decimal `json:"credit"`
}

// A bank receipt is already paid. The invoice and the order are committed
// together before fulfillment so retries never create another invoice.
func (s *PaymentService) RegisterEnterpriseBankReceipt(ctx context.Context, adminID int64, input EnterpriseBankReceipt) (int64, error) {
	if err := input.EnterpriseInvoiceDetails.validate(); err != nil {
		return 0, err
	}
	input.RequestID = strings.TrimSpace(input.RequestID)
	if input.CompanyID <= 0 || adminID <= 0 || input.RequestID == "" || !input.Paid.IsPositive() ||
		!input.Credit.IsPositive() || input.Credit.GreaterThan(input.Paid) ||
		!input.Credit.Equal(input.Credit.Round(2)) || !input.Paid.Equal(input.Paid.Round(2)) {
		return 0, ErrInvoiceInput
	}
	// The request identifies one submission, not the transfer handled by customer service.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", adminID, input.RequestID)))
	orderNo := fmt.Sprintf("BANK-%x", digest[:24])
	rows, err := s.entClient.QueryContext(ctx, `WITH receipt AS (
 INSERT INTO payment_orders(user_id,user_email,user_name,amount,pay_amount,recharge_code,out_trade_no,
 payment_type,payment_trade_no,order_type,status,paid_at,expires_at)
 SELECT u.id,u.email,u.username,$1,$2,'PAY-'||$3,$4,'enterprise_bank','','balance','PAID',NOW(),NOW()
 FROM enterprises e JOIN users u ON u.id=e.owner_id WHERE u.id=$5 AND u.deleted_at IS NULL
 AND u.enterprise_id=u.id AND u.enterprise_role='owner' AND u.status='active'
 AND NOT upper_inf(e.personal_periods) FOR SHARE OF e
 ON CONFLICT (out_trade_no) WHERE out_trade_no<>'' DO NOTHING RETURNING id,user_id,pay_amount
 )
 INSERT INTO enterprise_invoices(company_id,applicant_id,source,source_ids,title,tax_id,email,amount,fee_percent,fee)
 SELECT user_id,$6,'bank',ARRAY[id],$7,$8,$9,pay_amount,0,0 FROM receipt RETURNING source_ids[1]`,
		input.Credit, input.Paid, fmt.Sprintf("%x", digest[:12]), orderNo, input.CompanyID, adminID, input.Title, input.TaxID, input.Email)
	if err != nil {
		return 0, err
	}
	var id int64
	if err := scanInvoiceResult(rows, &id); err != nil {
		if !errors.Is(err, ErrInvoiceChanged) {
			return 0, err
		}
		rows, err := s.entClient.QueryContext(ctx, `SELECT o.id, o.status,
 o.payment_type='enterprise_bank' AND o.user_id=$2 AND o.amount=$3 AND o.pay_amount=$4
 AND i.title=$5 AND i.tax_id=$6 AND i.email=$7
 FROM payment_orders o JOIN enterprise_invoices i ON i.source='bank' AND i.source_ids[1]=o.id
 WHERE o.out_trade_no=$1`, orderNo, input.CompanyID, input.Credit, input.Paid, input.Title, input.TaxID, input.Email)
		if err != nil {
			return 0, err
		}
		var matches bool
		var status string
		if err := scanInvoiceResult(rows, &id, &status, &matches); err != nil {
			if errors.Is(err, ErrInvoiceChanged) {
				return 0, ErrEnterpriseForbidden
			}
			return 0, err
		}
		if !matches {
			return 0, infraerrors.Conflict("ENTERPRISE_BANK_DUPLICATE", fmt.Sprintf("这次登记已生成订单 #%d，填写的信息与原单不同。请核对原单后再操作", id))
		}
		if status == OrderStatusCompleted {
			return id, nil
		}
	}
	fulfillCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.ExecuteBalanceFulfillment(fulfillCtx, id); err != nil {
		return id, infraerrors.Conflict("ENTERPRISE_BANK_RETRY", fmt.Sprintf("已登记为订单 #%d，入账未完成。请在订单页重试原单", id))
	}
	return id, nil
}
