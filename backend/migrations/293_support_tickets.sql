CREATE TABLE IF NOT EXISTS support_tickets (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL,
    site_id BIGINT REFERENCES partner_sites(id),
    title TEXT NOT NULL,
    order_id BIGINT,
    error_id BIGINT,
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved', 'closed')),
    last_event_id BIGINT NOT NULL,
    visible_event_id BIGINT NOT NULL,
    visible_actor_id BIGINT NOT NULL,
    visible_staff BOOLEAN NOT NULL DEFAULT FALSE,
    last_message_id BIGINT NOT NULL,
    last_answer_id BIGINT NOT NULL DEFAULT 0,
    read_message_id BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (order_id IS NULL OR error_id IS NULL)
);

CREATE TABLE IF NOT EXISTS support_ticket_messages (
    id BIGSERIAL PRIMARY KEY,
    ticket_id BIGINT NOT NULL REFERENCES support_tickets(id),
    actor_id BIGINT NOT NULL,
    staff BOOLEAN NOT NULL,
    action TEXT NOT NULL CHECK (action IN ('create', 'reply', 'reply_close', 'edit', 'resolve', 'close', 'reopen', 'undo')),
    target_id BIGINT,
    body TEXT NOT NULL DEFAULT '',
    images JSONB NOT NULL DEFAULT '[]',
    request_id TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (ticket_id, actor_id, staff, request_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS support_ticket_create_once
    ON support_ticket_messages(actor_id, request_id) WHERE action = 'create';
CREATE INDEX IF NOT EXISTS support_ticket_messages_thread
    ON support_ticket_messages(ticket_id, id DESC);
CREATE INDEX IF NOT EXISTS support_ticket_messages_edits
    ON support_ticket_messages(ticket_id, target_id, id DESC) WHERE action = 'edit';
CREATE INDEX IF NOT EXISTS support_ticket_open_queue
    ON support_tickets(last_event_id DESC) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS support_ticket_personal
    ON support_tickets(user_id, visible_event_id DESC) WHERE site_id IS NULL;
CREATE INDEX IF NOT EXISTS support_ticket_pending_quota
    ON support_tickets(user_id) WHERE site_id IS NULL AND status = 'open' AND last_answer_id = 0;
