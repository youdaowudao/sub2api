SET LOCAL lock_timeout = '5s';

ALTER TABLE video_relay_tasks
    ADD COLUMN storage_state TEXT,
    ADD COLUMN storage_due_at TIMESTAMPTZ,
    ADD COLUMN storage_key TEXT,
    ADD COLUMN storage_target TEXT,
    ADD COLUMN storage_size BIGINT,
    ADD COLUMN storage_version TEXT,
    ADD COLUMN storage_attempts SMALLINT NOT NULL DEFAULT 0,
    ADD COLUMN storage_error TEXT;

ALTER TABLE video_relay_tasks
    ADD CONSTRAINT video_relay_storage_state_check CHECK (
        (storage_state IS NULL AND storage_due_at IS NULL AND storage_key IS NULL
            AND storage_target IS NULL AND storage_size IS NULL AND storage_version IS NULL
            AND storage_attempts = 0 AND storage_error IS NULL)
        OR (
            storage_state IS NOT NULL AND storage_state IN ('pending','stored','failed','deleted')
            AND billing_state = 'charged' AND status = 'completed' AND settled_at IS NOT NULL
            AND storage_key IS NOT NULL AND octet_length(storage_key) BETWEEN 43 AND 1024
            AND storage_key COLLATE "C" ~ 'videos/[0-9a-f]{32}[.]mp4$'
            AND storage_target IS NOT NULL AND storage_target COLLATE "C" ~ '^[0-9a-f]{64}$'
            AND (storage_state <> 'pending' OR storage_due_at IS NOT NULL)
            AND (storage_state <> 'stored' OR storage_size IS NOT NULL)
            AND (storage_state <> 'deleted' OR storage_due_at IS NULL)
        )
    ),
    ADD CONSTRAINT video_relay_storage_attempts_check CHECK (storage_attempts BETWEEN 0 AND 5),
    ADD CONSTRAINT video_relay_storage_size_check CHECK (storage_size IS NULL OR storage_size BETWEEN 1 AND 536870912),
    ADD CONSTRAINT video_relay_storage_error_check CHECK (
        storage_error IS NULL OR storage_error IN (
            'config_unavailable','target_changed','disabled','route_unavailable','slot_busy',
            'media_invalid','too_large','local_io','head_failed','upload_failed','object_conflict',
            'retry_exhausted','cleanup_failed','version_unknown'
        )
    );

CREATE INDEX video_relay_tasks_storage_due_idx
    ON video_relay_tasks (storage_due_at, task_id)
    WHERE storage_due_at IS NOT NULL;
