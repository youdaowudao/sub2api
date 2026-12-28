package service

import (
	"context"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type EnterpriseInvoice struct {
	HasDeductions bool `json:"has_deductions,omitempty"`
	EnterpriseInvoiceDetails
	ID          int64           `json:"id"`
	Applicant   string          `json:"applicant,omitempty"`
	CompanyID   int64           `json:"company_id"`
	Company     string          `json:"company"`
	Source      string          `json:"source"`
	IDs         []int64         `json:"ids"`
	PurchaseRef string          `json:"purchase_ref"`
	Amount      decimal.Decimal `json:"amount"`
	FeePercent  decimal.Decimal `json:"fee_percent"`
	Fee         decimal.Decimal `json:"fee"`
	Status      string          `json:"status"`
	Note        string          `json:"note"`
	Number      string          `json:"number"`
	CreatedAt   time.Time       `json:"created_at"`
}

// Older bank receipts may still be waiting for settlement. Use the same
// visibility condition for the work list and the main site's ticket summary.
const FinanceInvoiceVisible = `i.source<>'bank' OR EXISTS (SELECT 1 FROM payment_orders o
 WHERE o.id=i.source_ids[1] AND o.user_id=i.company_id AND o.status='COMPLETED')`
const FinancePending = `i.status='pending' AND (` + FinanceInvoiceVisible + `)`

func (s *PaymentService) EnterpriseInvoices(ctx context.Context, actor EnterpriseIdentity, admin bool, page, size int) ([]EnterpriseInvoice, int64, error) {
	return s.InvoiceList(ctx, actor, admin, page, size, "", "")
}

func (s *PaymentService) InvoiceList(ctx context.Context, actor EnterpriseIdentity, admin bool, page, size int, status, search string) ([]EnterpriseInvoice, int64, error) {
	if status == "" && admin {
		status = "pending"
	}
	if status != "" && status != "pending" && status != "issued" && status != "rejected" {
		return nil, 0, ErrInvoiceInput
	}
	search = strings.TrimSpace(search)
	where := `i.company_id=$1 AND EXISTS(SELECT 1 FROM users a WHERE a.id=$2 AND a.enterprise_id=i.company_id
 AND a.status='active' AND a.deleted_at IS NULL AND a.enterprise_role IN ('owner','admin'))`
	if admin {
		where = `($1::bigint=0 OR i.company_id=$1) AND $2::bigint>0`
	} else if !actor.Manager() {
		return nil, 0, ErrEnterpriseForbidden
	}
	rows, err := s.entClient.QueryContext(ctx, `SELECT i.id,i.company_id,e.name,i.source,i.source_ids,i.purchase_ref,
 i.title,i.tax_id,i.email,i.amount,i.fee_percent,i.fee,i.status,i.note,COALESCE(i.invoice_number,''),i.created_at,count(*) OVER(),CASE WHEN $7::boolean THEN COALESCE(a.email,'') ELSE '' END,
 CASE WHEN i.status='pending' THEN EXISTS(
   SELECT 1 FROM redeem_codes r WHERE r.used_by=i.company_id AND r.status='used'
   AND r.type IN ('balance','admin_balance') AND r.value<0) ELSE false END
 FROM enterprise_invoices i JOIN enterprises e ON e.owner_id=i.company_id LEFT JOIN users a ON a.id=i.applicant_id WHERE `+where+`
 AND (`+FinanceInvoiceVisible+`)
 AND ($5='' OR i.status=$5)
 AND ($6='' OR i.id::text=$6 OR i.invoice_number=$6 OR strpos(lower(e.name),lower($6))>0
    OR strpos(lower(e.short_name),lower($6))>0
    OR (i.source<>'redeem' AND EXISTS(SELECT 1 FROM unnest(i.source_ids) AS sid WHERE sid::text=ltrim($6,'#'))))
 ORDER BY i.id DESC LIMIT $3 OFFSET $4`, actor.CompanyID, actor.UserID, size, (page-1)*size, status, search, admin)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []EnterpriseInvoice{}
	var total int64
	for rows.Next() {
		var item EnterpriseInvoice
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.Company, &item.Source, pq.Array(&item.IDs), &item.PurchaseRef,
			&item.Title, &item.TaxID, &item.Email, &item.Amount, &item.FeePercent, &item.Fee, &item.Status, &item.Note, &item.Number, &item.CreatedAt, &total, &item.Applicant, &item.HasDeductions); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *PaymentService) IssueEnterpriseInvoice(ctx context.Context, reviewer, id int64, number string) error {
	number = strings.TrimSpace(number)
	if reviewer <= 0 || number == "" {
		return ErrInvoiceInput
	}
	// Keep validation and the single status transition in the same statement.
	// The original rows are claimed by invoice_id, blocking parallel refunds.
	rows, err := s.entClient.QueryContext(ctx, `WITH target AS (
 SELECT i.* FROM enterprise_invoices i WHERE i.id=$1 AND i.status='pending' FOR UPDATE
 ), checked AS (
 SELECT i.id, CASE WHEN i.source='redeem' THEN (
 SELECT count(*)=cardinality(i.source_ids) FROM redeem_codes r
 WHERE r.used_by=i.company_id AND r.invoice_id=i.id AND r.id=ANY(i.source_ids)
 AND r.status='used' AND r.type='balance' AND r.value>0
 ) ELSE (
 SELECT count(*)=cardinality(i.source_ids) AND sum(`+invoiceNetPaid+`)=i.amount
 FROM payment_orders o WHERE o.user_id=i.company_id AND o.invoice_id=i.id AND o.id=ANY(i.source_ids)
 AND (o.payment_type='enterprise_bank')=(i.source='bank') AND `+invoiceEligibleOrder+`
 ) END AS valid FROM target i
 ), updated AS (
 UPDATE enterprise_invoices i SET status='issued',reviewer_id=$2,reviewed_at=NOW(),invoice_number=$3
 FROM checked c WHERE i.id=c.id AND c.valid RETURNING i.id
 )
 SELECT EXISTS(SELECT 1 FROM updated), COALESCE((SELECT array_to_string(source_ids,', #') FROM target),'')`, id, reviewer, number)
	if err != nil {
		return invoiceWriteError(err)
	}
	var changed bool
	var ids string
	if err := scanInvoiceResult(rows, &changed, &ids); err != nil {
		return err
	}
	if !changed {
		if ids == "" {
			return ErrInvoiceChanged
		}
		return infraerrors.Conflict("ENTERPRISE_INVOICE_CHANGED", "请核对本次申请的原单 #"+ids+"、付款状态和金额。发票未登记。")
	}
	return nil
}

func (s *PaymentService) RejectEnterpriseInvoice(ctx context.Context, reviewer, id int64, note string) error {
	note = strings.TrimSpace(note)
	if reviewer <= 0 || note == "" {
		return ErrInvoiceInput
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Client().QueryContext(ctx, `UPDATE enterprise_invoices SET status='rejected',reviewer_id=$2,
 reviewed_at=NOW(),note=$3 WHERE id=$1 AND status='pending'
 RETURNING company_id,source,source_ids,fee`, id, reviewer, note)
	if err != nil {
		return err
	}
	var company int64
	var ids []int64
	var source string
	var fee decimal.Decimal
	if err := scanInvoiceResult(rows, &company, &source, pq.Array(&ids), &fee); err != nil {
		return err
	}
	release := `UPDATE payment_orders SET invoice_id=NULL,updated_at=NOW() WHERE invoice_id=$1 AND user_id=$2 AND id=ANY($3)`
	if source == "redeem" {
		release = `UPDATE redeem_codes SET invoice_id=NULL WHERE invoice_id=$1 AND used_by=$2 AND id=ANY($3)`
	}
	if err := claimInvoiceRows(ctx, tx, release, id, company, ids); err != nil {
		return err
	}
	if fee.IsZero() {
		return tx.Commit()
	}
	// A later in-flight charge may have left the balance negative. Refund
	// only the original fee, without treating it as a new recharge.
	rows, err = tx.Client().QueryContext(ctx, `UPDATE users SET balance=balance+$1,updated_at=NOW()
 WHERE id=$2 AND deleted_at IS NULL RETURNING balance-$1,balance`, fee, company)
	if err != nil {
		return err
	}
	var before, after float64
	if err := scanInvoiceResult(rows, &before, &after); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.invalidateInvoiceBalance(ctx, company, before, after)
	return nil
}
