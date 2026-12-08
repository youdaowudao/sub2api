ALTER TABLE video_relay_tasks
    ADD COLUMN IF NOT EXISTS upstream_diagnostic TEXT;
