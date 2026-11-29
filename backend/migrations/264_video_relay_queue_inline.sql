SET LOCAL lock_timeout = '5s';

ALTER TABLE video_relay_tasks ADD COLUMN queued_inline_payload TEXT;
ALTER TABLE video_relay_tasks ALTER COLUMN queued_inline_payload SET STORAGE EXTERNAL;
ALTER TABLE video_relay_tasks ADD CONSTRAINT video_relay_queued_inline_payload_check CHECK (
    queued_inline_payload IS NULL OR octet_length(queued_inline_payload) BETWEEN 1 AND 67108864
);

CREATE INDEX video_relay_tasks_queued_inline_idx
    ON video_relay_tasks (task_id) WHERE queued_inline_payload IS NOT NULL;
