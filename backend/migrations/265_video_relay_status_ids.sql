SET LOCAL lock_timeout = '5s';

ALTER TABLE video_relay_tasks ADD COLUMN upstream_status_ids JSONB;
