ALTER TABLE video_relay_tasks
    ADD COLUMN IF NOT EXISTS billing_completion_observed_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS billing_reconciliation JSONB;
