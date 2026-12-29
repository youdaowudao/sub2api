-- Extend the existing Key invalidation queue. Never attach a trigger to
-- daily_used / total_used or a balance-only update.
CREATE OR REPLACE FUNCTION enqueue_enterprise_member_keys()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    member_id BIGINT;
    owner_id BIGINT;
    default_limit INT;
    member_changed BOOLEAN := FALSE;
    owner_changed BOOLEAN := FALSE;
BEGIN
    IF TG_OP = 'UPDATE' THEN
        member_id := NEW.user_id;
        IF OLD.concurrency IS DISTINCT FROM NEW.concurrency THEN
            SELECT e.owner_id, e.member_concurrency INTO owner_id, default_limit
            FROM users u JOIN enterprises e ON e.owner_id=u.enterprise_id WHERE u.id=member_id;
            owner_changed := COALESCE(NULLIF(OLD.concurrency,0),default_limit)
                IS DISTINCT FROM COALESCE(NULLIF(NEW.concurrency,0),default_limit);
            IF NOT owner_changed THEN
                owner_id := NULL;
            END IF;
        END IF;
        member_changed := owner_changed OR OLD.group_ids IS DISTINCT FROM NEW.group_ids;
        IF NOT member_changed THEN
            RETURN NEW;
        END IF;
    ELSIF TG_OP = 'INSERT' THEN
        member_id := NEW.user_id;
        owner_changed := TRUE;
    ELSE
        member_id := OLD.user_id;
        owner_changed := TRUE;
    END IF;

    IF owner_changed AND TG_OP <> 'UPDATE' THEN
        SELECT enterprise_id INTO owner_id FROM users WHERE id=member_id;
    END IF;
    INSERT INTO auth_cache_invalidation_outbox(cache_key)
    SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
    FROM api_keys k
    WHERE k.deleted_at IS NULL AND k.key <> ''
      AND (k.user_id=owner_id OR (member_changed AND k.user_id=member_id));
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS trg_enterprise_member_keys ON enterprise_members;
CREATE TRIGGER trg_enterprise_member_keys
AFTER INSERT OR DELETE OR UPDATE OF group_ids, concurrency ON enterprise_members
FOR EACH ROW EXECUTE FUNCTION enqueue_enterprise_member_keys();

-- Opening a company changes the owner's concurrency. Changing the public
-- group policy also changes the scope of every invited user's keys.
CREATE OR REPLACE FUNCTION enqueue_enterprise_user_keys()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO auth_cache_invalidation_outbox(cache_key)
    SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
    FROM users u JOIN api_keys k ON k.user_id=u.id
    WHERE ((NEW.enterprise_id=NEW.id AND u.enterprise_id=NEW.id)
          OR (NEW.enterprise_id<>NEW.id AND u.id=NEW.enterprise_id))
      AND u.deleted_at IS NULL AND k.deleted_at IS NULL AND k.key <> ''
      AND NOT EXISTS (SELECT 1 FROM auth_cache_invalidation_outbox o
          WHERE o.cache_key=encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
          AND o.xmin=pg_current_xact_id()::xid);
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS trg_enterprise_user_keys ON users;
-- The existing user and grant triggers can already cover the owner's
-- own Keys. Run last so their events are visible to the deduplication.
CREATE CONSTRAINT TRIGGER trg_enterprise_user_keys
AFTER UPDATE OF enterprise_id, restrict_public_groups, deleted_at ON users
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW WHEN (NEW.enterprise_id IS NOT NULL AND
    ((NEW.enterprise_id=NEW.id AND (OLD.enterprise_id IS DISTINCT FROM NEW.enterprise_id OR
      OLD.restrict_public_groups IS DISTINCT FROM NEW.restrict_public_groups))
     OR (OLD.deleted_at IS NULL) IS DISTINCT FROM (NEW.deleted_at IS NULL)))
EXECUTE FUNCTION enqueue_enterprise_user_keys();

-- Batch all changed company grants in a statement into a single event per
-- affected Key. A member with an explicit list only needs invalidation when
-- that list contains a changed group. The existing trigger handles the
-- owning user's exclusive Keys.
CREATE OR REPLACE FUNCTION enqueue_enterprise_group_keys()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE
    company_ids BIGINT[];
    changed_group_ids BIGINT[];
BEGIN
    IF TG_OP = 'INSERT' THEN
        SELECT array_agg(user_id), array_agg(group_id) INTO company_ids, changed_group_ids FROM added;
    ELSIF TG_OP = 'DELETE' THEN
        SELECT array_agg(user_id), array_agg(group_id) INTO company_ids, changed_group_ids FROM removed;
    ELSE
        SELECT array_agg(user_id), array_agg(group_id) INTO company_ids, changed_group_ids FROM (
            (SELECT user_id,group_id FROM added EXCEPT SELECT user_id,group_id FROM removed)
            UNION ALL
            (SELECT user_id,group_id FROM removed EXCEPT SELECT user_id,group_id FROM added)
        ) changed;
    END IF;
    IF company_ids IS NULL THEN
        RETURN NULL;
    END IF;
    INSERT INTO auth_cache_invalidation_outbox(cache_key)
    SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
    FROM users u JOIN api_keys k ON k.user_id=u.id
    LEFT JOIN enterprise_members m ON m.user_id=u.id
    WHERE u.enterprise_id=ANY(company_ids)
      AND u.deleted_at IS NULL AND k.deleted_at IS NULL AND k.key <> ''
      AND (u.id<>u.enterprise_id OR (u.restrict_public_groups AND k.group_id=ANY(changed_group_ids)))
      AND (m.group_ids IS NULL OR EXISTS (
        SELECT 1 FROM unnest(company_ids,changed_group_ids) AS change(owner_id, group_id)
        WHERE change.owner_id=u.enterprise_id AND change.group_id=ANY(m.group_ids)
      ))
      -- Replacing a grant can involve a deletion, an insertion and a policy
      -- update. Only deduplicate rows created by this same transaction.
      AND NOT EXISTS (SELECT 1 FROM auth_cache_invalidation_outbox o
          WHERE o.cache_key=encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
          AND o.xmin=pg_current_xact_id()::xid);
    RETURN NULL;
END;
$$;

DROP TRIGGER IF EXISTS trg_enterprise_group_keys ON user_allowed_groups;
DROP TRIGGER IF EXISTS trg_enterprise_group_keys_insert ON user_allowed_groups;
CREATE TRIGGER trg_enterprise_group_keys_insert
AFTER INSERT ON user_allowed_groups REFERENCING NEW TABLE AS added
FOR EACH STATEMENT EXECUTE FUNCTION enqueue_enterprise_group_keys();

DROP TRIGGER IF EXISTS trg_enterprise_group_keys_delete ON user_allowed_groups;
CREATE TRIGGER trg_enterprise_group_keys_delete
AFTER DELETE ON user_allowed_groups REFERENCING OLD TABLE AS removed
FOR EACH STATEMENT EXECUTE FUNCTION enqueue_enterprise_group_keys();

DROP TRIGGER IF EXISTS trg_enterprise_group_keys_update ON user_allowed_groups;
CREATE TRIGGER trg_enterprise_group_keys_update
AFTER UPDATE ON user_allowed_groups REFERENCING OLD TABLE AS removed NEW TABLE AS added
FOR EACH STATEMENT EXECUTE FUNCTION enqueue_enterprise_group_keys();
