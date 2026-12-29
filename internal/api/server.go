package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/alerting"
	"github.com/VisiOffice/Transyt/internal/auth"
	"github.com/VisiOffice/Transyt/internal/config"
	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/delivery"
	"github.com/VisiOffice/Transyt/internal/directory"
	"github.com/VisiOffice/Transyt/internal/provider"
)

// Server wires all app/control-plane HTTP routes (app.transyt.com).
type Server struct {
	cfg      *config.Config
	pool     *pgxpool.Pool
	box      *crypto.Box
	registry *provider.Registry
	worker   *delivery.Worker
	monitor  *alerting.Monitor
	dir      directory.OrganisationDirectory
	signIn   auth.SignIn
	authMW   *auth.Middleware
}

// NewServer creates the App & API HTTP server.
func NewServer(
	cfg *config.Config,
	pool *pgxpool.Pool,
	box *crypto.Box,
	registry *provider.Registry,
	worker *delivery.Worker,
	monitor *alerting.Monitor,
	dir directory.OrganisationDirectory,
	signIn auth.SignIn,
) *Server {
	return &Server{
		cfg:      cfg,
		pool:     pool,
		box:      box,
		registry: registry,
		worker:   worker,
		monitor:  monitor,
		dir:      dir,
		signIn:   signIn,
		authMW:   auth.NewMiddleware(cfg, pool, dir),
	}
}

// Handler returns the root http.Handler for app.transyt.com.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health checks
	mux.HandleFunc("GET /up", s.handleUp)
	mux.HandleFunc("GET /health", s.handleHealth)

	// Public supported providers list
	mux.HandleFunc("GET /api/v1/providers", s.handleListProviders)

	// Sign-In routes (/auth/suite/*)
	if s.signIn != nil {
		s.signIn.RegisterRoutes(mux)
	}

	// Authenticated, strictly org-scoped /api/v1/* routes
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/v1/me", s.handleMe)
	apiMux.HandleFunc("POST /api/v1/me/active_organization", s.handleSwitchOrg)

	apiMux.HandleFunc("GET /api/v1/organization", s.handleGetOrganization)
	apiMux.HandleFunc("PATCH /api/v1/organization", s.handleUpdateOrganization)
	apiMux.HandleFunc("GET /api/v1/organization/members", s.handleListOrgMembers)
	apiMux.HandleFunc("POST /api/v1/invitations", s.handleCreateInvitation)

	apiMux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	apiMux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	apiMux.HandleFunc("GET /api/v1/projects/{id}", s.handleGetProject)
	apiMux.HandleFunc("PATCH /api/v1/projects/{id}", s.handleUpdateProject)
	apiMux.HandleFunc("DELETE /api/v1/projects/{id}", s.handleDeleteProject)
	apiMux.HandleFunc("POST /api/v1/projects/{id}/rotate_delivery_secret", s.handleRotateProjectDeliverySecret)
	apiMux.HandleFunc("GET /api/v1/projects/{id}/provider_accounts", s.handleListProjectAccounts)
	apiMux.HandleFunc("POST /api/v1/projects/{id}/provider_accounts", s.handleCreateProjectAccount)

	apiMux.HandleFunc("GET /api/v1/provider_accounts", s.handleListAccounts)
	apiMux.HandleFunc("POST /api/v1/provider_accounts", s.handleCreateAccount)
	apiMux.HandleFunc("GET /api/v1/provider_accounts/{id}", s.handleGetAccount)
	apiMux.HandleFunc("PATCH /api/v1/provider_accounts/{id}", s.handleUpdateAccount)
	apiMux.HandleFunc("DELETE /api/v1/provider_accounts/{id}", s.handleDeleteAccount)
	apiMux.HandleFunc("POST /api/v1/provider_accounts/{id}/rotate_secret", s.handleRotateAccountSecret)
	apiMux.HandleFunc("POST /api/v1/provider_accounts/{id}/rotate_delivery_secret", s.handleRotateAccountDeliverySecret)
	apiMux.HandleFunc("POST /api/v1/provider_accounts/{id}/test_delivery", s.handleTestDelivery)

	apiMux.HandleFunc("GET /api/v1/provider_accounts/{account_id}/destinations", s.handleListDestinations)
	apiMux.HandleFunc("POST /api/v1/provider_accounts/{account_id}/destinations", s.handleCreateDestination)
	apiMux.HandleFunc("GET /api/v1/provider_accounts/{account_id}/destinations/{id}", s.handleGetDestination)
	apiMux.HandleFunc("PATCH /api/v1/provider_accounts/{account_id}/destinations/{id}", s.handleUpdateDestination)
	apiMux.HandleFunc("DELETE /api/v1/provider_accounts/{account_id}/destinations/{id}", s.handleDeleteDestination)
	apiMux.HandleFunc("POST /api/v1/provider_accounts/{account_id}/destinations/{id}/test", s.handleTestDestination)

	apiMux.HandleFunc("GET /api/v1/stats", s.handleStats)

	apiMux.HandleFunc("GET /api/v1/events", s.handleListEvents)
	apiMux.HandleFunc("POST /api/v1/events", s.handlePublishEvent)
	apiMux.HandleFunc("GET /api/v1/events/filters", s.handleEventFilters)
	apiMux.HandleFunc("POST /api/v1/events/replay_failed", s.handleReplayFailedEvents)
	apiMux.HandleFunc("GET /api/v1/events/{id}", s.handleGetEvent)
	apiMux.HandleFunc("POST /api/v1/events/{id}/replay", s.handleReplayEvent)
	apiMux.HandleFunc("POST /api/v1/events/{id}/deliveries/{delivery_id}/replay", s.handleReplayDestinationDelivery)

	apiMux.HandleFunc("GET /api/v1/subscriptions", s.handleListSubscriptions)
	apiMux.HandleFunc("POST /api/v1/subscriptions", s.handleCreateSubscription)
	apiMux.HandleFunc("GET /api/v1/subscriptions/{id}", s.handleGetSubscription)
	apiMux.HandleFunc("PATCH /api/v1/subscriptions/{id}", s.handleUpdateSubscription)
	apiMux.HandleFunc("DELETE /api/v1/subscriptions/{id}", s.handleDeleteSubscription)
	apiMux.HandleFunc("POST /api/v1/subscriptions/{id}/rotate_secret", s.handleRotateSubscriptionSecret)
	apiMux.HandleFunc("POST /api/v1/subscriptions/{id}/test", s.handleTestSubscription)

	apiMux.HandleFunc("GET /api/v1/api_keys", s.handleListAPIKeys)
	apiMux.HandleFunc("POST /api/v1/api_keys", s.handleCreateAPIKey)
	apiMux.HandleFunc("DELETE /api/v1/api_keys/{id}", s.handleDeleteAPIKey)

	apiMux.HandleFunc("GET /api/v1/alert_settings", s.handleGetAlertSettings)
	apiMux.HandleFunc("PATCH /api/v1/alert_settings", s.handleUpdateAlertSettings)
	apiMux.HandleFunc("POST /api/v1/alert_settings/test_slack", s.handleTestSlack)

	mux.Handle("/api/v1/", s.authMW.RequireAuth(apiMux))

	// Optional static SPA hosting for self-hosters (same-origin app.transyt.com).
	if s.cfg.StaticUIDir != "" {
		mux.Handle("/", spaFileServer(s.cfg.StaticUIDir))
	}

	return securityHeaders(mux)
}

func (s *Server) handleUp(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.pool.Ping(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "unhealthy",
			"checks": map[string]string{"database": err.Error()},
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "healthy",
		"signin_mode":   s.cfg.SignInMode,
		"org_directory": s.dir.Name(),
		"checks":        map[string]string{"database": "ok"},
	})
}

func (s *Server) handleListProviders(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":  s.registry.Names(),
		"categories": s.registry.Categories(),
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

func spaFileServer(dir string) http.Handler {
	fs := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
		fullPath := filepath.Join(dir, cleanPath)
		if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
			fs.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// decodeJSON accepts either a flat JSON object or a Rails-style wrapped object (e.g. {"project": {...}}).
func decodeJSON(r *http.Request, wrapperKey string, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("empty request body")
	}
	if wrapperKey != "" {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(raw, &envelope); err == nil {
			if inner, ok := envelope[wrapperKey]; ok && len(inner) > 0 {
				return json.Unmarshal(inner, dst)
			}
		}
	}
	return json.Unmarshal(raw, dst)
}

func parseUUIDParam(r *http.Request, name string) (uuid.UUID, error) {
	return uuid.Parse(r.PathValue(name))
}

func mustPrincipal(r *http.Request) *auth.Principal {
	p, _ := auth.FromContext(r.Context())
	return p
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}
