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
