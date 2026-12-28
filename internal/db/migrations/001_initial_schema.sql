-- 001_initial_schema.sql
-- Unified PostgreSQL schema for Transyt (single DB, org-scoped, no auth/billing bloat).

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ---------------------------------------------------------------------------
-- Tenant settings (keyed by organisation UUID from OrganisationDirectory)
-- Auto-created on first touch. No users, no plans, no billing columns.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS tenant_settings (
    org_id                  UUID PRIMARY KEY,
    name                    TEXT NOT NULL DEFAULT '',
    timezone                TEXT NOT NULL DEFAULT 'America/Chicago',
    app_enabled             BOOLEAN NOT NULL DEFAULT TRUE,

    -- Org-level delivery failure alerting
    alert_email_enabled     BOOLEAN NOT NULL DEFAULT FALSE,
    alert_email_addresses   TEXT[] NOT NULL DEFAULT '{}',
    alert_slack_enabled     BOOLEAN NOT NULL DEFAULT FALSE,
    alert_slack_webhook_url TEXT NOT NULL DEFAULT '',
    alert_after_attempts    INTEGER NOT NULL DEFAULT 3,
    alert_on_exhausted      BOOLEAN NOT NULL DEFAULT TRUE,
    daily_digest_enabled    BOOLEAN NOT NULL DEFAULT FALSE,
    daily_digest_hour       INTEGER NOT NULL DEFAULT 9,

    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---------------------------------------------------------------------------
-- Projects (logical grouping of provider accounts + default delivery config)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS projects (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id              UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    name                TEXT NOT NULL,
    slug                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    delivery_url        TEXT NOT NULL DEFAULT '',
    delivery_secret_enc TEXT NOT NULL DEFAULT '',

    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (org_id, slug)
);

CREATE INDEX IF NOT EXISTS ix_projects_org_id ON projects (org_id);

-- ---------------------------------------------------------------------------
-- Provider accounts (configured inbound webhook endpoints)
-- provider is TEXT (not a Postgres ENUM) so adding providers needs no DDL.
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS provider_accounts (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id                      UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    project_id                  UUID REFERENCES projects(id) ON DELETE SET NULL,
    provider                    TEXT NOT NULL,
    account_slug                TEXT NOT NULL,

    -- Encrypted secrets (AES-256-GCM)
    signing_secret_current_enc  TEXT NOT NULL DEFAULT '',
    signing_secret_previous_enc TEXT NOT NULL DEFAULT '',
    skip_signature_verification BOOLEAN NOT NULL DEFAULT FALSE,

    -- Primary push delivery configuration (overrides project defaults)
    delivery_url                TEXT NOT NULL DEFAULT '',
    delivery_secret_enc         TEXT NOT NULL DEFAULT '',
    enabled                     BOOLEAN NOT NULL DEFAULT TRUE,

    -- Failure tracking for threshold-based alerts
    consecutive_failures        INTEGER NOT NULL DEFAULT 0,
    last_failure_at             TIMESTAMPTZ,

    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    -- Public ingest URL is /webhooks/{provider}/{account_slug}
    UNIQUE (provider, account_slug)
);

CREATE INDEX IF NOT EXISTS ix_provider_accounts_org_id ON provider_accounts (org_id);
CREATE INDEX IF NOT EXISTS ix_provider_accounts_project_id ON provider_accounts (project_id);

-- ---------------------------------------------------------------------------
-- Destinations (multi-destination fan-out: webhook, email, slack, discord)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS destinations (
    id                     UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id                 UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    provider_account_id    UUID NOT NULL REFERENCES provider_accounts(id) ON DELETE CASCADE,
    destination_type       TEXT NOT NULL CHECK (destination_type IN ('webhook', 'email', 'slack', 'discord')),
    name                   TEXT NOT NULL,
    enabled                BOOLEAN NOT NULL DEFAULT TRUE,

    -- Non-sensitive config in JSONB + encrypted secrets map
    config                 JSONB NOT NULL DEFAULT '{}'::jsonb,
    secret_enc             TEXT NOT NULL DEFAULT '',

    -- Optional expr-lang condition expression
    condition              TEXT NOT NULL DEFAULT '',
    position               INTEGER NOT NULL DEFAULT 0,

    -- Alerting behaviour
    alert_mode             TEXT NOT NULL DEFAULT 'immediate' CHECK (alert_mode IN ('immediate', 'threshold', 'digest')),
    failure_threshold      INTEGER NOT NULL DEFAULT 1,
    time_threshold_minutes INTEGER,

    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_destinations_account ON destinations (provider_account_id, position);
CREATE INDEX IF NOT EXISTS ix_destinations_org_id ON destinations (org_id);

-- ---------------------------------------------------------------------------
-- Events (immutable inbound webhook ledger + delivery state)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS events (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id                  UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    provider_account_id     UUID NOT NULL REFERENCES provider_accounts(id) ON DELETE CASCADE,
    provider                TEXT NOT NULL,
    account_slug            TEXT NOT NULL,

    -- Deduplication key per provider_account
    external_id             TEXT NOT NULL,
    event_type_raw          TEXT NOT NULL,
    event_type              TEXT NOT NULL DEFAULT '',

    payload_raw             JSONB NOT NULL,
    headers_raw             JSONB NOT NULL DEFAULT '{}'::jsonb,

    -- Ingestion status: received | enqueued | processed | failed | dead | rejected
    status                  TEXT NOT NULL DEFAULT 'received',
    last_error              TEXT NOT NULL DEFAULT '',
    processed_at            TIMESTAMPTZ,

    -- Delivery state: pending | delivered | failed | skipped
    delivery_status         TEXT NOT NULL DEFAULT 'pending',
    delivery_attempts       INTEGER NOT NULL DEFAULT 0,
    delivery_last_error     TEXT NOT NULL DEFAULT '',
    delivered_at            TIMESTAMPTZ,
    next_delivery_at        TIMESTAMPTZ,
    delivery_locked_until   TIMESTAMPTZ,
    delivery_response_code  INTEGER,
    delivery_response_body  TEXT NOT NULL DEFAULT '',
    delivery_history        JSONB NOT NULL DEFAULT '[]'::jsonb,

    received_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    UNIQUE (provider_account_id, external_id)
);

CREATE INDEX IF NOT EXISTS ix_events_org_received ON events (org_id, received_at DESC);
CREATE INDEX IF NOT EXISTS ix_events_org_provider ON events (org_id, provider, received_at DESC);
CREATE INDEX IF NOT EXISTS ix_events_org_delivery ON events (org_id, delivery_status, received_at DESC);
CREATE INDEX IF NOT EXISTS ix_events_delivery_queue
    ON events (next_delivery_at NULLS FIRST)
    WHERE delivery_status = 'pending';

-- ---------------------------------------------------------------------------
-- Alerted events (dedupes both org-level alerts and time-threshold alerts)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS alerted_events (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    event_id       UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    destination_id UUID REFERENCES destinations(id) ON DELETE CASCADE,
    alert_type     TEXT NOT NULL,
    channel        TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_alerted_events_dedupe
    ON alerted_events (org_id, event_id, COALESCE(destination_id, '00000000-0000-0000-0000-000000000000'::uuid), alert_type);

-- ---------------------------------------------------------------------------
-- API keys (org-scoped programmatic access; SHA-256 hashed)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS api_keys (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       UUID NOT NULL REFERENCES tenant_settings(org_id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    key_prefix   TEXT NOT NULL,
    key_hash     TEXT NOT NULL UNIQUE,
    scopes       TEXT[] NOT NULL DEFAULT ARRAY['read','write'],
    last_used_at TIMESTAMPTZ,
    expires_at   TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_api_keys_org_id ON api_keys (org_id);
CREATE INDEX IF NOT EXISTS ix_api_keys_prefix ON api_keys (key_prefix);

-- ---------------------------------------------------------------------------
-- Server-side sessions (OIDC SignIn; React app never holds Visi tokens)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS sessions (
    id            TEXT PRIMARY KEY,
    sub           TEXT NOT NULL,
    email         TEXT NOT NULL DEFAULT '',
    name          TEXT NOT NULL DEFAULT '',
    active_org_id UUID NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_sessions_sub ON sessions (sub);
CREATE INDEX IF NOT EXISTS ix_sessions_sub_org ON sessions (sub, active_org_id);
CREATE INDEX IF NOT EXISTS ix_sessions_expires_at ON sessions (expires_at);

-- ---------------------------------------------------------------------------
-- OIDC back-channel logout jti replay cache (RFC 8935)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS oidc_logout_jtis (
    jti        TEXT PRIMARY KEY,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_oidc_logout_jtis_expires ON oidc_logout_jtis (expires_at);

-- ---------------------------------------------------------------------------
-- Idempotency table for OrganisationDirectory membership webhooks
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS membership_webhook_events (
    event_id    TEXT PRIMARY KEY,
    event_type  TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- ---------------------------------------------------------------------------
-- Lightweight audit log (optional compliance trail)
-- ---------------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS audit_logs (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        UUID,
    actor         TEXT NOT NULL,
    action        TEXT NOT NULL,
    resource_type TEXT NOT NULL DEFAULT '',
    resource_id   TEXT NOT NULL DEFAULT '',
    ip_address    TEXT NOT NULL DEFAULT '',
    status_code   INTEGER,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS ix_audit_logs_org_created ON audit_logs (org_id, created_at DESC);
