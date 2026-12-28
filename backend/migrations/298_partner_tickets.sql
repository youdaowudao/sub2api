-- Personal activity and owner inbox checks share the existing profile read.
CREATE INDEX IF NOT EXISTS support_ticket_customer_scope
    ON support_tickets(user_id, site_id, visible_event_id DESC) WHERE site_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS support_ticket_customer_open
    ON support_tickets(user_id, site_id) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS support_ticket_site_queue
    ON support_tickets(site_id, last_event_id DESC) WHERE status = 'open' AND site_id IS NOT NULL;
