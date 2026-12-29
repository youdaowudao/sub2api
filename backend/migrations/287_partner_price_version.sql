-- Price generation travels with the existing host lookup. An unrelated event
-- must not refresh every key or require a scan past older customer activity.
CREATE INDEX IF NOT EXISTS partner_price_version ON partner_events(site_id,id DESC) WHERE action='groups';
