ALTER TABLE partner_wallets ADD COLUMN auto_stock BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN payee_cipher TEXT NOT NULL DEFAULT '',
    ADD COLUMN payee_version BIGINT NOT NULL DEFAULT 0;

-- Active applications hold funds separately. Keep the exact destination of
-- that application even after the owner verifies another account.
CREATE TABLE partner_payouts (
    id BIGSERIAL PRIMARY KEY,
    site_id BIGINT NOT NULL REFERENCES partner_wallets(site_id) ON DELETE CASCADE,
    amount NUMERIC(30,8) NOT NULL CHECK (amount > 0 AND amount < 'Infinity'::numeric),
    destination TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('requested','approved','paid','rejected')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    reviewed_by BIGINT,
    reviewed_at TIMESTAMPTZ,
    finished_by BIGINT,
    finished_at TIMESTAMPTZ,
    note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX partner_payout_history ON partner_payouts(site_id,id DESC);

-- The wallet ledger covers stock only. Income movements have their own
-- running balance and a matching wallet entry on conversion.
CREATE TABLE partner_income_entries (
    id BIGSERIAL PRIMARY KEY,
    site_id BIGINT NOT NULL REFERENCES partner_wallets(site_id) ON DELETE CASCADE,
    actor_id BIGINT NOT NULL,
    kind TEXT NOT NULL,
    amount NUMERIC(30,8) NOT NULL,
    income_after NUMERIC(30,8) NOT NULL,
    wallet_delta NUMERIC(30,8) NOT NULL DEFAULT 0,
    wallet_after NUMERIC(30,8) NOT NULL,
    settled NUMERIC(30,8) NOT NULL DEFAULT 0,
    request_id TEXT,
    command JSONB NOT NULL DEFAULT '{}',
    payout_id BIGINT REFERENCES partner_payouts(id) ON DELETE CASCADE,
    reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(site_id, actor_id, request_id)
);
CREATE INDEX partner_income_history ON partner_income_entries(site_id,id DESC);
