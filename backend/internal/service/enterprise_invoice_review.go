package service

import (
	"context"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type EnterpriseInvoice struct {
	HasDeductions bool `json:"has_deductions,omitempty"`
	EnterpriseInvoiceDetails
	ID          int64           `json:"id"`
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

// Admins see the pending queue. Company managers only see their own history.
func (s *PaymentService) EnterpriseInvoices(ctx context.Context, actor EnterpriseIdentity, admin bool, page, size int) ([]EnterpriseInvoice, int64, error) {
	where := `i.company_id=$1 AND EXISTS(SELECT 1 FROM users a WHERE a.id=$2 AND a.enterprise_id=i.company_id
 AND a.status='active' AND a.deleted_at IS NULL AND a.enterprise_role IN ('owner','admin'))`
	if admin {
		where = `i.status='pending' AND ($1::bigint=0 OR i.company_id=$1) AND $2::bigint>0`
	} else if !actor.Manager() {
		return nil, 0, ErrEnterpriseForbidden
	}
	rows, err := s.entClient.QueryContext(ctx, `SELECT i.id,i.company_id,e.name,i.source,i.source_ids,i.purchase_ref,
 i.title,i.tax_id,i.email,i.amount,i.fee_percent,i.fee,i.status,i.note,COALESCE(i.invoice_number,''),i.created_at,count(*) OVER(),
 CASE WHEN i.status='pending' AND i.source<>'bank' THEN EXISTS(
   SELECT 1 FROM redeem_codes r WHERE r.used_by=i.company_id AND r.status='used'
   AND r.type IN ('balance','admin_balance') AND r.value<0) ELSE false END
 FROM enterprise_invoices i JOIN enterprises e ON e.owner_id=i.company_id WHERE `+where+`
 AND (i.source<>'bank' OR EXISTS (SELECT 1 FROM payment_orders o WHERE o.id=i.source_ids[1] AND o.status='COMPLETED'))
 ORDER BY i.id DESC LIMIT $3 OFFSET $4`, actor.CompanyID, actor.UserID, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []EnterpriseInvoice{}
	var total int64
	for rows.Next() {
		var item EnterpriseInvoice
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.Company, &item.Source, pq.Array(&item.IDs), &item.PurchaseRef,
			&item.Title, &item.TaxID, &item.Email, &item.Amount, &item.FeePercent, &item.Fee, &item.Status, &item.Note, &item.Number, &item.CreatedAt, &total, &item.HasDeductions); err != nil {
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
	result, err := s.entClient.ExecContext(ctx, `UPDATE enterprise_invoices SET status='issued',reviewer_id=$2,
 reviewed_at=NOW(),invoice_number=$3 WHERE id=$1 AND status='pending'
 AND (source<>'bank' OR EXISTS(SELECT 1 FROM payment_orders o WHERE o.id=source_ids[1] AND o.status='COMPLETED'))`, id, reviewer, number)
	if err != nil {
		return invoiceWriteError(err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return ErrInvoiceChanged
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
 reviewed_at=NOW(),note=$3 WHERE id=$1 AND status='pending' AND source<>'bank'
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
