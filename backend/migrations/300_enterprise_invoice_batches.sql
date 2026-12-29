-- An application owns the payments and the original charge. Only split issues
-- need child rows. They use the same unique invoice-number index as full issues.
ALTER TABLE enterprise_invoices
    ADD COLUMN parent_id BIGINT REFERENCES enterprise_invoices(id),
    ADD COLUMN remaining_ids BIGINT[],
    ADD COLUMN refunded_fee NUMERIC(20,8),
    DROP CONSTRAINT enterprise_invoices_fee_check,
    ADD CONSTRAINT enterprise_invoices_fee_check CHECK (
        (parent_id IS NULL AND (
            (source='bank' AND fee=0 AND fee_percent=0)
            OR (source<>'bank' AND fee>0 AND fee_percent>0)
        )) OR (
            parent_id IS NOT NULL AND source IN ('order','bank') AND status='issued'
            AND fee=0 AND remaining_ids IS NULL AND refunded_fee IS NULL
        )
    ),
    ADD CONSTRAINT enterprise_invoices_refunded_fee_check CHECK (
        refunded_fee IS NULL OR (parent_id IS NULL AND refunded_fee BETWEEN 0 AND fee)
    );

CREATE INDEX enterprise_invoices_batches ON enterprise_invoices(parent_id, id)
    WHERE parent_id IS NOT NULL;
