-- One stable platform hostname per site. Custom names are unique even while
-- provisioning HTTPS. Only the published selection is served to customers.
ALTER TABLE partner_sites ADD COLUMN IF NOT EXISTS published JSONB;
ALTER TABLE partner_sites ADD COLUMN IF NOT EXISTS domain_proof UUID DEFAULT gen_random_uuid();
ALTER TABLE partner_domains ADD COLUMN IF NOT EXISTS verified_for UUID;
ALTER TABLE partner_domains ADD COLUMN IF NOT EXISTS probe UUID DEFAULT gen_random_uuid();
ALTER TABLE partner_domains ADD COLUMN IF NOT EXISTS platform BOOLEAN NOT NULL DEFAULT FALSE;
UPDATE partner_domains SET platform=true WHERE hostname='partner-'||site_id||'.localhost';
CREATE UNIQUE INDEX IF NOT EXISTS partner_platform_address ON partner_domains(site_id) WHERE platform;

-- A hostname collision must not abort the surrounding opening transaction.
-- The unique index also serializes two unrelated owners claiming the same name.
-- All writers share this namespace, even when one worker still holds the
-- pre-change directory. Volatile trigger reads after the lock use a fresh
-- snapshot under READ COMMITTED. Model requests never touch these locks.
CREATE OR REPLACE FUNCTION partner_registered_hosts(policy JSONB)
RETURNS SETOF TEXT LANGUAGE sql IMMUTABLE AS $$
    SELECT DISTINCT lower(rtrim(split_part(regexp_replace(btrim(address), '^https://', '', 'i'), ':', 1), '/.'))
    FROM jsonb_array_elements(COALESCE(NULLIF(policy->'verified_sites','null'::jsonb),'[]'::jsonb)) AS entry
    CROSS JOIN LATERAL jsonb_array_elements_text(
      COALESCE(NULLIF(entry->'web','null'::jsonb),'[]'::jsonb) ||
      COALESCE(NULLIF(entry->'api','null'::jsonb),'[]'::jsonb)
    ) AS address
$$;

CREATE OR REPLACE FUNCTION partner_check_registration()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='settings' THEN
        IF NEW.key <> 'partner_policy' THEN RETURN NEW; END IF;
        IF TG_OP = 'UPDATE' THEN
            IF OLD.value IS NOT DISTINCT FROM NEW.value OR
               OLD.value::jsonb->'verified_sites' IS NOT DISTINCT FROM NEW.value::jsonb->'verified_sites'
            THEN RETURN NEW; END IF;
        END IF;
        PERFORM pg_advisory_xact_lock(20985,4);
        IF EXISTS (
            SELECT 1 FROM partner_registered_hosts(NEW.value::jsonb) h
            JOIN partner_domains d ON d.hostname=h
        ) THEN
            RAISE EXCEPTION 'already bound to a partner site' USING ERRCODE='23505';
        END IF;
    ELSE
        PERFORM pg_advisory_xact_lock_shared(20985,4);
        IF EXISTS (
          SELECT 1 FROM settings s CROSS JOIN LATERAL partner_registered_hosts(
            CASE WHEN s.key='partner_policy' THEN s.value::jsonb END) h
          WHERE s.key='partner_policy' AND h=NEW.hostname
        ) THEN
            IF NEW.platform THEN RETURN NULL; END IF;
            RAISE EXCEPTION 'reserved website origin' USING ERRCODE='23505';
        END IF;
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE TRIGGER partner_validate_policy
BEFORE INSERT OR UPDATE OF value ON settings
FOR EACH ROW WHEN (NEW.key='partner_policy') EXECUTE FUNCTION partner_check_registration();

CREATE OR REPLACE TRIGGER partner_validate_origin
BEFORE INSERT OR UPDATE OF hostname,active ON partner_domains
FOR EACH ROW EXECUTE FUNCTION partner_check_registration();

CREATE OR REPLACE FUNCTION partner_allocate_host(site BIGINT, prefix TEXT, suffix TEXT, reserved TEXT[])
RETURNS TEXT LANGUAGE plpgsql AS $$
DECLARE
    candidate TEXT;
    serial BIGINT := 0;
    digits TEXT := '';
BEGIN
    LOOP
        IF length(digits) >= least(63,252-length(suffix)) OR prefix='' THEN
            RAISE EXCEPTION 'no DNS label fits the configured suffix' USING ERRCODE='22023';
        END IF;
        candidate := left(prefix, least(63,252-length(suffix))-length(digits)) || digits || '.' || suffix;
        IF NOT (candidate = ANY(reserved)) THEN
            INSERT INTO partner_domains(hostname, site_id, platform)
            VALUES(candidate, site, true) ON CONFLICT DO NOTHING;
            IF FOUND THEN RETURN candidate; END IF;
            SELECT hostname INTO candidate FROM partner_domains WHERE site_id=site AND platform;
            IF FOUND THEN RETURN candidate; END IF;
        END IF;
        serial := serial + 1;
        digits := serial::text;
    END LOOP;
END $$;
