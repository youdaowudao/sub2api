CREATE TABLE enterprise_invoice_profiles (
    id BIGSERIAL PRIMARY KEY,
    company_id BIGINT NOT NULL REFERENCES enterprises(owner_id),
    slot SMALLINT NOT NULL CHECK (slot BETWEEN 1 AND 5),
    revision BIGINT NOT NULL DEFAULT 1,
    title TEXT NOT NULL,
    tax_id TEXT NOT NULL,
    email TEXT NOT NULL,
    UNIQUE (company_id, slot)
);
