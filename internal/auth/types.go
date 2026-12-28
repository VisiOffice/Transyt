package auth

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
)

// Principal represents the authenticated actor and active organisation on an HTTP request.
type Principal struct {
	Sub        string
	Email      string
	Name       string
	OrgID      uuid.UUID
	OrgName    string
	Role       string
	AuthMethod string   // "session" | "api_key" | "admin_token" | "none"
	Scopes     []string // populated for api_key
	SessionID  string   // populated for session
}

// IsAdmin returns true if the principal has owner or admin role (or full admin token).
func (p *Principal) IsAdmin() bool {
	if p == nil {
		return false
	}
	r := strings.ToLower(p.Role)
	return r == "owner" || r == "admin"
}

// HasScope checks whether an API key has the required scope (sessions/admin tokens always pass).
func (p *Principal) HasScope(scope string) bool {
	if p == nil {
		return false
	}
	if p.AuthMethod != "api_key" {
		return true
	}
	return slices.Contains(p.Scopes, scope) || slices.Contains(p.Scopes, "admin")
}

// SignIn defines the pluggable identity provider interface (OIDC, static admin token, or dev none).
type SignIn interface {
	Mode() string
	RegisterRoutes(mux *http.ServeMux)
}

type ctxKey struct{}

// WithPrincipal attaches a Principal to ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext retrieves the authenticated Principal from ctx.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(*Principal)
	return p, ok && p != nil
}
