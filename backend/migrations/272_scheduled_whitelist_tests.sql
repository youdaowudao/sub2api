ALTER TABLE scheduled_test_plans ADD COLUMN IF NOT EXISTS plan_kind TEXT NOT NULL DEFAULT 'single';
ALTER TABLE scheduled_test_plans ADD COLUMN IF NOT EXISTS batch_state JSONB;
ALTER TABLE scheduled_test_results ADD COLUMN IF NOT EXISTS batch_details JSONB;
CREATE UNIQUE INDEX IF NOT EXISTS idx_stp_whitelist_periodic ON scheduled_test_plans(account_id) WHERE plan_kind = 'whitelist_periodic';
CREATE UNIQUE INDEX IF NOT EXISTS idx_stp_whitelist_manual ON scheduled_test_plans(account_id) WHERE plan_kind = 'whitelist_manual';
