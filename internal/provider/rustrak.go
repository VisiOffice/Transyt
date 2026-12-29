package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// RustrakProvider supports Rustrak (and Sentry-compatible) error tracking webhooks.
// Accepts Sentry-Hook-Signature (HMAC-SHA256 hex), X-Rustrak-Signature (sha256=<hex> or hex),
// or shared-secret header fallback (X-Webhook-Secret / Authorization: Bearer).
type RustrakProvider struct{}

func (p *RustrakProvider) Name() string     { return "rustrak" }
func (p *RustrakProvider) Category() string { return "Monitoring" }

func (p *RustrakProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	if secret == "" && secretPrevious == "" {
		return false
	}

	// 1. Sentry / Rustrak HMAC-SHA256 signature headers
	for _, h := range []string{"sentry-hook-signature", "x-rustrak-signature"} {
		if raw := strings.TrimSpace(headers[h]); raw != "" {
			sig := strings.ToLower(strings.TrimPrefix(raw, "sha256="))
			if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, payload), sig) {
				return true
			}
			if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, payload), sig) {
				return true
			}
			return false
		}
	}

	// 2. Shared secret header / Bearer token fallback
	matchSecret := func(candidate string) bool {
		if candidate == "" {
			return false
		}
		if secret != "" && constantTimeEqual(candidate, secret) {
			return true
		}
		if secretPrevious != "" && constantTimeEqual(candidate, secretPrevious) {
			return true
		}
		return false
	}

	if matchSecret(headers["x-webhook-secret"]) || matchSecret(headers["x-api-key"]) {
		return true
	}
	if auth := headers["authorization"]; strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if matchSecret(strings.TrimSpace(auth[7:])) {
			return true
		}
	}
	return verifyURLKey(headers, "key", secret, secretPrevious)
}

func (p *RustrakProvider) ExtractExternalID(payload map[string]any, headers map[string]string) string {
	for _, key := range []string{"event_id", "id"} {
		if v := strField(payload, key); v != "" {
			return v
		}
	}
	if data := mapField(payload, "data"); data != nil {
		if ev := mapField(data, "event"); ev != nil {
			if id := strField(ev, "event_id"); id != "" {
				return id
			}
		}
		if issue := mapField(data, "issue"); issue != nil {
			if id := strField(issue, "id"); id != "" {
				action := strField(payload, "action")
				ts := strings.TrimSpace(headers["sentry-hook-timestamp"])
				if ts != "" {
					return fmt.Sprintf("issue:%s:%s:%s", id, action, ts)
				}
				return fmt.Sprintf("issue:%s:%s", id, action)
			}
		}
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("rustrak-%d-%s", time.Now().UnixMilli(), hex.EncodeToString(sum[:8]))
}

func (p *RustrakProvider) ExtractEventType(payload map[string]any, headers map[string]string) string {
	resource := strings.TrimSpace(headers["sentry-hook-resource"])
	action := strings.TrimSpace(strField(payload, "action"))
	if resource != "" && action != "" {
		return resource + "." + action
	}
	if resource != "" {
		return resource
	}
	for _, key := range []string{"event", "type", "action"} {
		if v := strField(payload, key); v != "" {
			return v
		}
	}
	return "rustrak.alert"
}

func (p *RustrakProvider) NormalizeEventType(rawType string) string {
	return rawType
}
