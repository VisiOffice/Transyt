-- Transyt Milestone 1: first-class queued destination deliveries, Awen destination,
-- deterministic payload templates, and configurable signing schemes.

ALTER TABLE destinations
    DROP CONSTRAINT IF EXISTS destinations_destination_type_check;

ALTER TABLE destinations
    ADD CONSTRAINT destinations_destination_type_check
    CHECK (destination_type IN ('webhook', 'email', 'slack', 'discord', 'awen'));

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS payload_template TEXT NOT NULL DEFAULT '';

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS signing_scheme TEXT NOT NULL DEFAULT 'transyt'
    CHECK (signing_scheme IN ('transyt', 'standard_webhooks'));

-- First-class queued fan-out deliveries (independent retries, backoff, logs, and replay per destination)
CREATE TABLE IF NOT EXISTS event_deliveries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    event_id        UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    destination_id  UUID NOT NULL REFERENCES destinations(id) ON DELETE CASCADE,

    status          TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    response_code   INTEGER,
    response_body   TEXT NOT NULL DEFAULT '',
    history         JSONB NOT NULL DEFAULT '[]'::jsonb,

    next_attempt_at TIMESTAMPTZ,
    locked_until    TIMESTAMPTZ,
    delivered_at    TIMESTAMPTZ,

    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (event_id, destination_id)
);

CREATE INDEX IF NOT EXISTS ix_event_deliveries_queue
    ON event_deliveries (next_attempt_at NULLS FIRST)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS ix_event_deliveries_event
    ON event_deliveries (event_id, created_at ASC);

CREATE INDEX IF NOT EXISTS ix_event_deliveries_org
    ON event_deliveries (org_id, status, created_at DESC);
