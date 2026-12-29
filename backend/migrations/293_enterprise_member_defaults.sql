-- New members copy the company's current policy when joining. Existing members
-- keep their own limits. NULL amounts inherit the site settings independently.
ALTER TABLE enterprises
    ADD COLUMN member_daily_limit NUMERIC(20,8) CHECK (member_daily_limit >= 0),
    ADD COLUMN member_total_limit NUMERIC(20,8) CHECK (member_total_limit >= 0),
    ADD COLUMN member_monthly_reset BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN new_member_concurrency INTEGER NOT NULL DEFAULT 0 CHECK (new_member_concurrency >= 0),
    ADD COLUMN member_group_ids BIGINT[];
