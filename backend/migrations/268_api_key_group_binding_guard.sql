-- A soft-deleted group still satisfies the foreign key. Serialize actual new
-- bindings with the group's deletion lock and revalidate the live row.
-- Usage/quota/status-only updates do not run this trigger.
CREATE OR REPLACE FUNCTION guard_api_key_group_binding()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.deleted_at IS NOT NULL OR NEW.group_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' THEN
        IF NEW.group_id IS NOT DISTINCT FROM OLD.group_id THEN
            RETURN NEW;
        END IF;
    END IF;
    BEGIN
        PERFORM 1 FROM groups
        WHERE id = NEW.group_id AND deleted_at IS NULL
        FOR KEY SHARE NOWAIT;
        IF NOT FOUND THEN
            RAISE EXCEPTION USING ERRCODE = 'PGA01', MESSAGE = 'binding group not found';
        END IF;
    EXCEPTION WHEN lock_not_available THEN
        RAISE EXCEPTION USING ERRCODE = 'PGA02', MESSAGE = 'binding group is busy';
    END;
    RETURN NEW;
END;
$$;

CREATE TRIGGER trg_api_keys_group_binding_guard
BEFORE INSERT OR UPDATE OF group_id ON api_keys
FOR EACH ROW EXECUTE FUNCTION guard_api_key_group_binding();
