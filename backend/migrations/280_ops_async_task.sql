SET LOCAL lock_timeout = '5s';
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS async_task JSONB;
ALTER TABLE batch_image_jobs ADD COLUMN IF NOT EXISTS group_id BIGINT;
