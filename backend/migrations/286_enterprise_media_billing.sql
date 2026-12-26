-- In-flight reservations survive daily and monthly resets. Only completed
-- charges enter the spending counters for the day on which they settle.
ALTER TABLE enterprise_members
    ADD COLUMN IF NOT EXISTS held NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (held >= 0);

-- Old tasks have no payer snapshot and continue to use their original user.
ALTER TABLE video_relay_tasks ADD COLUMN IF NOT EXISTS payer_id BIGINT;
ALTER TABLE batch_image_jobs ADD COLUMN IF NOT EXISTS payer_id BIGINT;
