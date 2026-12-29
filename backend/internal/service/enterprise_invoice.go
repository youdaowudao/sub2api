package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

var (
	ErrInvoiceInput     = infraerrors.BadRequest("ENTERPRISE_INVOICE_INPUT", "请核对发票抬头、税号、邮箱、付款凭证和金额")
	ErrInvoiceChanged   = infraerrors.Conflict("ENTERPRISE_INVOICE_CHANGED", "原单、金额或费率已变化，本次未扣费。请刷新后重新核对")
	ErrInvoiceDuplicate = infraerrors.Conflict("ENTERPRISE_INVOICE_DUPLICATE", "该付款凭证或发票号码已登记，请核对已有记录")
)

type EnterpriseInvoiceDetails struct {
	Title string `json:"title"`
	TaxID string `json:"tax_id"`
	Email string `json:"email"`
}

func (v *EnterpriseInvoiceDetails) validate() error {
	v.Title, v.TaxID, v.Email = strings.TrimSpace(v.Title), strings.TrimSpace(v.TaxID), strings.TrimSpace(v.Email)
	address, err := mail.ParseAddress(v.Email)
	if v.Title == "" || v.TaxID == "" || err != nil || address.Address != v.Email {
		return ErrInvoiceInput
	}
	return nil
}

type EnterpriseInvoiceRequest struct {
	ProfileID   int64           `json:"profile_id"`
	Revision    int64           `json:"revision"`
	Source      string          `json:"source"`
	IDs         []int64         `json:"ids"`
	PurchaseRef string          `json:"purchase_ref"`
	Amount      decimal.Decimal `json:"amount"`
	FeePercent  decimal.Decimal `json:"fee_percent"`
	Fee         decimal.Decimal `json:"fee"`
}

type EnterpriseInvoiceSource struct {
	Reference string          `json:"reference"`
	Method    string          `json:"method"`
	ID        int64           `json:"id"`
	Source    string          `json:"source"`
	Amount    decimal.Decimal `json:"amount"`
	Time      time.Time       `json:"time"`
}

type EnterpriseInvoicePreview struct {
	Profiles   json.RawMessage           `json:"profiles"`
	Balance    decimal.Decimal           `json:"balance"`
	FeePercent decimal.Decimal           `json:"fee_percent"`
	Multiplier decimal.Decimal           `json:"multiplier"`
	Items      []EnterpriseInvoiceSource `json:"items"`
}

// Apply the same company and manager scope to reads, applications and profile changes.
const invoiceManagerScope = ` FROM enterprises e JOIN users u ON u.id=e.owner_id
 JOIN users actor ON actor.enterprise_id=e.owner_id AND actor.id=$2
 WHERE e.owner_id=$1 AND NOT upper_inf(e.personal_periods) AND actor.status='active' AND actor.deleted_at IS NULL
 AND actor.enterprise_role IN ('owner','admin') AND u.deleted_at IS NULL`

// Only the owner may invoice a payment predating the company.
const invoiceCompanyFields = `WITH company AS (
 SELECT e.owner_id,e.created_at,e.personal_periods,u.balance,` + invoiceProfiles + ` AS profiles,
 COALESCE((SELECT value FROM settings WHERE key='enterprise_invoice_fee_percent'),'6')::numeric AS fee_percent,
 COALESCE((SELECT value FROM settings WHERE key='BALANCE_RECHARGE_MULTIPLIER'),'1')::numeric AS multiplier`
const invoiceCompany = invoiceCompanyFields + invoiceManagerScope
const financeCompany = invoiceCompanyFields + ` FROM enterprises e JOIN users u ON u.id=e.owner_id
 JOIN users actor ON actor.id=$2 AND actor.role='admin' AND actor.status='active'
 AND actor.deleted_at IS NULL AND actor.partner_site_id IS NULL
 WHERE e.owner_id=$1 AND NOT upper_inf(e.personal_periods) AND u.enterprise_id=u.id
 AND u.enterprise_role='owner' AND u.deleted_at IS NULL AND u.partner_site_id IS NULL`

const invoiceNetPaid = `CASE WHEN o.status='PARTIALLY_REFUNDED' AND o.amount-o.refund_amount<=0.01 THEN 0
 WHEN o.status='PARTIALLY_REFUNDED' THEN o.pay_amount-round(o.pay_amount*o.refund_amount/o.amount,2)
 ELSE o.pay_amount END`
const invoiceCompanyPeriod = `o.created_at>=c.created_at AND o.paid_at>=c.created_at
   AND NOT c.personal_periods @> o.created_at AND NOT c.personal_periods @> o.paid_at`
const invoiceEligibleOrder = `o.order_type='balance' AND o.status IN ('COMPLETED','PARTIALLY_REFUNDED')
 AND o.paid_at IS NOT NULL AND o.amount>0 AND o.pay_amount>0
 AND (o.status='COMPLETED' OR (
   o.amount-o.refund_amount>0.01
   AND round(o.pay_amount*o.refund_amount/o.amount,2)<o.pay_amount
 ))`
const invoiceOrders = `SELECT o.id, CASE WHEN o.payment_type='enterprise_bank' THEN 'bank' ELSE 'order' END AS source, o.paid_at AS time,o.out_trade_no AS reference,o.payment_type AS method,
 ` + invoiceNetPaid + ` AS amount
 FROM company c JOIN payment_orders o ON o.user_id=c.owner_id
 WHERE o.invoice_id IS NULL AND ` + invoiceEligibleOrder + `
 AND ($2=c.owner_id OR (` + invoiceCompanyPeriod + `))`

const invoiceCodes = `SELECT r.id, 'redeem' AS source, r.used_at AS time, right(r.code,4) AS reference, '' AS method, r.value AS amount
 FROM company c JOIN redeem_codes r ON r.used_by=c.owner_id
 WHERE r.type='balance' AND r.status='used' AND r.value>0 AND r.invoice_id IS NULL
 AND r.used_at IS NOT NULL AND r.code NOT LIKE 'PAY-%' AND NOT EXISTS (SELECT 1 FROM payment_orders o WHERE o.recharge_code=r.code)
 AND ($2=c.owner_id OR (r.used_at>=c.created_at AND NOT c.personal_periods @> r.used_at))`

func (s *PaymentService) EnterpriseInvoiceSources(ctx context.Context, actor EnterpriseIdentity) (*EnterpriseInvoicePreview, error) {
	if !actor.Manager() {
		return nil, ErrEnterpriseForbidden
	}
	rows, err := s.entClient.QueryContext(ctx, invoiceCompany+`), sources AS (`+invoiceOrders+` UNION ALL `+invoiceCodes+`)
 SELECT c.balance,c.fee_percent,c.multiplier,c.profiles,s.id,s.source,s.time,s.amount,s.reference,s.method
 FROM company c LEFT JOIN sources s ON true ORDER BY s.time DESC,s.id DESC`, actor.CompanyID, actor.UserID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := &EnterpriseInvoicePreview{Items: []EnterpriseInvoiceSource{}}
	for rows.Next() {
		var id sql.NullInt64
		var kind, reference, method sql.NullString
		var at sql.NullTime
		var amount decimal.NullDecimal
		if err := rows.Scan(&out.Balance, &out.FeePercent, &out.Multiplier, &out.Profiles, &id, &kind, &at, &amount, &reference, &method); err != nil {
			return nil, err
		}
		if id.Valid {
			out.Items = append(out.Items, EnterpriseInvoiceSource{Reference: reference.String, Method: method.String, ID: id.Int64, Source: kind.String, Time: at.Time, Amount: amount.Decimal})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !out.FeePercent.IsPositive() || !out.Multiplier.IsPositive() {
		return nil, ErrEnterpriseForbidden
	}
	return out, nil
}

func (v *EnterpriseInvoiceRequest) validate() error {
	if v.ProfileID <= 0 || v.Revision <= 0 {
		return ErrInvoiceInput
	}
	v.PurchaseRef = strings.Join(strings.Fields(v.PurchaseRef), "")
	if len(v.IDs) == 0 || !v.Amount.IsPositive() || !v.Amount.Equal(v.Amount.Round(2)) ||
		(v.Source == "bank" && (!v.Fee.IsZero() || !v.FeePercent.IsZero())) ||
		(v.Source != "bank" && (!v.Fee.IsPositive() || !v.FeePercent.IsPositive())) {
		return ErrInvoiceInput
	}
	switch v.Source {
	case "order", "bank":
		if v.PurchaseRef != "" {
			return ErrInvoiceInput
		}
	case "redeem":
		if v.PurchaseRef == "" {
			return ErrInvoiceInput
		}
	default:
		return ErrInvoiceInput
	}
	return nil
}

func verifyInvoiceSources(ctx context.Context, tx *dbent.Tx, actor EnterpriseIdentity, v EnterpriseInvoiceRequest, details *EnterpriseInvoiceDetails, admin bool) error {
	query := invoiceOrders + ` AND o.id=ANY($3) AND (o.payment_type='enterprise_bank')=($6='bank') ORDER BY o.id FOR UPDATE OF o`
	company := invoiceCompany
	if admin {
		company = financeCompany
	}
	args := []any{actor.CompanyID, actor.UserID, pq.Array(v.IDs), v.ProfileID, v.Revision, v.Source}
	if v.Source == "redeem" {
		query = invoiceCodes + ` AND r.id=ANY($3) ORDER BY r.id FOR UPDATE OF r`
		args = args[:5]
	}
	// Only submission locks the company. After a concurrent switch PostgreSQL
	// rechecks personal_periods on the locked row before claiming any orders.
	rows, err := tx.Client().QueryContext(ctx, company+` FOR SHARE OF e), selected AS (`+query+`)
 SELECT c.fee_percent,c.multiplier,s.amount,p.title,p.tax_id,p.email FROM company c
 JOIN enterprise_invoice_profiles p ON p.company_id=c.owner_id AND p.id=$4 AND p.revision=$5
 JOIN selected s ON true FOR SHARE OF p`,
		args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var percent, multiplier, total decimal.Decimal
	count := 0
	for rows.Next() {
		var amount decimal.Decimal
		if err := rows.Scan(&percent, &multiplier, &amount, &details.Title, &details.TaxID, &details.Email); err != nil {
			return err
		}
		total = total.Add(amount)
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(v.IDs) || (v.Source != "redeem" && !v.Amount.Equal(total)) {
		return ErrInvoiceChanged
	}
	if v.Source == "bank" {
		return nil
	}
	if !percent.Equal(v.FeePercent) || !multiplier.IsPositive() {
		return ErrInvoiceChanged
	}
	// Purchased codes have no sale price in the database. The reviewer
	// verifies the declared payment against the original purchase reference.
	fee := v.Amount.Mul(percent).Shift(-2).RoundCeil(2).Mul(multiplier).Round(8)
	if !fee.IsPositive() || !fee.Equal(v.Fee) {
		return ErrInvoiceChanged
	}
	return nil
}

func invoiceWriteError(err error) error {
	var pg *pq.Error
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrInvoiceDuplicate
	}
	return err
}

func (s *PaymentService) SubmitEnterpriseInvoice(ctx context.Context, actor EnterpriseIdentity, input EnterpriseInvoiceRequest) (int64, error) {
	if !actor.Manager() {
		return 0, ErrEnterpriseForbidden
	}
	return s.submitEnterpriseInvoice(ctx, actor, input, false, "pending", "")
}

func (s *PaymentService) SubmitFinanceInvoice(ctx context.Context, adminID, companyID int64, input EnterpriseInvoiceRequest, status, number string) (int64, error) {
	if adminID <= 0 || companyID <= 0 || input.Source == "redeem" || PartnerFromContext(ctx) != nil {
		return 0, ErrInvoiceInput
	}
	number = strings.TrimSpace(number)
	// Older clients sent only a number when recording an issued invoice.
	if status == "" {
		status = "pending"
		if number != "" {
			status = "issued"
		}
	}
	if status != "issued" && (status != "pending" || number != "") {
		return 0, ErrInvoiceInput
	}
	return s.submitEnterpriseInvoice(ctx, EnterpriseIdentity{CompanyID: companyID, UserID: adminID}, input, true, status, number)
}

func (s *PaymentService) submitEnterpriseInvoice(ctx context.Context, actor EnterpriseIdentity, input EnterpriseInvoiceRequest, admin bool, status, number string) (int64, error) {
	if err := input.validate(); err != nil {
		return 0, err
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var details EnterpriseInvoiceDetails
	if err := verifyInvoiceSources(ctx, tx, actor, input, &details, admin); err != nil {
		return 0, err
	}
	rows, err := tx.Client().QueryContext(ctx, `INSERT INTO enterprise_invoices
 (company_id,applicant_id,source,source_ids,purchase_ref,title,tax_id,email,amount,fee_percent,fee,
 status,invoice_number,reviewer_id,reviewed_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,
 $12, NULLIF($13,''),
 CASE WHEN $12='issued' THEN $2::bigint END, CASE WHEN $12='issued' THEN NOW() END) RETURNING id`,
		actor.CompanyID, actor.UserID, input.Source, pq.Array(input.IDs), input.PurchaseRef,
		details.Title, details.TaxID, details.Email, input.Amount, input.FeePercent, input.Fee, status, number)
	if err != nil {
		return 0, invoiceWriteError(err)
	}
	var id int64
	if err := scanInvoiceResult(rows, &id); err != nil {
		return 0, err
	}
	lock := `UPDATE payment_orders SET invoice_id=$1,updated_at=NOW() WHERE user_id=$2 AND id=ANY($3) AND invoice_id IS NULL`
	if input.Source == "redeem" {
		lock = `UPDATE redeem_codes SET invoice_id=$1 WHERE used_by=$2 AND id=ANY($3) AND invoice_id IS NULL`
	}
	if err := claimInvoiceRows(ctx, tx, lock, id, actor.CompanyID, input.IDs); err != nil {
		return 0, err
	}
	if input.Fee.IsZero() {
		return id, tx.Commit()
	}
	change, err := s.userRepo.AdjustBalance(dbent.NewTxContext(ctx, tx), actor.CompanyID, -input.Fee.InexactFloat64())
	if errors.Is(err, ErrBalanceNegative) {
		shortfall := input.Fee.Sub(decimal.NewFromFloat(change.Old))
		return 0, infraerrors.BadRequest("ENTERPRISE_INVOICE_BALANCE", fmt.Sprintf("公司可用余额不足，还差 ¥%s。请充值后重新提交，本次未扣费", shortfall))
	}
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	s.invalidateInvoiceBalance(ctx, actor.CompanyID, change.Old, change.New)
	return id, nil
}

func claimInvoiceRows(ctx context.Context, tx *dbent.Tx, query string, id, companyID int64, ids []int64) error {
	result, err := tx.Client().ExecContext(ctx, query, id, companyID, pq.Array(ids))
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != int64(len(ids)) {
		return ErrInvoiceChanged
	}
	return nil
}

func scanInvoiceResult(rows *sql.Rows, dst ...any) error {
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return invoiceWriteError(err)
		}
		return ErrInvoiceChanged
	}
	return rows.Scan(dst...)
}

func (s *PaymentService) invalidateInvoiceBalance(ctx context.Context, companyID int64, before, after float64) {
	if s.redeemService == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if cache := s.redeemService.billingCacheService; cache != nil {
		_ = cache.InvalidateUserBalance(ctx, companyID)
	}
	if inv := s.redeemService.authCacheInvalidator; inv != nil && (before <= 0) != (after <= 0) {
		inv.InvalidateAuthCacheByUserID(ctx, companyID)
	}
}
