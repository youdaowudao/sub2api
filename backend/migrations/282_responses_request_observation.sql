ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS request_observation JSONB;
ALTER TABLE ops_error_logs ADD COLUMN IF NOT EXISTS request_observation JSONB;
