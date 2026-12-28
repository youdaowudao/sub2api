-- Joining with an existing account can move a small part of its old balance.
-- The member row also provides the lifetime company total and the finance entry.
ALTER TABLE enterprise_members ADD COLUMN IF NOT EXISTS transfer_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (transfer_amount >= 0);
