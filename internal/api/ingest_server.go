package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/ingest"
)

// IngestServer serves the isolated public webhook intake endpoints (ingest.transyt.com).
type IngestServer struct {
	pool         *pgxpool.Pool
	ingestSvc    *ingest.Service
	maxBodyBytes int64
	// legacyAdminTokens are all accepted, so each consumer can have its own and be rotated alone.
	legacyAdminTokens []string
	limiter           *ipRateLimiter
}

// NewIngestServer constructs the dedicated webhook intake HTTP server.
// legacyAdminTokens is a comma-separated list; blank entries are ignored.
func NewIngestServer(pool *pgxpool.Pool, ingestSvc *ingest.Service, maxBodyBytes int64, legacyAdminTokens string) *IngestServer {
	if maxBodyBytes <= 0 {
		maxBodyBytes = 10 * 1024 * 1024
	}
	return &IngestServer{
		pool:              pool,
		ingestSvc:         ingestSvc,
		maxBodyBytes:      maxBodyBytes,
		legacyAdminTokens: splitTokens(legacyAdminTokens),
		limiter:           newIPRateLimiter(500, time.Minute),
	}
}

func splitTokens(list string) []string {
	var tokens []string
	for _, tok := range strings.Split(list, ",") {
		if tok = strings.TrimSpace(tok); tok != "" {
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

// Handler returns the http.Handler for ingest.transyt.com.
func (s *IngestServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /up", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		if err := s.pool.Ping(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "healthy"})
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"service":  "transyt-ingest",
			"endpoint": "/webhooks/{provider}/{account_slug}",
		})
	})

	// Single dynamic route for all registered providers (impossible to forget a route).
	mux.HandleFunc("POST /webhooks/{provider}/{account_slug}", s.handleWebhook)
	// SignalWire compatibility sub-routes.
	mux.HandleFunc("POST /webhooks/signalwire/{account_slug}/sms", s.handleSignalWireSub)
	mux.HandleFunc("POST /webhooks/signalwire/{account_slug}/voice", s.handleSignalWireSub)

	// Optional legacy consumer callback endpoints (GET event, POST ack/fail) protected by X-Admin-Token.
	// Remains disabled unless LEGACY_ADMIN_TOKEN is explicitly configured.
	if len(s.legacyAdminTokens) > 0 {
		mux.HandleFunc("GET /admin/events/{id}", s.requireLegacyAdmin(s.handleLegacyGetEvent))
		mux.HandleFunc("POST /admin/events/{id}/ack", s.requireLegacyAdmin(s.handleLegacyAckEvent))
		mux.HandleFunc("POST /admin/events/{id}/fail", s.requireLegacyAdmin(s.handleLegacyFailEvent))
	}

	return securityHeaders(mux)
}

func (s *IngestServer) requireLegacyAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimSpace(r.Header.Get("X-Admin-Token"))
		ok := false
		for _, want := range s.legacyAdminTokens {
			if crypto.ConstantTimeEqual(tok, want) {
				ok = true
			}
		}
		if !ok {
			writeError(w, http.StatusUnauthorized, "Invalid admin token")
			return
		}
		next(w, r)
	}
}

func (s *IngestServer) handleLegacyGetEvent(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}

	var (
		id, provider, accountSlug, externalID, eventTypeRaw, eventType, status, lastError string
		deliveryStatus, deliveryLastError, deliveryResponseBody                           string
		deliveryAttempts                                                                  int
		deliveryResponseCode                                                              *int
		payloadRaw, headersRaw, deliveryHistory                                           []byte
		receivedAt                                                                        time.Time
		processedAt, deliveredAt, nextDeliveryAt                                          *time.Time
	)
	err = s.pool.QueryRow(r.Context(), `
		SELECT id::text, provider, account_slug, external_id, event_type_raw, event_type,
		       status, last_error, payload_raw, headers_raw, received_at, processed_at,
		       delivery_status, delivery_attempts, delivery_last_error, delivered_at,
		       next_delivery_at, delivery_response_code, delivery_response_body, delivery_history
		FROM events
		WHERE id = $1
	`, eventID).Scan(
		&id, &provider, &accountSlug, &externalID, &eventTypeRaw, &eventType,
		&status, &lastError, &payloadRaw, &headersRaw, &receivedAt, &processedAt,
		&deliveryStatus, &deliveryAttempts, &deliveryLastError, &deliveredAt,
		&nextDeliveryAt, &deliveryResponseCode, &deliveryResponseBody, &deliveryHistory,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to load event")
		return
	}

	var payloadObj any
	_ = json.Unmarshal(payloadRaw, &payloadObj)
	var headersObj any
	_ = json.Unmarshal(headersRaw, &headersObj)
	var historyObj any
	if len(deliveryHistory) > 0 {
		_ = json.Unmarshal(deliveryHistory, &historyObj)
	}
	if historyObj == nil {
		historyObj = []any{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":                     id,
		"provider":               provider,
		"app_key":                accountSlug,
		"account_slug":           accountSlug,
		"external_id":            externalID,
		"event_type_raw":         eventTypeRaw,
		"event_type":             eventType,
		"status":                 status,
		"attempts":               deliveryAttempts,
		"last_error":             lastError,
		"payload_raw":            payloadObj,
		"headers_raw":            headersObj,
		"received_at":            receivedAt.UTC().Format(time.RFC3339),
		"processed_at":           processedAt,
		"delivery_status":        deliveryStatus,
		"delivery_attempts":      deliveryAttempts,
		"delivery_last_error":    deliveryLastError,
		"delivered_at":           deliveredAt,
		"next_delivery_at":       nextDeliveryAt,
		"delivery_response_code": deliveryResponseCode,
		"delivery_response_body": deliveryResponseBody,
		"delivery_history":       historyObj,
	})
}

func (s *IngestServer) handleLegacyAckEvent(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		UPDATE events
		SET status = 'processed',
		    processed_at = NOW(),
		    updated_at = NOW()
		WHERE id = $1
	`, eventID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to acknowledge event")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "acknowledged",
		"event_id": eventID.String(),
	})
}

func (s *IngestServer) handleLegacyFailEvent(w http.ResponseWriter, r *http.Request) {
	eventID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}

	errMsg := r.URL.Query().Get("error")
	dead := strings.EqualFold(r.URL.Query().Get("dead"), "true") || r.URL.Query().Get("dead") == "1"

	if r.Body != nil {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if len(strings.TrimSpace(string(raw))) > 0 {
			var body struct {
				Error string `json:"error"`
				Dead  *bool  `json:"dead"`
			}
			if json.Unmarshal(raw, &body) == nil {
				if body.Error != "" {
					errMsg = body.Error
				}
				if body.Dead != nil {
					dead = *body.Dead
				}
			}
		}
	}

	newStatus := "failed"
	if dead {
		newStatus = "dead"
	}

	tag, err := s.pool.Exec(r.Context(), `
		UPDATE events
		SET status = $2,
		    last_error = $3,
		    updated_at = NOW()
		WHERE id = $1
	`, eventID, newStatus, errMsg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to update event status")
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, http.StatusNotFound, "Event not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "failed",
		"event_id": eventID.String(),
		"dead":     dead,
	})
}

func (s *IngestServer) handleSignalWireSub(w http.ResponseWriter, r *http.Request) {
	s.ingestRequest(w, r, "signalwire", r.PathValue("account_slug"))
}

func (s *IngestServer) handleWebhook(w http.ResponseWriter, r *http.Request) {
	s.ingestRequest(w, r, r.PathValue("provider"), r.PathValue("account_slug"))
}

func (s *IngestServer) ingestRequest(w http.ResponseWriter, r *http.Request, providerName, accountSlug string) {
	clientIP := clientIPFromRequest(r)
	if !s.limiter.Allow(clientIP) {
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusTooManyRequests, "rate limit exceeded")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if err.Error() == "http: request body too large" || maxErr != nil {
			writeError(w, http.StatusRequestEntityTooLarge, "webhook payload too large")
			return
		}
		writeError(w, http.StatusBadRequest, "failed to read webhook payload")
		return
	}

	headers := make(map[string]string, len(r.Header)+1)
	for k, vals := range r.Header {
		if len(vals) > 0 {
			headers[strings.ToLower(k)] = vals[0]
		}
	}
	headers["x-original-url"] = reconstructOriginalURL(r)

	res, err := s.ingestSvc.Ingest(r.Context(), providerName, accountSlug, rawBody, headers, r.URL.Query())
	if err != nil {
		writeError(w, ingest.HTTPStatusForError(err), err.Error())
		return
	}
	if res.ChallengeHandled {
		status := res.ChallengeStatus
		if status == 0 {
			status = http.StatusOK
		}
		writeJSON(w, status, res.ChallengeBody)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"duplicate": res.Duplicate,
		"event_id":  res.EventID,
	})
}

func reconstructOriginalURL(r *http.Request) string {
	scheme := "https"
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = strings.Split(proto, ",")[0]
	} else if r.TLS == nil {
		scheme = "http"
	}
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	return fmt.Sprintf("%s://%s%s", strings.TrimSpace(scheme), strings.TrimSpace(host), r.URL.RequestURI())
}

func clientIPFromRequest(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

type ipRateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string][]time.Time
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		limit:   limit,
		window:  window,
		buckets: make(map[string][]time.Time),
	}
}

func (l *ipRateLimiter) Allow(key string) bool {
	now := time.Now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()

	hits := l.buckets[key]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= l.limit {
		l.buckets[key] = kept
		return false
	}
	l.buckets[key] = append(kept, now)
	return true
}
