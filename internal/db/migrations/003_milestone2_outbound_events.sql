-- Transyt Milestone 2: Outbound Webhooks-as-a-Service (POST /api/v1/events)
-- and VisiOffice Suite Event Bus subscriptions.

-- 1. Extend events table to support both inbound webhooks and outbound published events
ALTER TABLE events
    ALTER COLUMN provider_account_id DROP NOT NULL;

ALTER TABLE events
    ADD COLUMN IF NOT EXISTS direction TEXT NOT NULL DEFAULT 'inbound'
    CHECK (direction IN ('inbound', 'outbound'));

ALTER TABLE events
    ADD COLUMN IF NOT EXISTS source TEXT NOT NULL DEFAULT '';

ALTER TABLE events
    ADD COLUMN IF NOT EXISTS project_id UUID REFERENCES projects(id) ON DELETE SET NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_events_outbound_idempotency
    ON events (org_id, source, external_id)
    WHERE direction = 'outbound';

CREATE INDEX IF NOT EXISTS ix_events_org_direction
    ON events (org_id, direction, received_at DESC);

-- 2. Extend destinations table to support org/source-scoped outbound subscriptions
ALTER TABLE destinations
    ALTER COLUMN provider_account_id DROP NOT NULL;

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS scope TEXT NOT NULL DEFAULT 'inbound'
    CHECK (scope IN ('inbound', 'outbound'));

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS source_filter TEXT NOT NULL DEFAULT '';

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS event_types TEXT[] NOT NULL DEFAULT ARRAY[]::text[];

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS project_id UUID REFERENCES projects(id) ON DELETE SET NULL;

ALTER TABLE destinations
    ADD COLUMN IF NOT EXISTS metadata JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE INDEX IF NOT EXISTS ix_destinations_outbound
    ON destinations (org_id, scope, source_filter)
    WHERE scope = 'outbound' AND enabled = TRUE;
