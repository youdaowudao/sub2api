ALTER TABLE video_relay_tasks ADD COLUMN queued_payload BYTEA;
ALTER TABLE video_relay_tasks ADD CONSTRAINT video_relay_queued_payload_check CHECK (
    queued_payload IS NULL OR (
        octet_length(queued_payload) BETWEEN 1 AND 65536
        AND billing_state = 'held' AND status = 'submitting'
        AND sent_at IS NULL AND upstream_task_id = '' AND upstream_request_id = ''
    )
);

CREATE INDEX video_relay_tasks_pending_queue_idx
    ON video_relay_tasks (upstream_site_fingerprint, upstream_credential_fingerprint, created_at, task_id)
    WHERE queued_payload IS NOT NULL;

CREATE INDEX video_relay_tasks_unresolved_send_idx
    ON video_relay_tasks (upstream_site_fingerprint, upstream_credential_fingerprint, task_id)
    WHERE sent_at IS NOT NULL
        AND NOT (upstream_task_id COLLATE "C" ~ '^[A-Za-z0-9_.-]{1,128}$' AND upstream_task_id ~ '[^.]')
        AND failure_reason <> 'not_sent'
        AND NOT (status = 'failed' AND billing_state = 'refunded' AND failure_reason = 'upstream_rejected');
