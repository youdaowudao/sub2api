-- Keep main-site email uniqueness, scope new customer addresses to their issuer.
CREATE UNIQUE INDEX IF NOT EXISTS users_email_unique_main ON users(email)
  WHERE deleted_at IS NULL AND partner_site_id IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS users_email_unique_partner ON users(partner_site_id,email)
  WHERE deleted_at IS NULL AND partner_site_id IS NOT NULL;
DROP INDEX IF EXISTS users_email_unique_active;

ALTER TABLE registration_ip_activity ADD COLUMN IF NOT EXISTS partner_site_id BIGINT NOT NULL DEFAULT 0;
ALTER TABLE registration_ip_activity DROP CONSTRAINT IF EXISTS registration_ip_activity_pkey;
ALTER TABLE registration_ip_activity ADD PRIMARY KEY(partner_site_id,client_ip);

ALTER TABLE redeem_codes ADD COLUMN IF NOT EXISTS partner_site_id BIGINT REFERENCES partner_sites(id);
CREATE INDEX IF NOT EXISTS redeem_codes_site_idx ON redeem_codes(partner_site_id,id) WHERE partner_site_id IS NOT NULL;
