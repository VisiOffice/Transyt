package api

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/ingest"
)

// IngestServer serves the isolated public webhook intake endpoints (ingest.transyt.com).
type IngestServer struct {
	pool         *pgxpool.Pool
	ingestSvc    *ingest.Service
	maxBodyBytes int64
	limiter      *ipRateLimiter
}

// NewIngestServer constructs the dedicated webhook intake HTTP server.
func NewIngestServer(pool *pgxpool.Pool, ingestSvc *ingest.Service, maxBodyBytes int64) *IngestServer {
	if maxBodyBytes <= 0 {
		maxBodyBytes = 10 * 1024 * 1024
	}
	return &IngestServer{
		pool:         pool,
		ingestSvc:    ingestSvc,
		maxBodyBytes: maxBodyBytes,
		limiter:      newIPRateLimiter(500, time.Minute),
	}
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
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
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

	return securityHeaders(mux)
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
