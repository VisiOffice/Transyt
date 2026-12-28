package provider

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"
)

func TestCustomHMACProvider(t *testing.T) {
	p := NewCustomHMACProvider("acme", "X-Acme-Signature")
	if p.Name() != "acme" {
		t.Fatalf("expected name acme, got %q", p.Name())
	}

	payload := []byte(`{"id":"evt_123","type":"message.created","data":{"id":"msg_1"}}`)
	secret := "whsec_test_secret"
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	sig := hmacSHA256Hex(secret, append([]byte(ts+"."), payload...))
	headers := map[string]string{
		"x-acme-signature": fmt.Sprintf("t=%s,v1=%s", ts, sig),
	}

	if !p.VerifySignature(context.Background(), payload, headers, secret, "") {
		t.Fatalf("expected valid signature to pass")
	}
	if !p.VerifySignature(context.Background(), payload, headers, "other_secret", secret) {
		t.Fatalf("expected valid previous secret to pass")
	}
	if p.VerifySignature(context.Background(), payload, headers, "wrong", "") {
		t.Fatalf("expected wrong secret to fail")
	}

	// Expired timestamp must be rejected.
	oldTS := strconv.FormatInt(time.Now().Add(-10*time.Minute).Unix(), 10)
	oldSig := hmacSHA256Hex(secret, append([]byte(oldTS+"."), payload...))
	oldHeaders := map[string]string{
		"x-acme-signature": fmt.Sprintf("t=%s,v1=%s", oldTS, oldSig),
	}
	if p.VerifySignature(context.Background(), payload, oldHeaders, secret, "") {
		t.Fatalf("expected expired timestamp to fail")
	}

	// Extraction checks.
	if got := p.ExtractExternalID(map[string]any{"id": "evt_123"}, nil); got != "evt_123" {
		t.Fatalf("expected evt_123, got %q", got)
	}
	if got := p.ExtractExternalID(map[string]any{"type": "message.created", "data": map[string]any{"id": "msg_9"}}, nil); got != "message.created:msg_9" {
		t.Fatalf("expected message.created:msg_9, got %q", got)
	}
	if got := p.ExtractEventType(map[string]any{"type": "message.created"}, nil); got != "message.created" {
		t.Fatalf("expected message.created, got %q", got)
	}
}
