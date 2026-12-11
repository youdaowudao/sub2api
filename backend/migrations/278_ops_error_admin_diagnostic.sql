-- Administrator-only terminal failure diagnostic. No backfill or default.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '10min';

ALTER TABLE ops_error_logs
    ADD COLUMN IF NOT EXISTS admin_diagnostic VARCHAR(256);
