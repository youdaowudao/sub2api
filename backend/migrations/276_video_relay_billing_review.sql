ALTER TABLE video_relay_tasks
    ADD COLUMN IF NOT EXISTS billing_review JSONB;
