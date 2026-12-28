package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VisiOffice/Transyt/internal/config"
	"github.com/VisiOffice/Transyt/internal/crypto"
	"github.com/VisiOffice/Transyt/internal/directory"
)

const (
	oidcStateCookieName      = "transyt_oidc_state"
	backchannelLogoutEventID = "http://schemas.openid.net/event/backchannel-logout"
)

// OIDCSignIn implements standard server-side OpenID Connect (code + PKCE S256 + HTTP Basic)
// with Postgres-backed sessions, RFC 8935 back-channel logout, and directory membership webhooks.
type OIDCSignIn struct {
	cfg        *config.Config
	pool       *pgxpool.Pool
	dir        directory.OrganisationDirectory
	httpClient *http.Client

	mu        sync.RWMutex
	discovery *oidcDiscoveryDoc
	jwks      map[string]any // kid -> *rsa.PublicKey or *ecdsa.PublicKey
	jwksAt    time.Time
}

type oidcDiscoveryDoc struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	EndSessionEndpoint    string `json:"end_session_endpoint"`
}

type oidcStateCookie struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	ReturnTo string `json:"r,omitempty"`
}

// NewOIDCSignIn creates a generic OIDC SignIn provider.
func NewOIDCSignIn(cfg *config.Config, pool *pgxpool.Pool, dir directory.OrganisationDirectory, httpClient *http.Client) *OIDCSignIn {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	return &OIDCSignIn{
		cfg:        cfg,
		pool:       pool,
		dir:        dir,
		httpClient: httpClient,
		jwks:       make(map[string]any),
	}
}

func (o *OIDCSignIn) Mode() string { return "oidc" }

// RegisterRoutes mounts the server-side OIDC sign-in, callback, sign-out, back-channel logout,
// and organisation membership webhook routes.
func (o *OIDCSignIn) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/suite/login", o.handleLogin)
	mux.HandleFunc("GET /auth/suite/callback", o.handleCallback)
	mux.HandleFunc("POST /auth/suite/logout", o.handleLogout)
	mux.HandleFunc("GET /auth/suite/logout", o.handleLogout)
	mux.HandleFunc("POST /auth/suite/backchannel-logout", o.handleBackchannelLogout)
	mux.HandleFunc("POST /auth/suite/webhooks/membership", o.handleMembershipWebhook)
}

func (o *OIDCSignIn) handleLogin(w http.ResponseWriter, r *http.Request) {
	doc, err := o.getDiscovery(r.Context())
	if err != nil {
		slog.Error("oidc discovery failed", "error", err)
		http.Error(w, "Identity provider unavailable", http.StatusBadGateway)
		return
	}

	state, err := crypto.RandomToken(24)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	nonce, err := crypto.RandomToken(24)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	verifier, err := crypto.RandomToken(32)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	challengeSum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	returnTo := sanitizeReturnTo(r.URL.Query().Get("return_to"))
	cookiePayload, _ := json.Marshal(oidcStateCookie{
		State:    state,
		Nonce:    nonce,
		Verifier: verifier,
		ReturnTo: returnTo,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookieName,
		Value:    base64.RawURLEncoding.EncodeToString(cookiePayload),
		Path:     "/auth/suite",
		HttpOnly: true,
		Secure:   o.cfg.SessionCookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})

	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", o.cfg.OIDCClientID)
	q.Set("redirect_uri", o.cfg.OIDCRedirectURL)
	q.Set("scope", "openid profile email")
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")

	http.Redirect(w, r, doc.AuthorizationEndpoint+"?"+q.Encode(), http.StatusFound)
}

func (o *OIDCSignIn) handleCallback(w http.ResponseWriter, r *http.Request) {
	if errParam := r.URL.Query().Get("error"); errParam != "" {
		http.Error(w, fmt.Sprintf("Sign-in error: %s", errParam), http.StatusUnauthorized)
		return
	}

	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	if code == "" || state == "" {
		http.Error(w, "Missing authorization code or state", http.StatusBadRequest)
		return
	}

	stateCookie, err := r.Cookie(oidcStateCookieName)
	if err != nil {
		http.Error(w, "Missing OIDC state cookie", http.StatusBadRequest)
		return
	}
	// Clear state cookie immediately.
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookieName,
		Value:    "",
		Path:     "/auth/suite",
		HttpOnly: true,
		Secure:   o.cfg.SessionCookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})

	rawState, err := base64.RawURLEncoding.DecodeString(stateCookie.Value)
	if err != nil {
		http.Error(w, "Invalid OIDC state cookie", http.StatusBadRequest)
		return
	}
	var st oidcStateCookie
	if err := json.Unmarshal(rawState, &st); err != nil || !crypto.ConstantTimeEqual(st.State, state) {
		http.Error(w, "State mismatch", http.StatusUnauthorized)
		return
	}

	// Exchange authorization code using confidential client HTTP Basic auth + PKCE verifier.
	idTokenStr, err := o.exchangeCode(r.Context(), code, st.Verifier)
	if err != nil {
		slog.Error("oidc code exchange failed", "error", err)
		http.Error(w, "Token exchange failed", http.StatusUnauthorized)
		return
	}

	claims, err := o.verifyIDToken(r.Context(), idTokenStr, st.Nonce)
	if err != nil {
		slog.Warn("oidc id_token verification failed", "error", err)
		http.Error(w, "Invalid ID token", http.StatusUnauthorized)
		return
	}

	// Enforce optional app entitlement claim (e.g. visi_apps contains "transyt").
	if o.cfg.OIDCRequiredAppClaim != "" && o.cfg.OIDCRequiredApp != "" {
		if !claimContainsString(claims, o.cfg.OIDCRequiredAppClaim, o.cfg.OIDCRequiredApp) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprintf(w,
				`<!doctype html><html><body style="font-family:sans-serif;max-width:520px;margin:80px auto;padding:20px;">`+
					`<h2>Transyt isn't switched on for your organisation</h2>`+
					`<p>Ask an administrator to enable Transyt in your account settings.</p>`+
					`<p><a href="%s">Manage apps</a></p></body></html>`,
				o.cfg.OIDCAppsAdminURL,
			)
			return
		}
	}

	sub, _ := claims["sub"].(string)
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	if sub == "" {
		http.Error(w, "ID token missing sub", http.StatusUnauthorized)
		return
	}

	// Always refresh organisations on sign-in (important before membership webhooks are wired up).
	o.dir.InvalidateSub(sub)

	// Resolve user's organisations from OrganisationDirectory (not from JWT claims).
	orgs, err := o.dir.ListUserOrgs(r.Context(), sub)
	if err != nil {
		slog.Error("directory lookup failed during callback", "sub", sub, "error", err)
		http.Error(w, "Failed to resolve organisation membership", http.StatusBadGateway)
		return
	}

	var activeOrg *directory.Membership
	for i := range orgs {
		if orgs[i].AppEnabled {
			activeOrg = &orgs[i]
			break
		}
	}
	if activeOrg == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w,
			`<!doctype html><html><body style="font-family:sans-serif;max-width:520px;margin:80px auto;padding:20px;">`+
				`<h2>Transyt isn't switched on for your organisation</h2>`+
				`<p><a href="%s">Manage apps</a></p></body></html>`,
			o.cfg.OIDCAppsAdminURL,
		)
		return
	}

	if err := ensureTenantSettings(r.Context(), o.pool, activeOrg.OrgID, activeOrg.Name, activeOrg.AppEnabled); err != nil {
		slog.Error("ensure tenant settings", "org_id", activeOrg.OrgID, "error", err)
	}

	sessionID, err := crypto.RandomToken(32)
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}
	expiresAt := time.Now().UTC().Add(o.cfg.SessionTTL)

	_, err = o.pool.Exec(r.Context(), `
		INSERT INTO sessions (id, sub, email, name, active_org_id, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, sessionID, sub, email, name, activeOrg.OrgID, expiresAt)
	if err != nil {
		slog.Error("persist session", "error", err)
		http.Error(w, "Failed to create session", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     o.cfg.SessionCookieName,
		Value:    sessionID,
		Path:     "/",
		HttpOnly: true,
		Secure:   o.cfg.SessionCookieSecure,
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
		MaxAge:   int(o.cfg.SessionTTL.Seconds()),
	})

	redirectTarget := st.ReturnTo
	if redirectTarget == "" {
		redirectTarget = "/"
	}
	http.Redirect(w, r, redirectTarget, http.StatusFound)
}

func (o *OIDCSignIn) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(o.cfg.SessionCookieName); err == nil && c.Value != "" {
		_, _ = o.pool.Exec(r.Context(), `DELETE FROM sessions WHERE id = $1`, c.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     o.cfg.SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   o.cfg.SessionCookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})

	signoutURL := o.cfg.OIDCSignoutURL
	if signoutURL == "" {
		signoutURL = o.cfg.OIDCIssuerURL + "/oidc/signout"
	}
	q := url.Values{}
	q.Set("client_id", o.cfg.OIDCClientID)
	q.Set("return_to", o.cfg.AppPublicURL+"/")
	target := signoutURL + "?" + q.Encode()

	if r.Method == http.MethodPost && strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"signout_url": target})
		return
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// handleBackchannelLogout implements RFC 8935 OIDC Back-Channel Logout.
func (o *OIDCSignIn) handleBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form body", http.StatusBadRequest)
		return
	}
	logoutToken := r.FormValue("logout_token")
	if logoutToken == "" {
		http.Error(w, "missing logout_token", http.StatusBadRequest)
		return
	}

	claims, err := o.verifyLogoutToken(r.Context(), logoutToken)
	if err != nil {
		slog.Warn("invalid backchannel logout_token", "error", err)
		http.Error(w, "invalid logout_token", http.StatusBadRequest)
		return
	}

	jti, _ := claims["jti"].(string)
	sub, _ := claims["sub"].(string)
	if jti == "" || sub == "" {
		http.Error(w, "logout_token missing jti or sub", http.StatusBadRequest)
		return
	}

	// Replay cache check using Postgres unique PK on jti.
	tag, err := o.pool.Exec(r.Context(), `
		INSERT INTO oidc_logout_jtis (jti, expires_at)
		VALUES ($1, NOW() + INTERVAL '24 hours')
		ON CONFLICT DO NOTHING
	`, jti)
	if err != nil {
		slog.Error("insert logout jti", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if tag.RowsAffected() == 0 {
		http.Error(w, "logout_token replay detected", http.StatusBadRequest)
		return
	}

	if _, err := o.pool.Exec(r.Context(), `DELETE FROM sessions WHERE sub = $1`, sub); err != nil {
		slog.Error("delete sessions on backchannel logout", "sub", sub, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	o.dir.InvalidateSub(sub)
	slog.Info("completed backchannel logout", "sub", sub)

	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// handleMembershipWebhook processes signed directory webhooks (member.joined, member.left,
// member.role_changed, app.enabled, app.disabled) idempotently.
func (o *OIDCSignIn) handleMembershipWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "failed to read body", http.StatusBadRequest)
		return
	}
	sigHeader := r.Header.Get("Visi-Webhook-Signature")
	ev, err := o.dir.VerifyWebhook(sigHeader, body, time.Now().UTC())
	if err != nil {
		slog.Warn("membership webhook rejected", "error", err)
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	// Dedupe by event id (deliveries are at-least-once).
	tag, err := o.pool.Exec(r.Context(), `
		INSERT INTO membership_webhook_events (event_id, event_type)
		VALUES ($1, $2)
		ON CONFLICT DO NOTHING
	`, ev.EventID, ev.EventType)
	if err != nil {
		slog.Error("dedupe membership webhook", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if tag.RowsAffected() == 0 {
		w.WriteHeader(http.StatusOK)
		return
	}

	switch ev.EventType {
	case "member.left":
		if ev.Sub != "" && ev.OrgID != uuid.Nil {
			_, _ = o.pool.Exec(r.Context(), `DELETE FROM sessions WHERE sub = $1 AND active_org_id = $2`, ev.Sub, ev.OrgID)
			o.dir.InvalidateSub(ev.Sub)
		}
	case "member.joined", "member.role_changed":
		if ev.Sub != "" {
			o.dir.InvalidateSub(ev.Sub)
		}
	case "app.enabled":
		if ev.OrgID != uuid.Nil {
			_ = ensureTenantSettings(r.Context(), o.pool, ev.OrgID, "", true)
			_, _ = o.pool.Exec(r.Context(), `UPDATE tenant_settings SET app_enabled = TRUE, updated_at = NOW() WHERE org_id = $1`, ev.OrgID)
			o.dir.InvalidateOrg(ev.OrgID)
		}
	case "app.disabled":
		if ev.OrgID != uuid.Nil {
			_ = ensureTenantSettings(r.Context(), o.pool, ev.OrgID, "", false)
			_, _ = o.pool.Exec(r.Context(), `UPDATE tenant_settings SET app_enabled = FALSE, updated_at = NOW() WHERE org_id = $1`, ev.OrgID)
			_, _ = o.pool.Exec(r.Context(), `DELETE FROM sessions WHERE active_org_id = $1`, ev.OrgID)
			o.dir.InvalidateOrg(ev.OrgID)
		}
	}

	slog.Info("processed membership webhook", "event_id", ev.EventID, "type", ev.EventType, "org_id", ev.OrgID)
	w.WriteHeader(http.StatusOK)
}

func (o *OIDCSignIn) exchangeCode(ctx context.Context, code, verifier string) (string, error) {
	doc, err := o.getDiscovery(ctx)
	if err != nil {
		return "", err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", o.cfg.OIDCRedirectURL)
	form.Set("code_verifier", verifier)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, doc.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(o.cfg.OIDCClientID, o.cfg.OIDCClientSecret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("token endpoint returned http %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var tokenResp struct {
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", err
	}
	if tokenResp.IDToken == "" {
		return "", errors.New("token response missing id_token")
	}
	return tokenResp.IDToken, nil
}

func (o *OIDCSignIn) verifyIDToken(ctx context.Context, tokenStr, expectedNonce string) (jwt.MapClaims, error) {
	claims, err := o.parseAndVerifyJWT(ctx, tokenStr)
	if err != nil {
		return nil, err
	}
	if expectedNonce != "" {
		gotNonce, _ := claims["nonce"].(string)
		if !crypto.ConstantTimeEqual(gotNonce, expectedNonce) {
			return nil, errors.New("id_token nonce mismatch")
		}
	}
	return claims, nil
}

func (o *OIDCSignIn) verifyLogoutToken(ctx context.Context, tokenStr string) (jwt.MapClaims, error) {
	claims, err := o.parseAndVerifyJWT(ctx, tokenStr)
	if err != nil {
		return nil, err
	}
	// RFC 8935: logout_token MUST NOT contain a nonce claim.
	if _, hasNonce := claims["nonce"]; hasNonce {
		return nil, errors.New("logout_token must not include nonce")
	}
	events, ok := claims["events"].(map[string]any)
	if !ok {
		return nil, errors.New("logout_token missing events claim")
	}
	if _, hasBackchannel := events[backchannelLogoutEventID]; !hasBackchannel {
		return nil, errors.New("logout_token missing backchannel-logout event")
	}
	return claims, nil
}

func (o *OIDCSignIn) parseAndVerifyJWT(ctx context.Context, tokenStr string) (jwt.MapClaims, error) {
	doc, err := o.getDiscovery(ctx)
	if err != nil {
		return nil, err
	}

	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "ES256", "ES384", "ES512"}),
		jwt.WithIssuer(doc.Issuer),
		jwt.WithAudience(o.cfg.OIDCClientID),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(30*time.Second),
	)

	claims := jwt.MapClaims{}
	token, err := parser.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return o.getVerificationKey(ctx, doc.JWKSURI, kid)
	})
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("verify jwt: %w", err)
	}
	return claims, nil
}

func (o *OIDCSignIn) getDiscovery(ctx context.Context) (*oidcDiscoveryDoc, error) {
	o.mu.RLock()
	if o.discovery != nil {
		d := o.discovery
		o.mu.RUnlock()
		return d, nil
	}
	o.mu.RUnlock()

	endpoint := o.cfg.OIDCIssuerURL + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oidc discovery returned http %d", resp.StatusCode)
	}

	var doc oidcDiscoveryDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Issuer == "" {
		doc.Issuer = o.cfg.OIDCIssuerURL
	}
	if doc.JWKSURI == "" {
		doc.JWKSURI = o.cfg.OIDCIssuerURL + "/oidc/jwks"
	}

	o.mu.Lock()
	o.discovery = &doc
	o.mu.Unlock()
	return &doc, nil
}

func (o *OIDCSignIn) getVerificationKey(ctx context.Context, jwksURI, kid string) (any, error) {
	o.mu.RLock()
	if time.Since(o.jwksAt) < 15*time.Minute {
		if k, ok := o.jwks[kid]; ok {
			o.mu.RUnlock()
			return k, nil
		}
		if kid == "" && len(o.jwks) == 1 {
			for _, k := range o.jwks {
				o.mu.RUnlock()
				return k, nil
			}
		}
	}
	o.mu.RUnlock()

	if err := o.refreshJWKS(ctx, jwksURI); err != nil {
		return nil, err
	}

	o.mu.RLock()
	defer o.mu.RUnlock()
	if k, ok := o.jwks[kid]; ok {
		return k, nil
	}
	if kid == "" && len(o.jwks) == 1 {
		for _, k := range o.jwks {
			return k, nil
		}
	}
	return nil, fmt.Errorf("jwks key %q not found", kid)
}

func (o *OIDCSignIn) refreshJWKS(ctx context.Context, jwksURI string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return err
	}
	resp, err := o.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("jwks returned http %d", resp.StatusCode)
	}

	var doc struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&doc); err != nil {
		return err
	}

	parsed := make(map[string]any, len(doc.Keys))
	for _, k := range doc.Keys {
		switch k.Kty {
		case "RSA":
			nBytes, err1 := base64.RawURLEncoding.DecodeString(k.N)
			eBytes, err2 := base64.RawURLEncoding.DecodeString(k.E)
			if err1 != nil || err2 != nil {
				continue
			}
			eVal := 0
			for _, b := range eBytes {
				eVal = (eVal << 8) | int(b)
			}
			parsed[k.Kid] = &rsa.PublicKey{
				N: new(big.Int).SetBytes(nBytes),
				E: eVal,
			}
		case "EC":
			var curve elliptic.Curve
			switch k.Crv {
			case "P-256":
				curve = elliptic.P256()
			case "P-384":
				curve = elliptic.P384()
			case "P-521":
				curve = elliptic.P521()
			default:
				continue
			}
			xBytes, err1 := base64.RawURLEncoding.DecodeString(k.X)
			yBytes, err2 := base64.RawURLEncoding.DecodeString(k.Y)
			if err1 != nil || err2 != nil {
				continue
			}
			parsed[k.Kid] = &ecdsa.PublicKey{
				Curve: curve,
				X:     new(big.Int).SetBytes(xBytes),
				Y:     new(big.Int).SetBytes(yBytes),
			}
		}
	}

	o.mu.Lock()
	o.jwks = parsed
	o.jwksAt = time.Now()
	o.mu.Unlock()
	return nil
}

func claimContainsString(claims jwt.MapClaims, claimName, target string) bool {
	raw, ok := claims[claimName]
	if !ok || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && strings.EqualFold(s, target) {
				return true
			}
		}
	case []string:
		for _, s := range v {
			if strings.EqualFold(s, target) {
				return true
			}
		}
	case string:
		for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
			if strings.EqualFold(part, target) {
				return true
			}
		}
	}
	return false
}

func sanitizeReturnTo(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	return raw
}

func ensureTenantSettings(ctx context.Context, pool *pgxpool.Pool, orgID uuid.UUID, name string, appEnabled bool) error {
	_, err := pool.Exec(ctx, `
		INSERT INTO tenant_settings (org_id, name, app_enabled)
		VALUES ($1, $2, $3)
		ON CONFLICT (org_id) DO UPDATE
		SET name = CASE WHEN EXCLUDED.name <> '' THEN EXCLUDED.name ELSE tenant_settings.name END,
		    updated_at = NOW()
	`, orgID, name, appEnabled)
	return err
}

// TokenSignIn provides static-token authentication for self-hosted deployments.
type TokenSignIn struct{}

func (t *TokenSignIn) Mode() string                  { return "token" }
func (t *TokenSignIn) RegisterRoutes(_ *http.ServeMux) {}

// NoneSignIn disables authentication for local development only.
type NoneSignIn struct{}

func (n *NoneSignIn) Mode() string                  { return "none" }
func (n *NoneSignIn) RegisterRoutes(_ *http.ServeMux) {}

// SwitchActiveOrg updates the active organisation on a server-side session after verifying membership.
func SwitchActiveOrg(ctx context.Context, pool *pgxpool.Pool, dir directory.OrganisationDirectory, sessionID, sub string, newOrgID uuid.UUID) (*directory.Membership, error) {
	membership, err := dir.GetUserOrg(ctx, sub, newOrgID)
	if err != nil {
		return nil, err
	}
	if !membership.AppEnabled {
		return nil, errors.New("app is disabled for target organisation")
	}
	_ = ensureTenantSettings(ctx, pool, membership.OrgID, membership.Name, true)
	tag, err := pool.Exec(ctx, `
		UPDATE sessions SET active_org_id = $1, updated_at = NOW()
		WHERE id = $2 AND sub = $3
	`, newOrgID, sessionID, sub)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, pgx.ErrNoRows
	}
	return membership, nil
}
