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
	CompanyID     int64           `json:"company_id"`
	RequestID     string          `json:"-"`
	Paid          decimal.Decimal `json:"paid"`
	Credit        decimal.Decimal `json:"credit"`
	ProfileID     int64           `json:"profile_id"`
	Revision      int64           `json:"revision"`
	InvoiceStatus string          `json:"invoice_status"`
	Number        string          `json:"number"`
}

type EnterpriseBankResult struct {
	ID            int64  `json:"id"`
	InvoiceStatus string `json:"invoice_status"`
	Number        string `json:"number,omitempty"`
	Warning       string `json:"warning,omitempty"`
}

// Money settles independently of the optional invoice. A replay only reports
// the stored order and never reopens a rejected or previously omitted request.
func (s *PaymentService) RegisterEnterpriseBankReceipt(ctx context.Context, adminID int64, input EnterpriseBankReceipt) (EnterpriseBankResult, error) {
	var result EnterpriseBankResult
	input.RequestID = strings.TrimSpace(input.RequestID)
	if PartnerFromContext(ctx) != nil || input.CompanyID <= 0 || adminID <= 0 || input.RequestID == "" || !input.Paid.IsPositive() ||
		!input.Credit.IsPositive() || input.Credit.GreaterThan(input.Paid) ||
		!input.Credit.Equal(input.Credit.Round(2)) || !input.Paid.Equal(input.Paid.Round(2)) {
		return result, ErrInvoiceInput
	}
	// The request identifies one submission, not the transfer handled by customer service.
	digest := sha256.Sum256([]byte(fmt.Sprintf("%d:%s", adminID, input.RequestID)))
	orderNo := fmt.Sprintf("BANK-%x", digest[:24])
	rows, err := s.entClient.QueryContext(ctx, `
 INSERT INTO payment_orders(user_id,user_email,user_name,amount,pay_amount,recharge_code,out_trade_no,
 payment_type,payment_trade_no,order_type,status,paid_at,expires_at)
 SELECT u.id,u.email,u.username,$1,$2,'PAY-'||$3,$4,'enterprise_bank','','balance','PAID',NOW(),NOW()
 FROM enterprises e JOIN users u ON u.id=e.owner_id WHERE u.id=$5 AND u.deleted_at IS NULL
 AND u.enterprise_id=u.id AND u.enterprise_role='owner' AND u.status='active'
 AND u.partner_site_id IS NULL AND NOT upper_inf(e.personal_periods) FOR SHARE OF e
 ON CONFLICT (out_trade_no) WHERE out_trade_no<>'' DO NOTHING RETURNING id`,
		input.Credit, input.Paid, fmt.Sprintf("%x", digest[:12]), orderNo, input.CompanyID)
	if err != nil {
		return result, err
	}
	replay := false
	result.InvoiceStatus = "unissued"
	if err := scanInvoiceResult(rows, &result.ID); err != nil {
		if !errors.Is(err, ErrInvoiceChanged) {
			return result, err
		}
		replay = true
		rows, err := s.entClient.QueryContext(ctx, `SELECT o.id,o.status,
 o.payment_type='enterprise_bank' AND o.user_id=$2 AND o.amount=$3 AND o.pay_amount=$4,COALESCE(i.status,'unissued'),COALESCE(i.invoice_number,'')
 FROM payment_orders o LEFT JOIN enterprise_invoices i ON i.id=o.invoice_id
 WHERE o.out_trade_no=$1`, orderNo, input.CompanyID, input.Credit, input.Paid)
		if err != nil {
			return result, err
		}
		var matches bool
		var status string
		if err := scanInvoiceResult(rows, &result.ID, &status, &matches, &result.InvoiceStatus, &result.Number); err != nil {
			if errors.Is(err, ErrInvoiceChanged) {
				return result, ErrEnterpriseForbidden
			}
			return result, err
		}
		if !matches {
			return result, infraerrors.Conflict("ENTERPRISE_BANK_DUPLICATE", fmt.Sprintf("这次登记已生成订单 #%d，填写的信息与原单不同。请核对原单后再操作", result.ID))
		}
		if result.InvoiceStatus == "issued" && input.InvoiceStatus == "issued" && strings.TrimSpace(input.Number) != result.Number {
			result.Warning = "原单已登记发票号 " + result.Number + "，请在财务工单中核对。"
		}
		if status == OrderStatusCompleted {
			return result, nil
		}
	}
	fulfillCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.ExecuteBalanceFulfillment(fulfillCtx, result.ID); err != nil {
		return result, infraerrors.Conflict("ENTERPRISE_BANK_RETRY", fmt.Sprintf("已登记为订单 #%d，入账未完成。请在订单页重试原单", result.ID))
	}
	if replay || input.InvoiceStatus == "" || input.InvoiceStatus == "unissued" {
		return result, nil
	}
	number := strings.TrimSpace(input.Number)
	if (input.InvoiceStatus == "pending" && number != "") || (input.InvoiceStatus == "issued" && number == "") ||
		(input.InvoiceStatus != "pending" && input.InvoiceStatus != "issued") {
		result.Warning = "请核对开票状态和发票号码，在财务工单中查找原单。"
		return result, nil
	}
	_, err = s.SubmitFinanceInvoice(fulfillCtx, adminID, input.CompanyID, EnterpriseInvoiceRequest{
		ProfileID: input.ProfileID, Revision: input.Revision, Source: "bank", IDs: []int64{result.ID}, Amount: input.Paid,
	}, number)
	if err != nil {
		result.Warning = "请在财务工单中核对原单的开票状态。"
		switch {
		case errors.Is(err, ErrInvoiceDuplicate):
			result.Warning = "发票号码已被使用，请在财务工单中核对原单和票号。"
		case errors.Is(err, ErrInvoiceChanged), errors.Is(err, ErrInvoiceInput):
			result.Warning = "请在财务工单中核对原单和公司保存的开票资料。"
		}
		return result, nil
	}
	result.InvoiceStatus = input.InvoiceStatus
	result.Number = number
	return result, nil
}
