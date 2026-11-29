-- Keep temporary enablement independent of the key's absolute expiry.
ALTER TABLE scoped_admin_api_keys
    ADD COLUMN IF NOT EXISTS enabled_until TIMESTAMPTZ;
