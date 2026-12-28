package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/provider"
)

var (
	ErrUnknownProvider   = errors.New("unknown provider")
	ErrUnknownAccount    = errors.New("unknown or disabled provider account")
	ErrOrgDisabled       = errors.New("organisation app is disabled")
	ErrInvalidSignature  = errors.New("invalid webhook signature")
	ErrInvalidPayload    = errors.New("invalid webhook payload")
	ErrMissingExternalID = errors.New("could not extract external event id")
)

// Result represents the outcome of an inbound webhook ingestion attempt.
type Result struct {
	EventID          string `json:"event_id,omitempty"`
	Duplicate        bool   `json:"duplicate"`
	ChallengeHandled bool   `json:"-"`
	ChallengeStatus  int    `json:"-"`
	ChallengeBody    any    `json:"-"`
}

// Notifier wakes up the async delivery worker immediately after a new event is persisted.
type Notifier interface {
	Notify()
}

// Service verifies, deduplicates, and persists inbound webhooks fast without blocking on delivery.
type Service struct {
	pool      *pgxpool.Pool
	box       *crypto.Box
	registry  *provider.Registry
	notifier  Notifier
}

// NewService creates a new ingestion service.
func NewService(pool *pgxpool.Pool, box *crypto.Box, registry *provider.Registry, notifier Notifier) *Service {
	return &Service{
		pool:     pool,
		box:      box,
		registry: registry,
		notifier: notifier,
	}
}

type accountRow struct {
	ID                        uuid.UUID
	OrgID                     uuid.UUID
	Provider                  string
	AccountSlug               string
	SigningSecretCurrentEnc   string
	SigningSecretPreviousEnc  string
	SkipSignatureVerification bool
	Enabled                   bool
	AppEnabled                bool
}

// Ingest processes a raw inbound webhook HTTP request.
func (s *Service) Ingest(
	ctx context.Context,
	providerName string,
	accountSlug string,
	rawBody []byte,
	headers map[string]string,
	query url.Values,
) (*Result, error) {
	prov, err := s.registry.Get(providerName)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknownProvider, providerName)
	}

	var acct accountRow
	err = s.pool.QueryRow(ctx, `
		SELECT pa.id, pa.org_id, pa.provider, pa.account_slug,
		       pa.signing_secret_current_enc, pa.signing_secret_previous_enc,
		       pa.skip_signature_verification, pa.enabled, ts.app_enabled
		FROM provider_accounts pa
		JOIN tenant_settings ts ON ts.org_id = pa.org_id
		WHERE pa.provider = $1 AND pa.account_slug = $2
	`, prov.Name(), accountSlug).Scan(
		&acct.ID,
		&acct.OrgID,
		&acct.Provider,
		&acct.AccountSlug,
		&acct.SigningSecretCurrentEnc,
		&acct.SigningSecretPreviousEnc,
		&acct.SkipSignatureVerification,
		&acct.Enabled,
		&acct.AppEnabled,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrUnknownAccount
		}
		return nil, fmt.Errorf("lookup provider account: %w", err)
	}
	if !acct.Enabled {
		return nil, ErrUnknownAccount
	}
	if !acct.AppEnabled {
		return nil, ErrOrgDisabled
	}

	// Normalize headers to lowercase keys.
	lowerHeaders := make(map[string]string, len(headers))
	for k, v := range headers {
		lowerHeaders[strings.ToLower(k)] = v
	}

	// Handle provider-specific handshake challenges (e.g. SNS SubscriptionConfirmation, Ramp challenge).
	if ch, ok := prov.(provider.ChallengeHandler); ok {
		handled, status, respBody, chErr := ch.HandleChallenge(ctx, rawBody, lowerHeaders)
		if chErr != nil {
			return nil, chErr
		}
		if handled {
			return &Result{
				ChallengeHandled: true,
				ChallengeStatus:  status,
				ChallengeBody:    respBody,
			}, nil
		}
	}

	// Optional request preprocessing (e.g. Beds24 V1 query params).
	if pre, ok := prov.(provider.RequestPreprocessor); ok {
		processed, preErr := pre.PreprocessRequest(rawBody, query)
		if preErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidPayload, preErr)
		}
		rawBody = processed
	}

	// Verify webhook signature unless explicitly bypassed.
	if !acct.SkipSignatureVerification {
		secretCurrent, decErr := s.box.Decrypt(acct.SigningSecretCurrentEnc)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt signing secret: %w", decErr)
		}
		secretPrevious, _ := s.box.Decrypt(acct.SigningSecretPreviousEnc)

		if !prov.VerifySignature(ctx, rawBody, lowerHeaders, secretCurrent, secretPrevious) {
			s.storeRejected(ctx, acct, rawBody, lowerHeaders, "Signature verification failed")
			return nil, ErrInvalidSignature
		}
	}

	// Parse payload (JSON first, form-encoded fallback for SignalWire/Twilio).
	payloadMap, payloadJSON := parsePayload(rawBody)

	// Optional payload format validation (e.g. Stripe Thin webhook rejection).
	if validator, ok := prov.(provider.PayloadValidator); ok {
		if valErr := validator.ValidatePayload(payloadMap); valErr != nil {
			s.storeRejected(ctx, acct, rawBody, lowerHeaders, valErr.Error())
			return nil, fmt.Errorf("%w: %v", ErrInvalidPayload, valErr)
		}
	}

	externalID := prov.ExtractExternalID(payloadMap, lowerHeaders)
	if externalID == "" {
		return nil, ErrMissingExternalID
	}
	eventTypeRaw := prov.ExtractEventType(payloadMap, lowerHeaders)
	eventType := prov.NormalizeEventType(eventTypeRaw)

	headersJSON, _ := json.Marshal(redactSensitiveHeaders(lowerHeaders))

	// Atomic dedupe insert: ON CONFLICT DO NOTHING guarantees idempotent ingestion.
	var insertedID uuid.UUID
	err = s.pool.QueryRow(ctx, `
		INSERT INTO events (
			org_id, provider_account_id, provider, account_slug,
			external_id, event_type_raw, event_type,
			payload_raw, headers_raw,
			status, delivery_status, next_delivery_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, 'received', 'pending', NOW())
		ON CONFLICT (provider_account_id, external_id) DO NOTHING
		RETURNING id
	`,
		acct.OrgID, acct.ID, acct.Provider, acct.AccountSlug,
		externalID, eventTypeRaw, eventType,
		payloadJSON, headersJSON,
	).Scan(&insertedID)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			slog.Info("duplicate webhook ignored",
				"provider", acct.Provider,
				"account_slug", acct.AccountSlug,
				"external_id", externalID,
			)
			return &Result{Duplicate: true}, nil
		}
		return nil, fmt.Errorf("insert event: %w", err)
	}

	slog.Info("ingested webhook",
		"event_id", insertedID,
		"provider", acct.Provider,
		"account_slug", acct.AccountSlug,
		"external_id", externalID,
		"event_type", eventTypeRaw,
	)

	// Wake up async delivery worker immediately without blocking the HTTP response.
	if s.notifier != nil {
		s.notifier.Notify()
	}

	return &Result{
		EventID:   insertedID.String(),
		Duplicate: false,
	}, nil
}

func (s *Service) storeRejected(ctx context.Context, acct accountRow, rawBody []byte, headers map[string]string, reason string) {
	_, payloadJSON := parsePayload(rawBody)
	headersJSON, _ := json.Marshal(redactSensitiveHeaders(headers))
	extID := fmt.Sprintf("rejected-%s-%s", time.Now().UTC().Format("20060102150405"), uuid.NewString()[:8])

	_, err := s.pool.Exec(ctx, `
		INSERT INTO events (
			org_id, provider_account_id, provider, account_slug,
			external_id, event_type_raw, event_type,
			payload_raw, headers_raw,
			status, delivery_status, last_error
		)
		VALUES ($1, $2, $3, $4, $5, 'rejected', 'rejected', $6::jsonb, $7::jsonb, 'rejected', 'skipped', $8)
	`, acct.OrgID, acct.ID, acct.Provider, acct.AccountSlug, extID, payloadJSON, headersJSON, reason)
	if err != nil {
		slog.Error("failed to persist rejected event", "error", err)
	}
}

func parsePayload(raw []byte) (map[string]any, []byte) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err == nil && m != nil {
		return m, raw
	}
	if vals, err := url.ParseQuery(string(raw)); err == nil && len(vals) > 0 {
		m = make(map[string]any, len(vals))
		for k, v := range vals {
			if len(v) == 1 {
				m[k] = v[0]
			} else {
				m[k] = v
			}
		}
		b, _ := json.Marshal(m)
		return m, b
	}
	snippet := string(raw)
	if len(snippet) > 1000 {
		snippet = snippet[:1000]
	}
	m = map[string]any{"_raw": snippet}
	b, _ := json.Marshal(m)
	return m, b
}

func redactSensitiveHeaders(headers map[string]string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		switch k {
		case "authorization", "x-webhook-secret", "x-api-key", "x-secret":
			out[k] = "[REDACTED]"
		case "x-original-url":
			if u, err := url.Parse(v); err == nil {
				q := u.Query()
				for _, secretParam := range []string{"key", "token", "secret"} {
					if q.Has(secretParam) {
						q.Set(secretParam, "[REDACTED]")
					}
				}
				u.RawQuery = q.Encode()
				out[k] = u.String()
			} else {
				out[k] = v
			}
		default:
			out[k] = v
		}
	}
	return out
}

// HTTPStatusForError maps ingestion sentinel errors to HTTP status codes.
func HTTPStatusForError(err error) int {
	switch {
	case errors.Is(err, ErrInvalidSignature):
		return http.StatusUnauthorized
	case errors.Is(err, ErrOrgDisabled):
		return http.StatusForbidden
	case errors.Is(err, ErrUnknownProvider), errors.Is(err, ErrUnknownAccount):
		return http.StatusNotFound
	case errors.Is(err, ErrInvalidPayload), errors.Is(err, ErrMissingExternalID):
		return http.StatusBadRequest
	default:
		return http.StatusInternalServerError
	}
}
