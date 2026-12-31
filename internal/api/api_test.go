package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDecodeJSONFlatAndWrapped(t *testing.T) {
	type payload struct {
		Name string `json:"name"`
	}

	// Wrapped Rails-compatible shape
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"project":{"name":"Billing"}}`))
	var p1 payload
	if err := decodeJSON(req1, "project", &p1); err != nil || p1.Name != "Billing" {
		t.Fatalf("wrapped decode failed: p1=%+v err=%v", p1, err)
	}

	// Flat REST shape
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"name":"Payments"}`))
	var p2 payload
	if err := decodeJSON(req2, "project", &p2); err != nil || p2.Name != "Payments" {
		t.Fatalf("flat decode failed: p2=%+v err=%v", p2, err)
	}
}

func TestReconstructOriginalURL(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/webhooks/crisp/demo?key=abc", nil)
	req.Host = "internal:8081"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Host", "ingest.transyt.com")

	got := reconstructOriginalURL(req)
	want := "https://ingest.transyt.com/webhooks/crisp/demo?key=abc"
	if got != want {
		t.Fatalf("reconstructOriginalURL() = %q, want %q", got, want)
	}
}

func TestIPRateLimiter(t *testing.T) {
	lim := newIPRateLimiter(2, time.Minute)
	if !lim.Allow("1.2.3.4") || !lim.Allow("1.2.3.4") {
		t.Fatal("first two requests should be allowed")
	}
	if lim.Allow("1.2.3.4") {
		t.Fatal("third request should be rate limited")
	}
	if !lim.Allow("5.6.7.8") {
		t.Fatal("other IP should be allowed")
	}
}

func TestIngestLegacyAdminEndpointsAuthAndDisabled(t *testing.T) {
	// Disabled when LEGACY_ADMIN_TOKEN is empty -> returns 404 (not 405).
	disabled := NewIngestServer(nil, nil, 0, "").Handler()
	req404 := httptest.NewRequest(http.MethodPost, "/admin/events/00000000-0000-0000-0000-000000000001/ack", nil)
	rec404 := httptest.NewRecorder()
	disabled.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when legacy admin disabled, got %d", rec404.Code)
	}

	// Enabled -> rejects missing/wrong token with 401.
	enabled := NewIngestServer(nil, nil, 0, "secret-token").Handler()
	req401 := httptest.NewRequest(http.MethodPost, "/admin/events/00000000-0000-0000-0000-000000000001/ack", nil)
	req401.Header.Set("X-Admin-Token", "wrong")
	rec401 := httptest.NewRecorder()
	enabled.ServeHTTP(rec401, req401)
	if rec401.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with bad token, got %d", rec401.Code)
	}

	// Valid token + invalid UUID -> returns 404 before touching DB.
	reqBadID := httptest.NewRequest(http.MethodPost, "/admin/events/not-a-uuid/ack", nil)
	reqBadID.Header.Set("X-Admin-Token", "secret-token")
	recBadID := httptest.NewRecorder()
	enabled.ServeHTTP(recBadID, reqBadID)
	if recBadID.Code != http.StatusNotFound {
		t.Fatalf("expected 404 with invalid UUID and valid token, got %d", recBadID.Code)
	}
}

func TestIngestAcceptsAnyConfiguredAdminToken(t *testing.T) {
	status := func(tokens, sent string) int {
		req := httptest.NewRequest(http.MethodPost, "/admin/events/not-a-uuid/ack", nil)
		req.Header.Set("X-Admin-Token", sent)
		rec := httptest.NewRecorder()
		NewIngestServer(nil, nil, 0, tokens).Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	// A valid token gets past auth and stops at the invalid event ID (404).
	for _, sent := range []string{"old", "quarry", "haven"} {
		if got := status("old, quarry,,haven\n", sent); got != http.StatusNotFound {
			t.Errorf("token %q: got %d, want 404", sent, got)
		}
	}
	for _, sent := range []string{"", ",", "wrong", "old, quarry", "old,quarry"} {
		if got := status("old, quarry,,haven", sent); got != http.StatusUnauthorized {
			t.Errorf("token %q: got %d, want 401", sent, got)
		}
	}
}

func TestIngestAdminDisabledWhenTokenListIsBlank(t *testing.T) {
	if n := len(NewIngestServer(nil, nil, 0, " , ,").legacyAdminTokens); n != 0 {
		t.Fatalf("got %d tokens from a blank list, want 0", n)
	}
}
