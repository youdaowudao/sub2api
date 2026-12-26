-- Counter and settlement inputs are updated atomically with the customer debit.
CREATE TABLE IF NOT EXISTS partner_hourly_usage (
    site_id BIGINT NOT NULL REFERENCES partner_sites(id),
    hour_start TIMESTAMPTZ NOT NULL,
    amount_due NUMERIC(30,8) NOT NULL,
    amount_paid NUMERIC(30,8) NOT NULL,
    main_income NUMERIC(30,8) NOT NULL,
    owner_income NUMERIC(30,8) NOT NULL,
    settled_income NUMERIC(30,8) NOT NULL DEFAULT 0,
    requests BIGINT NOT NULL,
    tokens BIGINT NOT NULL,
    PRIMARY KEY (site_id, hour_start),
    CHECK (amount_due >= amount_paid AND amount_paid = main_income + owner_income),
    CHECK (main_income >= 0 AND owner_income >= settled_income AND settled_income >= 0)
);
