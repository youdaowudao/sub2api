package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
)

type EnterpriseInvoice struct {
	Progress      json.RawMessage `json:"progress,omitempty"`
	HasDeductions bool            `json:"has_deductions,omitempty"`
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
const FinanceInvoiceVisible = `i.parent_id IS NULL AND (i.source<>'bank' OR EXISTS (SELECT 1 FROM payment_orders o
 WHERE o.id=i.source_ids[1] AND o.user_id=i.company_id AND o.status='COMPLETED'))`
const FinancePending = `i.status='pending' AND (` + FinanceInvoiceVisible + `)`

// The original charge is rounded once at submission. Allocate that charge
// across the issued amount and the remainder, even if the rate changed later.
// After scaling the original debit to integer units, the numerator is an
// exact multiple of one cent. Round up with integer division before unscaling.
const invoiceRefund = `CASE WHEN i.remaining_ids IS NULL THEN i.fee ELSE
    i.fee - LEAST(i.fee, div(i.fee*p.units*b.issued_amount + i.amount - 0.01,i.amount)/p.units) END`

const invoiceBatchesStart = ` LEFT JOIN LATERAL (
    SELECT sum(child.amount) AS issued_amount,
           jsonb_agg(jsonb_build_object('id',child.id,'ids',child.source_ids,'amount',child.amount::text,
             'number',COALESCE(child.invoice_number,''),'time',child.reviewed_at) ORDER BY child.id) AS batches
    FROM enterprise_invoices child WHERE child.parent_id=i.id AND i.remaining_ids IS NOT NULL`
const invoiceBatchesEnd = `
 ) b ON true
 CROSS JOIN LATERAL (SELECT power(10::numeric, greatest(2,scale(trim_scale(i.fee)))) AS units) p `

const invoiceBatches = invoiceBatchesStart + invoiceBatchesEnd

// Direct issuance writes the application and review in the same INSERT.
// A later completion always has a strictly later review time, even if the
// same administrator submitted and completed the original request.
const invoiceDirect = `(i.source<>'redeem' AND i.remaining_ids IS NULL AND i.reviewed_at=i.created_at AND i.reviewer_id=i.applicant_id)`
const invoiceProgress = `jsonb_build_object('status',i.status,'number',COALESCE(i.invoice_number,''),
    'direct',COALESCE(` + invoiceDirect + `,false),
    'cancelled',i.status='rejected' AND i.note='` + invoiceUndoNote + `',
    'can_undo',i.refunded_fee IS NULL AND i.note='' AND
       ((i.status='issued' AND (i.remaining_ids IS NULL OR cardinality(i.remaining_ids)=0)) OR
        (i.status='pending' AND b.batches IS NOT NULL)),
    'note',i.note,'reviewed_at',i.reviewed_at,'batches',COALESCE(b.batches,'[]'::jsonb),
    'remaining_ids',COALESCE(i.remaining_ids,CASE WHEN i.status='issued' THEN '{}'::bigint[] ELSE i.source_ids END),
    'issued_amount',(CASE WHEN i.remaining_ids IS NOT NULL THEN b.issued_amount
        WHEN i.status='issued' THEN i.amount ELSE 0 END)::text,
    'refundable_fee',(CASE WHEN i.status='pending' THEN ` + invoiceRefund + ` ELSE 0 END)::text,
    'refunded_fee',COALESCE(i.refunded_fee,CASE WHEN i.status='rejected' THEN i.fee ELSE 0 END)::text)`

func (s *PaymentService) EnterpriseInvoices(ctx context.Context, actor EnterpriseIdentity, admin bool, page, size int) ([]EnterpriseInvoice, int64, error) {
	return s.InvoiceList(ctx, actor, admin, page, size, "", "")
}

func (s *PaymentService) InvoiceList(ctx context.Context, actor EnterpriseIdentity, admin bool, page, size int, status, search string) ([]EnterpriseInvoice, int64, error) {
	if status == "" && admin {
		status = "pending"
	} else if status == "all" && admin {
		// An explicit search across all requests must not inherit the default queue.
		status = ""
	}
	if status != "" && status != "pending" && status != "issued" && status != "rejected" {
		return nil, 0, ErrInvoiceInput
	}
	search = strings.TrimSpace(search)
	// Distinguish an application number from the same number on a payment.
	requestID := ""
	if rest, ok := strings.CutPrefix(search, "申请"); ok {
		requestID = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest), "#"))
	} else if rest, ok := strings.CutPrefix(strings.ToLower(search), "request #"); ok {
		requestID = strings.TrimSpace(rest)
	}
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
   AND r.type IN ('balance','admin_balance') AND r.value<0) ELSE false END, `+invoiceProgress+`
 FROM enterprise_invoices i JOIN enterprises e ON e.owner_id=i.company_id LEFT JOIN users a ON a.id=i.applicant_id `+invoiceBatches+` WHERE `+where+`
 AND (`+FinanceInvoiceVisible+`)
 AND ($5='' OR i.status=$5)
 AND ($6='' OR i.id::text=$6 OR i.id::text=$8 OR i.invoice_number=$6 OR EXISTS (SELECT 1 FROM enterprise_invoices child WHERE child.parent_id=i.id AND child.invoice_number=$6) OR strpos(lower(e.name),lower($6))>0
    OR strpos(lower(e.short_name),lower($6))>0
    OR (i.source<>'redeem' AND EXISTS(SELECT 1 FROM unnest(i.source_ids) AS sid WHERE sid::text=ltrim($6,'#'))))
 ORDER BY i.id DESC LIMIT $3 OFFSET $4`, actor.CompanyID, actor.UserID, size, (page-1)*size, status, search, admin, requestID)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	items := []EnterpriseInvoice{}
	var total int64
	for rows.Next() {
		var item EnterpriseInvoice
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.Company, &item.Source, pq.Array(&item.IDs), &item.PurchaseRef,
			&item.Title, &item.TaxID, &item.Email, &item.Amount, &item.FeePercent, &item.Fee, &item.Status, &item.Note, &item.Number, &item.CreatedAt, &total, &item.Applicant, &item.HasDeductions, &item.Progress); err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *PaymentService) IssueEnterpriseInvoice(ctx context.Context, reviewer, id int64, number string) error {
	return s.IssueEnterpriseInvoiceBatch(ctx, reviewer, id, number, nil, nil)
}

// Reject stale forms, including an old whole-application request sent after a
// partial issue. Rechecking the locked row also serializes two reviewers.
const invoiceReviewScope = `i.id=$1 AND i.parent_id IS NULL AND i.status='pending'
 AND (($4::bigint[] IS NULL AND i.remaining_ids IS NULL)
      OR $4::bigint[]=COALESCE(i.remaining_ids,i.source_ids))`

func (s *PaymentService) IssueEnterpriseInvoiceBatch(ctx context.Context, reviewer, id int64, number string, ids, remaining []int64) error {
	number = strings.TrimSpace(number)
	if reviewer <= 0 || (ids != nil && len(ids) == 0) || (remaining != nil && len(remaining) == 0) {
		return ErrInvoiceInput
	}
	rows, err := s.entClient.QueryContext(ctx, `WITH target AS (
 SELECT i.*, COALESCE(i.remaining_ids,i.source_ids) AS outstanding,
        COALESCE($5::bigint[],i.source_ids) AS chosen
 FROM enterprise_invoices i WHERE `+invoiceReviewScope+` FOR UPDATE
 ), checked AS (
 SELECT i.id, i.chosen, i.remaining_ids IS NOT NULL OR cardinality(i.chosen)<cardinality(i.outstanding) AS split,
        ARRAY(SELECT n FROM unnest(i.outstanding) WITH ORDINALITY AS a(n,ord)
              WHERE NOT n=ANY(i.chosen) ORDER BY ord) AS rest,
        CASE WHEN i.source='redeem' THEN i.amount ELSE orders.chosen_amount END AS amount
 FROM target i
 LEFT JOIN LATERAL (
    SELECT count(*) AS total, sum(`+invoiceNetPaid+`) AS original_amount,
           count(*) FILTER (WHERE o.id=ANY(i.chosen)) AS chosen_count,
           sum(`+invoiceNetPaid+`) FILTER (WHERE o.id=ANY(i.chosen)) AS chosen_amount
    FROM payment_orders o WHERE i.source<>'redeem' AND o.user_id=i.company_id
      AND o.invoice_id=i.id AND o.id=ANY(i.source_ids)
      AND (o.payment_type='enterprise_bank')=(i.source='bank') AND `+invoiceEligibleOrder+`
 ) orders ON true
 WHERE cardinality(i.chosen)>0 AND i.chosen <@ i.outstanding AND
 CASE WHEN i.source='redeem' THEN i.chosen=i.source_ids AND (
    SELECT count(*)=cardinality(i.source_ids) FROM redeem_codes r
    WHERE r.used_by=i.company_id AND r.invoice_id=i.id AND r.id=ANY(i.source_ids)
    AND r.status='used' AND r.type='balance' AND r.value>0
 ) ELSE orders.total=cardinality(i.source_ids) AND orders.original_amount=i.amount
      AND orders.chosen_count=cardinality(i.chosen) END
 ), updated AS (
 UPDATE enterprise_invoices i SET
    remaining_ids=CASE WHEN c.split THEN c.rest END,
    status=CASE WHEN cardinality(c.rest)=0 THEN 'issued' ELSE 'pending' END,
    reviewer_id=CASE WHEN cardinality(c.rest)=0 THEN $2::bigint END,
    reviewed_at=CASE WHEN cardinality(c.rest)=0 THEN GREATEST(NOW(), i.created_at + interval '1 microsecond') END,
    invoice_number=CASE WHEN NOT c.split THEN NULLIF($3,'') END
 FROM checked c WHERE i.id=c.id RETURNING i.*
 ), batch AS (
 INSERT INTO enterprise_invoices (parent_id,company_id,applicant_id,source,source_ids,title,tax_id,email,
    amount,fee_percent,fee,status,reviewer_id,reviewed_at,invoice_number)
 SELECT i.id,i.company_id,i.applicant_id,i.source,c.chosen,i.title,i.tax_id,i.email,
    c.amount,i.fee_percent,0,'issued',$2,NOW(),NULLIF($3,'')
 FROM updated i JOIN checked c ON c.id=i.id WHERE c.split
 )
 SELECT EXISTS(SELECT 1 FROM updated), COALESCE((SELECT array_to_string(source_ids,', #') FROM target),'')`,
		id, reviewer, number, pq.Array(remaining), pq.Array(ids))
	if err != nil {
		return invoiceWriteError(err)
	}
	var changed bool
	var original string
	if err := scanInvoiceResult(rows, &changed, &original); err != nil {
		return err
	}
	if !changed {
		if original == "" {
			return ErrInvoiceChanged
		}
		return infraerrors.Conflict("ENTERPRISE_INVOICE_CHANGED", "请核对本次申请的原单 #"+original+"、付款状态和金额。发票未登记。")
	}
	return nil
}

// InvoiceUndo identifies one specific completed action. A batch has its own
// immutable id. An unbatched review is identified by its exact review time.
type InvoiceUndo struct {
	BatchID    int64     `json:"batch_id"`
	Remaining  []int64   `json:"remaining_ids"`
	ReviewedAt time.Time `json:"reviewed_at"`
	Direct     bool      `json:"direct"`
}

type InvoiceUndoResult struct {
	Progress json.RawMessage `json:"progress"`
	Balance  *float64        `json:"balance,omitempty"`
}

const invoiceUndoNote = "管理员撤销直接开票"

// Keep the original application and its charge. Only a direct issue created
// an application as part of the action being undone, so it also releases
// the payments and returns the fee. A rejected remainder can already have
// been refunded or claimed by a different request and is never reopened.
func (s *PaymentService) UndoEnterpriseInvoice(ctx context.Context, reviewer, id int64, input InvoiceUndo) (*InvoiceUndoResult, error) {
	if reviewer <= 0 || id <= 0 || PartnerFromContext(ctx) != nil || input.BatchID < 0 ||
		(input.BatchID == 0 && input.ReviewedAt.IsZero()) || (input.BatchID > 0 && (input.Direct || input.Remaining == nil)) {
		return nil, ErrInvoiceInput
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Client().QueryContext(ctx, `WITH target AS (
 SELECT i.id, last_batch.id AS batch_id,
        ARRAY(SELECT n FROM unnest(i.source_ids) WITH ORDINALITY AS a(n,ord)
              WHERE n=ANY(i.remaining_ids) OR n=ANY(last_batch.source_ids) ORDER BY ord) AS restored
 FROM enterprise_invoices i JOIN enterprises e ON e.owner_id=i.company_id
 JOIN users u ON u.id=e.owner_id AND u.enterprise_id=u.id AND u.enterprise_role='owner'
    AND u.deleted_at IS NULL AND u.partner_site_id IS NULL
 JOIN users admin ON admin.id=$2 AND admin.role='admin' AND admin.status='active'
    AND admin.deleted_at IS NULL AND admin.partner_site_id IS NULL
 LEFT JOIN LATERAL (SELECT child.id,child.source_ids FROM enterprise_invoices child
    WHERE child.parent_id=i.id ORDER BY child.id DESC LIMIT 1) last_batch ON true
 WHERE i.id=$1 AND i.parent_id IS NULL AND i.refunded_fee IS NULL AND i.note=''
 AND NOT upper_inf(e.personal_periods)
 AND (($3::bigint=0 AND last_batch.id IS NULL AND i.remaining_ids IS NULL AND i.status='issued'
       AND i.reviewed_at=$4 AND COALESCE(`+invoiceDirect+`,false)=$5::boolean)
   OR ($3>0 AND last_batch.id=$3 AND i.remaining_ids=$7::bigint[]
       AND (i.status='pending' OR (i.status='issued' AND cardinality(i.remaining_ids)=0))))
 FOR UPDATE OF i FOR SHARE OF e
 ), removed AS (
 DELETE FROM enterprise_invoices child USING target t
 WHERE child.id=t.batch_id AND child.parent_id=t.id RETURNING child.id
 ), restored AS (
 UPDATE enterprise_invoices i SET
    status=CASE WHEN $5 THEN 'rejected' ELSE 'pending' END,
    remaining_ids=CASE WHEN t.batch_id IS NOT NULL AND cardinality(t.restored)<cardinality(i.source_ids) THEN t.restored END,
    invoice_number=NULL, reviewer_id=CASE WHEN $5 THEN $2::bigint END,
    reviewed_at=CASE WHEN $5 THEN NOW() END,
    refunded_fee=CASE WHEN $5 THEN i.fee END,
    note=CASE WHEN $5 THEN $6 ELSE '' END
 FROM target t WHERE i.id=t.id AND (t.batch_id IS NULL OR EXISTS(SELECT 1 FROM removed))
 RETURNING i.*
 )
 SELECT i.company_id,i.source,i.source_ids,i.fee,`+invoiceProgress+`
 FROM restored i `+invoiceBatchesStart+` AND child.id<>$3`+invoiceBatchesEnd,
		id, reviewer, input.BatchID, input.ReviewedAt, input.Direct, invoiceUndoNote, pq.Array(input.Remaining))
	if err != nil {
		return nil, err
	}
	var company int64
	var source string
	var ids []int64
	var fee decimal.Decimal
	var result InvoiceUndoResult
	if err := scanInvoiceResult(rows, &company, &source, pq.Array(&ids), &fee, &result.Progress); err != nil {
		if err == ErrInvoiceChanged {
			return nil, infraerrors.Conflict("ENTERPRISE_INVOICE_UNDO_CHANGED", "开票记录已变化或公司已切回个人，未撤销。请刷新核对")
		}
		return nil, err
	}
	if input.Direct {
		result.Balance, err = s.releaseInvoice(ctx, tx, id, company, source, ids, fee)
	} else {
		err = tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *PaymentService) RejectEnterpriseInvoice(ctx context.Context, reviewer, id int64, note string) error {
	return s.RejectEnterpriseInvoiceRemainder(ctx, reviewer, id, note, nil)
}

func (s *PaymentService) RejectEnterpriseInvoiceRemainder(ctx context.Context, reviewer, id int64, note string, remaining []int64) error {
	note = strings.TrimSpace(note)
	if reviewer <= 0 || note == "" {
		return ErrInvoiceInput
	}
	tx, err := s.entClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Client().QueryContext(ctx, `WITH target AS (
 SELECT i.id, `+invoiceRefund+` AS refund FROM enterprise_invoices i `+invoiceBatches+`
 WHERE `+invoiceReviewScope+` FOR UPDATE OF i
 )
 UPDATE enterprise_invoices i SET status=CASE WHEN i.remaining_ids IS NULL THEN 'rejected' ELSE 'issued' END,
 reviewer_id=$2,reviewed_at=NOW(),note=$3,refunded_fee=t.refund FROM target t WHERE i.id=t.id
 RETURNING i.company_id,i.source,COALESCE(i.remaining_ids,i.source_ids),i.refunded_fee`, id, reviewer, note, pq.Array(remaining))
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
	_, err = s.releaseInvoice(ctx, tx, id, company, source, ids, fee)
	return err
}

func (s *PaymentService) releaseInvoice(ctx context.Context, tx *dbent.Tx, id, company int64, source string, ids []int64, fee decimal.Decimal) (*float64, error) {
	release := `UPDATE payment_orders SET invoice_id=NULL,updated_at=NOW() WHERE invoice_id=$1 AND user_id=$2 AND id=ANY($3)`
	if source == "redeem" {
		release = `UPDATE redeem_codes SET invoice_id=NULL WHERE invoice_id=$1 AND used_by=$2 AND id=ANY($3)`
	}
	if err := claimInvoiceRows(ctx, tx, release, id, company, ids); err != nil {
		return nil, err
	}
	if fee.IsZero() {
		return nil, tx.Commit()
	}
	// A later in-flight charge may have left the balance negative. Refund
	// only the original fee, without treating it as a new recharge.
	rows, err := tx.Client().QueryContext(ctx, `UPDATE users SET balance=balance+$1,updated_at=NOW()
 WHERE id=$2 AND deleted_at IS NULL RETURNING balance-$1,balance`, fee, company)
	if err != nil {
		return nil, err
	}
	var before, after float64
	if err := scanInvoiceResult(rows, &before, &after); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.invalidateInvoiceBalance(ctx, company, before, after)
	return &after, nil
}
