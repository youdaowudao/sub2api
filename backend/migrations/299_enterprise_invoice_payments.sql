-- A bank settlement may exist before an invoice application. Link the older
-- automatic applications to their original payments before exposing those rows.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM enterprise_invoices i
        LEFT JOIN payment_orders o ON o.id=i.source_ids[1] AND o.user_id=i.company_id
            AND o.payment_type='enterprise_bank' AND o.order_type='balance'
        WHERE i.source='bank' AND i.status<>'rejected'
          AND (cardinality(i.source_ids)<>1 OR o.id IS NULL OR o.pay_amount<>i.amount
               OR (o.invoice_id IS NOT NULL AND o.invoice_id<>i.id))
    ) OR EXISTS (
        SELECT 1 FROM enterprise_invoices WHERE source='bank' AND status<>'rejected'
        GROUP BY source_ids[1] HAVING count(*)>1
    ) THEN
        RAISE EXCEPTION '核对历史对公开票记录与原单后再升级';
    END IF;
END $$;

UPDATE payment_orders o SET invoice_id=i.id
FROM enterprise_invoices i
WHERE i.source='bank' AND i.status<>'rejected' AND o.id=i.source_ids[1]
  AND o.user_id=i.company_id AND o.payment_type='enterprise_bank' AND o.invoice_id IS NULL;

ALTER TABLE enterprise_invoices DROP CONSTRAINT enterprise_invoices_check;
ALTER TABLE enterprise_invoices ADD CONSTRAINT enterprise_invoices_fee_check
    CHECK ((source='bank' AND fee=0 AND fee_percent=0)
           OR (source<>'bank' AND fee>0 AND fee_percent>0));
