-- Independent reference-media control records; never stores media bytes.
CREATE TABLE reference_media_batches (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    group_id BIGINT NOT NULL,
    client_batch_id TEXT NOT NULL,
    files_digest TEXT NOT NULL,
    items JSONB NOT NULL,
    total_bytes BIGINT NOT NULL CHECK (total_bytes > 0),
    item_count INTEGER NOT NULL CHECK (item_count BETWEEN 1 AND 20),
    target_fingerprint TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    upload_before TIMESTAMPTZ NOT NULL,
    read_until TIMESTAMPTZ NOT NULL,
    cleaned_at TIMESTAMPTZ,
    cleanup_due_at TIMESTAMPTZ NOT NULL,
    cleanup_error TEXT NOT NULL DEFAULT '',
    UNIQUE (user_id, api_key_id, client_batch_id),
    CHECK (jsonb_typeof(items) = 'array' AND jsonb_array_length(items) = item_count),
    CHECK (created_at < upload_before AND upload_before < read_until)
);
CREATE INDEX reference_media_batches_active_user ON reference_media_batches (user_id) WHERE cleaned_at IS NULL;
CREATE INDEX reference_media_batches_due ON reference_media_batches (cleanup_due_at) WHERE cleaned_at IS NULL;
CREATE INDEX reference_media_batches_history ON reference_media_batches (cleaned_at) WHERE cleaned_at IS NOT NULL;
