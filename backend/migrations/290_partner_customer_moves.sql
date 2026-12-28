-- A reversal always points to the original owner's debit. Existing credit
-- redemptions used the customer as actor, before customer_id was explicit.
ALTER TABLE partner_wallet_entries
    ADD COLUMN customer_id BIGINT REFERENCES users(id),
    ADD COLUMN source_id BIGINT REFERENCES partner_wallet_entries(id),
    ADD COLUMN recovered NUMERIC(30,8) NOT NULL DEFAULT 0,
    ADD COLUMN request_id TEXT,
    ADD COLUMN reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN customer_after NUMERIC(30,8);
UPDATE partner_wallet_entries SET customer_id=actor_id WHERE kind='partner_credit';
CREATE UNIQUE INDEX partner_wallet_request ON partner_wallet_entries(site_id,request_id) WHERE request_id IS NOT NULL;
CREATE INDEX partner_wallet_source ON partner_wallet_entries(site_id,customer_id,id DESC) WHERE customer_id IS NOT NULL;
ALTER TABLE partner_wallet_entries ADD CONSTRAINT partner_recovered_amount
    CHECK (recovered>=0 AND (recovered=0 OR (amount<0 AND recovered<=-amount)));
