-- Operational money is never part of users.balance or personal recharge totals.
CREATE TABLE partner_wallets (
    site_id BIGINT PRIMARY KEY REFERENCES partner_sites(id) ON DELETE CASCADE,
    balance NUMERIC(30,8) NOT NULL DEFAULT 0 CHECK (balance >= 0 AND balance < 'Infinity'::numeric),
    income NUMERIC(30,8) NOT NULL DEFAULT 0
);
INSERT INTO partner_wallets(site_id) SELECT id FROM partner_sites;

CREATE TABLE partner_wallet_entries (
    id BIGSERIAL PRIMARY KEY,
    site_id BIGINT NOT NULL REFERENCES partner_wallets(site_id),
    kind TEXT NOT NULL,
    code_id BIGINT UNIQUE REFERENCES redeem_codes(id),
    actor_id BIGINT NOT NULL REFERENCES users(id),
    amount NUMERIC(30,8) NOT NULL,
    balance_after NUMERIC(30,8) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX partner_wallet_history ON partner_wallet_entries(site_id,id DESC);
CREATE SEQUENCE partner_code_batch;
ALTER TABLE redeem_codes ADD COLUMN partner_batch_id BIGINT;
ALTER TABLE redeem_codes ADD CONSTRAINT partner_wallet_code_target CHECK (
    CASE type
        WHEN 'partner_stock' THEN partner_site_id IS NULL AND value > 0 AND value < 'Infinity'::numeric
        WHEN 'partner_credit' THEN partner_site_id IS NOT NULL AND value > 0 AND value < 'Infinity'::numeric
        ELSE true
    END
);
