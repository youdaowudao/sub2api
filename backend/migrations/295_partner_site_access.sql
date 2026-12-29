-- The preference belongs to the selling site. Existing sites start in automatic mode.
ALTER TABLE partner_sites ADD COLUMN IF NOT EXISTS assistant_groups JSONB NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE partner_sites ADD COLUMN IF NOT EXISTS requested_addresses JSONB;
-- Purpose survives renaming. Existing customer-created keys remain unassigned.
ALTER TABLE api_keys ADD COLUMN IF NOT EXISTS assistant_app TEXT;
