package provider

import (
	"context"
	"testing"
)

func TestGitHubProvider(t *testing.T) {
	p := &GitHubProvider{}
	payload := []byte(`{"action":"opened","pull_request":{"id":42}}`)
	secret := "gh_secret_123"
	sig := "sha256=" + hmacSHA256Hex(secret, payload)
	headers := map[string]string{
		"x-hub-signature-256": sig,
		"x-github-delivery":   "72d3162e-cc78-11e3-81ab-4c9367dc0958",
		"x-github-event":      "pull_request",
	}

	if !p.VerifySignature(context.Background(), payload, headers, secret, "") {
		t.Fatal("expected valid GitHub signature to pass")
	}
	if !p.VerifySignature(context.Background(), payload, headers, "rotated", secret) {
		t.Fatal("expected previous secret to pass")
	}
	if p.VerifySignature(context.Background(), payload, headers, "wrong", "") {
		t.Fatal("expected wrong secret to fail")
	}
	if got := p.ExtractExternalID(nil, headers); got != "72d3162e-cc78-11e3-81ab-4c9367dc0958" {
		t.Fatalf("unexpected external ID %q", got)
	}
	if got := p.ExtractEventType(map[string]any{"action": "opened"}, headers); got != "pull_request.opened" {
		t.Fatalf("unexpected event type %q", got)
	}
}

func TestRustrakProvider(t *testing.T) {
	p := &RustrakProvider{}
	payload := []byte(`{"action":"created","data":{"issue":{"id":"ISSUE-27"}}}`)
	secret := "rustrak_hook_secret"
	headers := map[string]string{
		"sentry-hook-signature": hmacSHA256Hex(secret, payload),
		"sentry-hook-resource":  "issue",
		"sentry-hook-timestamp": "1735413780",
	}

	if !p.VerifySignature(context.Background(), payload, headers, secret, "") {
		t.Fatal("expected Sentry-Hook-Signature to pass")
	}
	if p.VerifySignature(context.Background(), payload, headers, "bad", "") {
		t.Fatal("expected wrong secret to fail")
	}

	bearerHeaders := map[string]string{"authorization": "Bearer " + secret}
	if !p.VerifySignature(context.Background(), payload, bearerHeaders, secret, "") {
		t.Fatal("expected Bearer fallback to pass")
	}

	parsed := map[string]any{
		"action": "created",
		"data":   map[string]any{"issue": map[string]any{"id": "ISSUE-27"}},
	}
	if got := p.ExtractEventType(parsed, headers); got != "issue.created" {
		t.Fatalf("unexpected event type %q", got)
	}
	if got := p.ExtractExternalID(parsed, headers); got != "issue:ISSUE-27:created:1735413780" {
		t.Fatalf("unexpected external ID %q", got)
	}
}
