-- Existing users remain main-site owners. Customer identities are scoped separately.
CREATE TABLE IF NOT EXISTS partner_sites (
    id BIGSERIAL PRIMARY KEY,
    owner_id BIGINT NOT NULL UNIQUE REFERENCES users(id),
    name TEXT NOT NULL DEFAULT '',
    logo TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL DEFAULT 'active',
    opened_by TEXT NOT NULL,
    brand JSONB NOT NULL DEFAULT '{}',
    registration JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS partner_domains (
    hostname TEXT PRIMARY KEY,
    site_id BIGINT NOT NULL REFERENCES partner_sites(id),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS partner_domains_site_idx ON partner_domains(site_id);

CREATE TABLE IF NOT EXISTS partner_events (
    id BIGSERIAL PRIMARY KEY,
    site_id BIGINT NOT NULL REFERENCES partner_sites(id),
    actor_id BIGINT NOT NULL,
    action TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    before_data JSONB,
    after_data JSONB,
    client_ip INET,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS partner_events_site_idx ON partner_events(site_id,id DESC);

-- NULL is the original main-site scope. No main account is assigned a site
-- merely because its owner opens one.
ALTER TABLE users ADD COLUMN IF NOT EXISTS partner_site_id BIGINT REFERENCES partner_sites(id);
ALTER TABLE users ADD COLUMN IF NOT EXISTS partner_disabled_reason TEXT;
CREATE INDEX IF NOT EXISTS users_partner_site_id_idx ON users(partner_site_id,id) WHERE partner_site_id IS NOT NULL;
ALTER TABLE partner_sites ADD COLUMN IF NOT EXISTS pause_reason TEXT NOT NULL DEFAULT '';
