package service

import (
	"context"
	"encoding/json"
	"strings"
)

type FinancePaymentQuery struct {
	CompanyID, InvoiceID int64
	Page, Size           int
	Search, Status       string
	SelectAll            string
}

// The invoice determines the company for a review. The pinned payments are
// read separately from the page so no filter or page change can hide them.
func (s *PaymentService) FinancePayments(ctx context.Context, admin int64, q FinancePaymentQuery) (json.RawMessage, error) {
	if admin <= 0 || q.CompanyID < 0 || q.InvoiceID < 0 || (q.CompanyID == 0 && q.InvoiceID == 0) ||
		(q.SelectAll != "" && q.SelectAll != "bank" && q.SelectAll != "order") || q.Page < 1 || q.Size < 1 || (q.Status != "" && q.Status != "unissued" && q.Status != "pending" && q.Status != "issued" && q.Status != "na") {
		return nil, ErrInvoiceInput
	}
	const query = `WITH company AS (
 SELECT e.owner_id,e.name,e.created_at,e.personal_periods,u.email,u.balance,
        COALESCE(u.enterprise_id=u.id AND u.enterprise_role='owner' AND u.deleted_at IS NULL,false) AS active,
        ` + invoiceProfiles + ` AS profiles,
        COALESCE((SELECT value FROM settings WHERE key='enterprise_invoice_fee_percent'),'6') AS fee_percent,
        COALESCE((SELECT value FROM settings WHERE key='BALANCE_RECHARGE_MULTIPLIER'),'1') AS multiplier,
        i.id AS invoice_id,CASE WHEN i.source<>'redeem' THEN i.source_ids END AS ids,
        CASE WHEN i.id IS NOT NULL THEN ` + invoiceProgress + ` END AS progress
 FROM enterprises e JOIN users u ON u.id=e.owner_id
 LEFT JOIN enterprise_invoices i ON i.company_id=e.owner_id AND i.id=$2 AND i.parent_id IS NULL
 ` + invoiceBatches + ` WHERE ($1::bigint=0 OR e.owner_id=$1) AND ($2::bigint=0 OR i.id=$2)
 AND u.partner_site_id IS NULL AND EXISTS(SELECT 1 FROM users a WHERE a.id=$3 AND a.role='admin'
    AND a.status='active' AND a.deleted_at IS NULL AND a.partner_site_id IS NULL)
 ), payments AS (
 SELECT o.id,o.payment_type AS method,o.out_trade_no AS reference,o.status,o.created_at,o.paid_at,o.completed_at,
        CASE WHEN o.payment_type='enterprise_bank' THEN '' ELSE COALESCE(op.email,o.user_email) END AS payer,
        CASE WHEN o.paid_at IS NULL THEN 0 ELSE o.pay_amount END AS paid,
        CASE WHEN o.completed_at IS NULL THEN 0 ELSE o.amount END AS credit,
        CASE WHEN o.status='REFUNDED' OR (o.status='PARTIALLY_REFUNDED' AND o.amount-o.refund_amount<=0.01) THEN o.pay_amount WHEN o.status='PARTIALLY_REFUNDED' AND o.amount>0
        THEN round(o.pay_amount*o.refund_amount/o.amount,2) ELSE 0 END AS refund,
        CASE WHEN o.status='REFUNDED' OR o.paid_at IS NULL THEN 0 WHEN o.amount<=0 THEN 0
        ELSE ` + invoiceNetPaid + ` END AS net,
        CASE WHEN batch.id IS NOT NULL THEN 'issued'
        WHEN i.status IN ('pending','issued') THEN i.status
        WHEN ` + invoiceEligibleOrder + ` AND o.invoice_id IS NULL THEN 'unissued' ELSE 'na' END AS invoice_status,
        COALESCE(batch.invoice_number,i.invoice_number,'') AS number,COALESCE(i.id,0) AS invoice_id,
        COALESCE(batch.reviewed_at,i.reviewed_at) AS reviewed_at,
        CASE WHEN i.id IS NOT NULL THEN jsonb_build_object('fee',i.fee::text,'rate',i.fee_percent::text,
           'count',cardinality(i.source_ids),'refunded',COALESCE(i.refunded_fee,0)::text) END AS charge,
        COALESCE(o.id=ANY(c.ids),false) AS selected,
        (o.created_at>=c.created_at AND NOT c.personal_periods @> o.created_at AND
         (o.paid_at IS NULL OR (o.paid_at>=c.created_at AND NOT c.personal_periods @> o.paid_at))) AS company_payment
 FROM company c JOIN payment_orders o ON o.user_id=c.owner_id AND o.order_type='balance'
 LEFT JOIN users op ON op.id=o.operator_id AND op.enterprise_id=c.owner_id
 LEFT JOIN enterprise_invoices i ON i.id=o.invoice_id AND i.company_id=c.owner_id
 LEFT JOIN enterprise_invoices batch ON i.remaining_ids IS NOT NULL AND batch.parent_id=i.id AND o.id=ANY(batch.source_ids)
 WHERE o.id=ANY(c.ids) OR (o.created_at>=c.created_at AND NOT c.personal_periods @> o.created_at
   AND (o.paid_at IS NULL OR (o.paid_at>=c.created_at AND NOT c.personal_periods @> o.paid_at)))
 ), filtered AS (
 SELECT * FROM payments WHERE company_payment AND ($4='' OR invoice_status=$4)
    AND ($5='' OR id::text=ltrim($5,'#') OR reference=$5 OR number=$5)
 ), page AS (
 SELECT * FROM filtered ORDER BY id DESC LIMIT $6 OFFSET $7
 )
 SELECT jsonb_build_object('company_id',c.owner_id,'company',c.name,'email',c.email,'active',c.active,
 'balance',c.balance,'fee_percent',c.fee_percent,'multiplier',c.multiplier,'profiles',c.profiles,'progress',c.progress,
 'total',(SELECT count(*) FROM filtered),'items',COALESCE((SELECT jsonb_agg(page ORDER BY id DESC) FROM page),'[]'::jsonb),
 'selected',COALESCE((SELECT jsonb_agg(to_jsonb(p) || jsonb_build_object(
    'invoice_id',c.invoice_id, 'charge',NULL,
    'invoice_status',CASE WHEN batch.id IS NOT NULL THEN 'issued'
         WHEN c.progress->>'status'='issued' AND jsonb_array_length(c.progress->'remaining_ids')>0 THEN 'rejected' ELSE c.progress->>'status' END,
    'number',COALESCE(batch.invoice_number,c.progress->>'number'),
    'reviewed_at',COALESCE(to_jsonb(batch.reviewed_at),c.progress->'reviewed_at')
    ) ORDER BY p.id) FROM payments p
    LEFT JOIN enterprise_invoices batch ON batch.parent_id=c.invoice_id AND p.id=ANY(batch.source_ids)
    WHERE p.selected),'[]'::jsonb),
 'matches',COALESCE((SELECT jsonb_agg(jsonb_build_object('id',f.id,'net',f.net,'method',f.method) ORDER BY f.id)
   FROM filtered f WHERE $8<>'' AND f.invoice_status='unissued' AND (f.method='enterprise_bank')=($8='bank')),'[]'::jsonb))
 FROM company c`
	rows, err := s.entClient.QueryContext(ctx, query, q.CompanyID, q.InvoiceID, admin, q.Status, strings.TrimSpace(q.Search), q.Size, (q.Page-1)*q.Size, q.SelectAll)
	if err != nil {
		return nil, err
	}
	var data json.RawMessage
	if err := scanInvoiceResult(rows, &data); err != nil {
		return nil, err
	}
	return data, nil
}
