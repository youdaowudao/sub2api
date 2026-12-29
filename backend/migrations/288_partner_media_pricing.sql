-- Pin the admission site and independent purchase tariff for later settlement.
-- Existing tasks belong to the main site and keep the previous fingerprints.
ALTER TABLE batch_image_jobs
    ADD COLUMN IF NOT EXISTS partner_site_id BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS partner_purchase_rate DOUBLE PRECISION NOT NULL DEFAULT 0;

ALTER TABLE video_relay_tasks
    ADD COLUMN IF NOT EXISTS partner_site_id BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS partner_purchase_rate DOUBLE PRECISION NOT NULL DEFAULT 0;
