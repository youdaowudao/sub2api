-- The main administrator controls the offer. A site only stores overrides:
-- Public offers follow the standard group visibility until an admin overrides it.
-- An absent row gets the current purchase rate plus the standard markup.
ALTER TABLE groups ADD COLUMN IF NOT EXISTS partner_available boolean;

CREATE TABLE IF NOT EXISTS partner_group_prices (
    site_id BIGINT NOT NULL REFERENCES partner_sites(id),
    group_id BIGINT NOT NULL REFERENCES groups(id),
    display_name TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL DEFAULT 0,
    enabled BOOLEAN NOT NULL DEFAULT true,
    mode TEXT NOT NULL,
    amount NUMERIC NOT NULL,
    reference_rate NUMERIC NOT NULL,
    revision BIGINT NOT NULL DEFAULT 1,
    PRIMARY KEY (site_id,group_id)
);
