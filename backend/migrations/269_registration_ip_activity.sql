-- Short-lived last successful public account creation per normalized IP address.
CREATE TABLE IF NOT EXISTS registration_ip_activity (
    client_ip inet PRIMARY KEY,
    last_registered_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS registration_ip_activity_last_registered_at_idx
    ON registration_ip_activity (last_registered_at);
