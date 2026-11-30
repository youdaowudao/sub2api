SET LOCAL lock_timeout = '5s';
ALTER TABLE video_relay_tasks ADD COLUMN IF NOT EXISTS upstream_cost DECIMAL(20, 8) NULL;
