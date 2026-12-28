package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/VisiOffice/Transyt/internal/config"
)

func TestOIDCVerifyIDAndLogoutTokens(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	const kid = "test-kid-1"

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/oidc/authorize",
				"token_endpoint":         srv.URL + "/oidc/token",
				"jwks_uri":               srv.URL + "/oidc/jwks",
			})
		case "/oidc/jwks":
			eBytes := big.NewInt(int64(priv.PublicKey.E)).Bytes()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA",
					"kid": kid,
					"n":   base64.RawURLEncoding.EncodeToString(priv.PublicKey.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(eBytes),
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		OIDCIssuerURL:        srv.URL,
		OIDCClientID:         "transyt-client",
		OIDCClientSecret:     "secret",
		OIDCRequiredAppClaim: "visi_apps",
		OIDCRequiredApp:      "transyt",
	}
	oidc := NewOIDCSignIn(cfg, nil, nil, srv.Client())

	// 1. Valid ID token
	idTok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":       srv.URL,
		"aud":       "transyt-client",
		"sub":       "11111111-2222-3333-4444-555555555555",
		"email":     "user@example.com",
		"nonce":     "nonce-123",
		"visi_apps": []string{"transyt", "payvy"},
		"exp":       time.Now().Add(5 * time.Minute).Unix(),
	})
	idTok.Header["kid"] = kid
	signedID, err := idTok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign id token: %v", err)
	}

	claims, err := oidc.verifyIDToken(context.Background(), signedID, "nonce-123")
	if err != nil {
		t.Fatalf("verifyIDToken failed: %v", err)
	}
	if !claimContainsString(claims, "visi_apps", "transyt") {
		t.Fatal("expected visi_apps to contain transyt")
	}
	if _, err := oidc.verifyIDToken(context.Background(), signedID, "wrong-nonce"); err == nil {
		t.Fatal("expected nonce mismatch to fail")
	}

	// 2. Valid RFC 8935 Back-Channel Logout token (must have events, no nonce)
	logoutTok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": srv.URL,
		"aud": "transyt-client",
		"sub": "11111111-2222-3333-4444-555555555555",
		"jti": "jti-abc-1",
		"exp": time.Now().Add(5 * time.Minute).Unix(),
		"events": map[string]any{
			backchannelLogoutEventID: map[string]any{},
		},
	})
	logoutTok.Header["kid"] = kid
	signedLogout, err := logoutTok.SignedString(priv)
	if err != nil {
		t.Fatalf("sign logout token: %v", err)
	}

	if _, err := oidc.verifyLogoutToken(context.Background(), signedLogout); err != nil {
		t.Fatalf("verifyLogoutToken failed: %v", err)
	}

	// Logout token with nonce MUST be rejected per RFC 8935.
	badLogout := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss":   srv.URL,
		"aud":   "transyt-client",
		"sub":   "11111111-2222-3333-4444-555555555555",
		"jti":   "jti-abc-2",
		"nonce": "forbidden",
		"exp":   time.Now().Add(5 * time.Minute).Unix(),
		"events": map[string]any{
			backchannelLogoutEventID: map[string]any{},
		},
	})
	badLogout.Header["kid"] = kid
	signedBad, _ := badLogout.SignedString(priv)
	if _, err := oidc.verifyLogoutToken(context.Background(), signedBad); err == nil {
		t.Fatal("expected logout_token with nonce to be rejected")
	}
}
