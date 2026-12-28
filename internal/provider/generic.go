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

// GenericProvider supports custom integrations via shared secret headers, Bearer tokens, or ?key=.
type GenericProvider struct{}

var genericSecretHeaders = []string{
	"x-webhook-secret",
	"x-api-key",
	"x-secret",
	"x-signature",
}

func (p *GenericProvider) Name() string     { return "generic" }
func (p *GenericProvider) Category() string { return "Custom" }

func (p *GenericProvider) VerifySignature(_ context.Context, _ []byte, headers map[string]string, secret, secretPrevious string) bool {
	if secret == "" && secretPrevious == "" {
		return false
	}
	matches := func(candidate string) bool {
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

	for _, h := range genericSecretHeaders {
		if matches(headers[h]) {
			return true
		}
	}
	if auth := headers["authorization"]; strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		if matches(auth[7:]) {
			return true
		}
	}
	if verifyURLKey(headers, "key", secret, secretPrevious) {
		return true
	}
	return false
}

func (p *GenericProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	for _, field := range []string{"id", "messageId", "message_id", "eventId", "event_id", "uuid", "_id"} {
		if v := strField(payload, field); v != "" {
			return v
		}
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("gen-%d-%s", time.Now().UnixMilli(), hex.EncodeToString(sum[:8]))
}

func (p *GenericProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	for _, field := range []string{"type", "event", "eventType", "event_type", "action"} {
		if v := strField(payload, field); v != "" {
			return v
		}
	}
	return "generic.webhook"
}

func (p *GenericProvider) NormalizeEventType(_ string) string {
	return ""
}
