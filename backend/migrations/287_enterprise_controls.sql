ALTER TABLE enterprises ADD COLUMN IF NOT EXISTS company_disabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE enterprises ADD COLUMN IF NOT EXISTS owner_api_disabled BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE enterprises ADD COLUMN IF NOT EXISTS login_required BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE enterprise_members ADD COLUMN IF NOT EXISTS suspended_by_company BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE enterprise_members ADD COLUMN IF NOT EXISTS site_disabled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE OR REPLACE FUNCTION enqueue_enterprise_control_keys()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO auth_cache_invalidation_outbox(cache_key)
    SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
    FROM users u JOIN api_keys k ON k.user_id=u.id
    LEFT JOIN enterprise_members m ON m.user_id=u.id
    WHERE u.enterprise_id=NEW.owner_id AND u.deleted_at IS NULL AND k.deleted_at IS NULL AND k.key<>''
      AND (OLD.company_disabled IS DISTINCT FROM NEW.company_disabled
       OR (u.id=NEW.owner_id AND (OLD.owner_api_disabled IS DISTINCT FROM NEW.owner_api_disabled
          OR OLD.concurrency_limit IS DISTINCT FROM NEW.concurrency_limit
          OR OLD.member_concurrency IS DISTINCT FROM NEW.member_concurrency))
       OR (m.concurrency=0 AND OLD.member_concurrency IS DISTINCT FROM NEW.member_concurrency));
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_enterprise_control_keys ON enterprises;
CREATE TRIGGER trg_enterprise_control_keys
AFTER UPDATE OF company_disabled,owner_api_disabled,concurrency_limit,member_concurrency ON enterprises
FOR EACH ROW WHEN (OLD.company_disabled IS DISTINCT FROM NEW.company_disabled
 OR OLD.owner_api_disabled IS DISTINCT FROM NEW.owner_api_disabled
 OR OLD.concurrency_limit IS DISTINCT FROM NEW.concurrency_limit
 OR OLD.member_concurrency IS DISTINCT FROM NEW.member_concurrency)
EXECUTE FUNCTION enqueue_enterprise_control_keys();

-- Preserve both restrictions when the site bans a company-suspended member.
CREATE OR REPLACE FUNCTION enforce_enterprise_user_status()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.enterprise_role='owner' AND NEW.status='disabled' THEN
        RAISE EXCEPTION 'enterprise owner requires an API restriction' USING ERRCODE='23514';
    END IF;
    IF NEW.enterprise_id<>NEW.id AND NEW.status='disabled' THEN
        IF OLD.status='disabled' THEN
            UPDATE enterprise_members SET site_disabled=true WHERE user_id=NEW.id AND suspended_by_company;
        ELSE
            UPDATE enterprise_members SET invite_version=invite_version+1 WHERE user_id=NEW.id;
        END IF;
    ELSIF OLD.status='disabled' AND EXISTS (SELECT 1 FROM enterprise_members WHERE user_id=NEW.id AND suspended_by_company) THEN
        UPDATE enterprise_members SET site_disabled=false WHERE user_id=NEW.id AND site_disabled;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'member suspended by enterprise' USING ERRCODE='23514', CONSTRAINT='enterprise_member_suspended';
        END IF;
        NEW.status='disabled';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_enterprise_user_status ON users;
CREATE TRIGGER trg_enterprise_user_status BEFORE UPDATE OF status ON users
FOR EACH ROW WHEN (NEW.enterprise_id IS NOT NULL) EXECUTE FUNCTION enforce_enterprise_user_status();
