# Transyt

**A single-binary Go webhook gateway for receiving, verifying, deduplicating, storing, routing, and replaying external webhooks.**

Transyt sits in front of your applications as a thin, durable ingestion and delivery layer. Providers send webhooks to one stable intake endpoint; Transyt verifies signatures, enforces database-level idempotency, acknowledges fast, and pushes signed events asynchronously to your apps and fan-out destinations with exponential backoff and full replay.

```
External Providers (Stripe, Resend, Mercury, Linear, AWS SES/SNS, ...)
        │
        ▼  HTTPS POST /webhooks/{provider}/{account_slug}
┌──────────────────────────────────────────────────────────┐
│  Transyt Intake (:8081)                                  │
│  Verify signature · Dedupe in Postgres · Fast 200 ACK    │
└──────────────────────────┬───────────────────────────────┘
                           │
                           ▼  PostgreSQL Event Ledger (SKIP LOCKED)
┌──────────────────────────────────────────────────────────┐
│  Async Delivery Worker                                   │
│  HMAC-SHA256 push · Exponential backoff · SSRF dialer    │
│  Conditional fan-out (Webhooks, Slack, Discord, Email)   │
└──────────────────────────┬───────────────────────────────┘
                           │
                           ▼  Web Dashboard & API (:8080)
            React 19 + Vite + Astryx UI · Replay · Alerts
```

---

## Why Transyt

- **Single binary + PostgreSQL — no Redis, no Kafka, no split-brain services.** One lightweight Go binary runs webhook intake, async delivery workers, alerting, and the web UI (or split them by `ROLE=ingest|api|worker` to keep intake isolated if the dashboard is down).
- **Idempotent ingestion at the database layer.** Atomic `INSERT ... ON CONFLICT DO NOTHING` on `(provider_account_id, external_id)` guarantees duplicates are absorbed safely.
- **20 built-in providers using Go's standard `crypto/*` library.** Zero heavy crypto SDKs, zero Postgres ENUM migrations, and zero route boilerplate.
- **Zero-downtime secret rotation.** Rotating or updating a signing secret keeps the previous secret active during vendor cutover.
- **SSRF protection at socket dial time.** Every outbound delivery, fan-out webhook, test request, and AWS SNS certificate fetch validates the resolved IP at dial time—blocking private, loopback, link-local, and cloud metadata ranges (including DNS rebinding).
- **Conditional multi-destination fan-out.** Route events to additional webhooks, Slack, Discord, or email (SMTP) with safe, compiled [`expr-lang`](https://expr-lang.org/) expressions.
- **Pluggable authentication & organisation directory.** Run standalone with a static admin token and org-scoped API keys, or connect any OpenID Connect issuer + external organisation directory.

---

## Quick Start (Docker Compose)

```bash
git clone https://github.com/VisiOffice/Transyt.git
cd Transyt

export ENCRYPTION_KEY=$(openssl rand -base64 32)
export ADMIN_TOKEN=$(openssl rand -hex 24)
docker compose up --build -d
```

- **Dashboard & API:** `http://localhost:8080` (sign in with your `ADMIN_TOKEN`)
- **Webhook Intake:** `http://localhost:8081/webhooks/{provider}/{account_slug}`
- **Health Checks:** `GET /up` and `GET /health` on both ports

---

## Supported Providers (20)

| Provider | Slug | Verification |
|---|---|---|
| Stripe | `stripe` | HMAC-SHA256 (`Stripe-Signature`, Snapshot validation) |
| Resend | `resend` | Standard Webhooks / Svix HMAC-SHA256 (`svix-*`) |
| SignalWire / Twilio | `signalwire` | HMAC-SHA256 & HMAC-SHA1 (`X-SignalWire-Signature` / `X-Twilio-Signature`) |
| Lob | `lob` | HMAC-SHA256 (`Lob-Signature` + `Lob-Signature-Timestamp`) |
| AWS SES | `ses` | AWS SNS X.509 RSA certificate verification + auto-confirm |
| AWS SNS | `sns` | AWS SNS X.509 RSA certificate verification + auto-confirm |
| Mailgun | `mailgun` | HMAC-SHA256 (`signature.timestamp` + `signature.token`) |
| Linear | `linear` | HMAC-SHA256 (`Linear-Signature`) |
| Ramp | `ramp` | HMAC-SHA256 (`X-Ramp-Webhook-Signature`) + verification challenge |
| Mercury | `mercury` | HMAC-SHA256 (`Mercury-Signature`) |
| Teller | `teller` | HMAC-SHA256 multi-signature (`Teller-Signature`) |
| Authorize.net | `authorize_net` | HMAC-SHA512 (`X-ANET-Signature`) |
| Jobber | `jobber` | HMAC-SHA256 Base64 (`X-Jobber-Hmac-SHA256`) |
| Beds24 | `beds24` | Optional shared token (`X-Beds24-Token` / `?token=`), V1 & V2 |
| Crisp | `crisp` | URL secret parameter (`?key=`) |
| WhatConverts | `whatconverts` | URL secret parameter (`?key=`) |
| Rentvine | `rentvine` | Payload extraction (use `skip_signature_verification=true`) |
| VisiSign | `visisign` | HMAC-SHA256 (`X-VisiSign-Signature`) |
| VisiBooks | `visibooks` | HMAC-SHA256 (`X-VisiHub-Signature`) |
| Generic / Custom | `generic` | `X-Webhook-Secret`, `X-Api-Key`, `Authorization: Bearer`, or `?key=` |

---

## Verifying Outbound Deliveries in Your App

Every event pushed by Transyt includes:

- `X-Transyt-Timestamp`: Unix timestamp (seconds)
- `X-Transyt-Signature`: Lowercase hex `HMAC-SHA256("<timestamp>.<raw_body>", delivery_secret)`

Example verification in Go:

```go
mac := hmac.New(sha256.New, []byte(deliverySecret))
mac.Write([]byte(timestamp + "."))
mac.Write(rawBody)
expected := hex.EncodeToString(mac.Sum(nil))
valid := subtle.ConstantTimeCompare([]byte(expected), []byte(signatureHeader)) == 1
```

Delivery payload envelope:

```json
{
  "event_id": "a7f3...",
  "provider": "stripe",
  "account_slug": "billing-prod",
  "event_type": "charge.succeeded",
  "external_id": "evt_1...",
  "payload": { "...": "original provider JSON" },
  "received_at": "2026-01-01T00:00:00Z"
}
```

---

## Conditional Fan-Out Routing

Each endpoint can fan out to additional **Webhooks**, **Slack**, **Discord**, or **Email** destinations using safe [`expr-lang`](https://expr-lang.org/) boolean expressions:

```text
event_type == "charge.failed"
provider == "stripe" && payload["amount"] > 10000
event_type startsWith "payment." && !delivery_failed
delivery_failed
```

Available variables: `event_type`, `event_type_raw`, `provider`, `account_slug`, `delivery_failed`, `payload`.

---

## Authentication & Deployment Modes

Transyt separates **SignIn** (`SIGNIN_MODE`) and **OrganisationDirectory** (`ORG_DIRECTORY_MODE`) into two pluggable interfaces:

| Setting | Self-Hosted Default | Multi-Tenant / OIDC |
|---|---|---|
| `SIGNIN_MODE` | `token` (static `ADMIN_TOKEN` + DB API keys) or `none` (local dev) | `oidc` (server-side Authorization Code + PKCE S256 + `HttpOnly` session cookie + RFC 8935 back-channel logout) |
| `ORG_DIRECTORY_MODE` | `default` (single built-in organisation) | `visi` (or custom directory implementing `OrganisationDirectory` with signed membership webhooks and delegated invitations) |

When running with OIDC + an external directory:
- Callback URL: `https://<app-host>/auth/suite/callback`
- Back-channel logout: `https://<app-host>/auth/suite/backchannel-logout`
- Membership webhook: `https://<app-host>/auth/suite/webhooks/membership`

See [`.env.example`](.env.example) for the complete configuration reference.

---

## Local Development

```bash
# Backend (Go 1.24+)
cp .env.example .env
# Set DATABASE_URL and ENCRYPTION_KEY in .env
go run ./cmd/transyt

# Frontend (Node 22+, Vite + React 19 + Astryx)
cd web
npm install
npm run dev
```

Run tests:

```bash
go test -race ./...
cd web && npm run typecheck && npm run build
```

---

## Adding a New Provider

Adding a webhook provider takes **one Go file** and one registry line—no SQL migrations and no route edits:

1. Create `internal/provider/<vendor>.go` implementing `Provider` (and optionally `PayloadValidator`, `RequestPreprocessor`, or `ChallengeHandler`).
2. Register it in [`internal/provider/registry.go`](internal/provider/registry.go).
3. Add signature verification and extraction tests in [`internal/provider/providers_test.go`](internal/provider/providers_test.go).

---

## License

Licensed under the [Apache License 2.0](LICENSE).
