-- Keep state as the effective admission flag for all existing gateways.
-- Before this migration only the platform could pause a site.
ALTER TABLE partner_sites
    ADD COLUMN owner_paused BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN admin_paused BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN domain_replaced_at TIMESTAMPTZ;
UPDATE partner_sites SET admin_paused = true WHERE state = 'paused';
