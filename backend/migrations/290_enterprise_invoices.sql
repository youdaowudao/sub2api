CREATE TABLE enterprise_invoices (
    id BIGSERIAL PRIMARY KEY,
    company_id BIGINT NOT NULL REFERENCES enterprises(owner_id),
    applicant_id BIGINT NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('order', 'redeem', 'bank')),
    source_ids BIGINT[] NOT NULL CHECK (cardinality(source_ids) > 0),
    purchase_ref TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    tax_id TEXT NOT NULL,
    email TEXT NOT NULL,
    amount NUMERIC(20,2) NOT NULL CHECK (amount > 0),
    fee_percent NUMERIC NOT NULL,
    fee NUMERIC(20,8) NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'issued', 'rejected')),
    reviewer_id BIGINT,
    note TEXT NOT NULL DEFAULT '',
    invoice_number TEXT,
    pdf BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    reviewed_at TIMESTAMPTZ,
    CHECK ((source = 'bank' AND fee = 0 AND fee_percent = 0 AND status <> 'rejected')
        OR (source <> 'bank' AND fee > 0 AND fee_percent > 0))
);
CREATE INDEX enterprise_invoices_company ON enterprise_invoices(company_id, id DESC);
CREATE UNIQUE INDEX enterprise_invoices_purchase ON enterprise_invoices(lower(purchase_ref))
    WHERE source = 'redeem' AND status <> 'rejected';
CREATE UNIQUE INDEX enterprise_invoices_number ON enterprise_invoices(invoice_number)
    WHERE invoice_number IS NOT NULL;

-- Claim the original rows, not a separate record that a competing refund
-- would be unable to see while waiting for the order lock.
ALTER TABLE payment_orders ADD COLUMN invoice_id BIGINT REFERENCES enterprise_invoices(id);
ALTER TABLE redeem_codes ADD COLUMN invoice_id BIGINT REFERENCES enterprise_invoices(id);
