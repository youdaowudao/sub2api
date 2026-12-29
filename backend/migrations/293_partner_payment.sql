-- Online collection is chosen independently by the issuing site.
ALTER TABLE partner_sites ADD COLUMN online_payment boolean NOT NULL DEFAULT false;

-- A shop receipt, a balance code and a payment order have unrelated IDs.
ALTER TABLE partner_wallet_entries ADD COLUMN payment_order_id bigint REFERENCES payment_orders(id);
CREATE UNIQUE INDEX partner_wallet_payment_once ON partner_wallet_entries(payment_order_id)
    WHERE kind='stock_payment' AND payment_order_id IS NOT NULL;

CREATE TABLE partner_customer_payments (
    id BIGSERIAL PRIMARY KEY,
    site_id bigint NOT NULL REFERENCES partner_sites(id),
    customer_id bigint NOT NULL REFERENCES users(id),
    order_id bigint NOT NULL REFERENCES payment_orders(id),
    kind text NOT NULL,
    amount numeric(30,8) NOT NULL,
    balance_after numeric(30,8) NOT NULL,
    repaid numeric(30,8) NOT NULL CHECK (repaid >= 0 AND repaid <= greatest(amount,0)),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE UNIQUE INDEX partner_customer_payment_once ON partner_customer_payments(order_id)
    WHERE kind='partner_customer';
