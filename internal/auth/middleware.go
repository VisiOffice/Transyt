package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/config"
	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/directory"
)

// Middleware authenticates /api/v1/* requests using Transyt API keys or the configured SignIn mode
// + OrganisationDirectory, guaranteeing every handler receives a verified org-scoped Principal.
type Middleware struct {
	cfg  *config.Config
	pool *pgxpool.Pool
	dir  directory.OrganisationDirectory
}

// NewMiddleware creates the authentication middleware.
func NewMiddleware(cfg *config.Config, pool *pgxpool.Pool, dir directory.OrganisationDirectory) *Middleware {
	return &Middleware{cfg: cfg, pool: pool, dir: dir}
}

// RequireAuth enforces authentication and active organisation entitlement.
func (m *Middleware) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, status, msg := m.authenticate(r)
		if p == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
			return
		}

		// Ensure tenant_settings row exists on first touch.
		if err := ensureTenantSettings(r.Context(), m.pool, p.OrgID, p.OrgName, true); err != nil {
			slog.Warn("ensure tenant settings", "org_id", p.OrgID, "error", err)
		}

		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func (m *Middleware) authenticate(r *http.Request) (*Principal, int, string) {
	// 1. Check Bearer token (Transyt API key or static ADMIN_TOKEN in token mode).
	bearer := extractBearer(r)
	if bearer != "" {
		if m.cfg.SignInMode == "token" && m.cfg.AdminToken != "" && crypto.ConstantTimeEqual(bearer, m.cfg.AdminToken) {
			return &Principal{
				Sub:        "admin",
				Name:       "Admin",
				OrgID:      m.cfg.DefaultOrgID,
				OrgName:    m.cfg.DefaultOrgName,
				Role:       "owner",
				AuthMethod: "admin_token",
			}, 0, ""
		}

		p, status, msg := m.authenticateAPIKey(r.Context(), bearer)
		if p != nil || status == http.StatusForbidden {
			return p, status, msg
		}
		return nil, http.StatusUnauthorized, "invalid api key"
	}

	// 2. X-Admin-Token header in token mode.
	if m.cfg.SignInMode == "token" {
		if tok := r.Header.Get("X-Admin-Token"); tok != "" && m.cfg.AdminToken != "" && crypto.ConstantTimeEqual(tok, m.cfg.AdminToken) {
			return &Principal{
				Sub:        "admin",
				Name:       "Admin",
				OrgID:      m.cfg.DefaultOrgID,
				OrgName:    m.cfg.DefaultOrgName,
				Role:       "owner",
				AuthMethod: "admin_token",
			}, 0, ""
		}
	}

	// 3. Server-side session cookie (OIDC mode).
	if m.cfg.SignInMode == "oidc" {
		c, err := r.Cookie(m.cfg.SessionCookieName)
		if err != nil || c.Value == "" {
			return nil, http.StatusUnauthorized, "authentication required"
		}
		return m.authenticateSession(r.Context(), c.Value)
	}

	// 4. Local dev mode (explicit SIGNIN_MODE=none).
	if m.cfg.SignInMode == "none" {
		return &Principal{
			Sub:        "dev",
			Name:       "Developer",
			OrgID:      m.cfg.DefaultOrgID,
			OrgName:    m.cfg.DefaultOrgName,
			Role:       "owner",
			AuthMethod: "none",
		}, 0, ""
	}

	return nil, http.StatusUnauthorized, "authentication required"
}

func (m *Middleware) authenticateAPIKey(ctx context.Context, rawKey string) (*Principal, int, string) {
	keyHash := crypto.SHA256Hex(rawKey)
	var (
		keyID      uuid.UUID
		orgID      uuid.UUID
		orgName    string
		appEnabled bool
		scopes     []string
		expiresAt  *time.Time
	)
	err := m.pool.QueryRow(ctx, `
		SELECT ak.id, ak.org_id, ts.name, ts.app_enabled, ak.scopes, ak.expires_at
		FROM api_keys ak
		JOIN tenant_settings ts ON ts.org_id = ak.org_id
		WHERE ak.key_hash = $1
	`, keyHash).Scan(&keyID, &orgID, &orgName, &appEnabled, &scopes, &expiresAt)
	if err != nil {
		return nil, http.StatusUnauthorized, "invalid api key"
	}
	if expiresAt != nil && time.Now().UTC().After(*expiresAt) {
		return nil, http.StatusUnauthorized, "api key expired"
	}
	if !appEnabled {
		return nil, http.StatusForbidden, "organisation app is disabled"
	}

	_, _ = m.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = NOW() WHERE id = $1`, keyID)

	return &Principal{
		Sub:        "api_key:" + keyID.String(),
		OrgID:      orgID,
		OrgName:    orgName,
		Role:       "admin",
		AuthMethod: "api_key",
		Scopes:     scopes,
	}, 0, ""
}

func (m *Middleware) authenticateSession(ctx context.Context, sessionID string) (*Principal, int, string) {
	var (
		sub         string
		email       string
		name        string
		activeOrgID uuid.UUID
		expiresAt   time.Time
	)
	err := m.pool.QueryRow(ctx, `
		SELECT sub, email, name, active_org_id, expires_at
		FROM sessions
		WHERE id = $1
	`, sessionID).Scan(&sub, &email, &name, &activeOrgID, &expiresAt)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("lookup session", "error", err)
		}
		return nil, http.StatusUnauthorized, "invalid session"
	}
	if time.Now().UTC().After(expiresAt) {
		_, _ = m.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID)
		return nil, http.StatusUnauthorized, "session expired"
	}

	// Verify current membership and app entitlement from OrganisationDirectory.
	membership, err := m.dir.GetUserOrg(ctx, sub, activeOrgID)
	if err != nil {
		return nil, http.StatusForbidden, "organisation access revoked"
	}
	if !membership.AppEnabled {
		return nil, http.StatusForbidden, "Transyt is disabled for this organisation"
	}

	return &Principal{
		Sub:        sub,
		Email:      email,
		Name:       name,
		OrgID:      membership.OrgID,
		OrgName:    membership.Name,
		Role:       membership.Role,
		AuthMethod: "session",
		SessionID:  sessionID,
	}, 0, ""
}

func extractBearer(r *http.Request) string {
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
