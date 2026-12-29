-- The wallet owner is the beneficiary. The operator is only needed when
-- another member initiates the payment or redeems a balance code.
ALTER TABLE payment_orders ADD COLUMN IF NOT EXISTS operator_id BIGINT;
ALTER TABLE redeem_codes ADD COLUMN IF NOT EXISTS operator_id BIGINT;
