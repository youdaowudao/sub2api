-- Period starts are local calendar dates. Limits do not reserve money.
ALTER TABLE enterprise_members
    ADD COLUMN IF NOT EXISTS daily_used NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS daily_start DATE,
    ADD COLUMN IF NOT EXISTS total_used NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS total_start DATE;
