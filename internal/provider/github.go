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

// GitHubProvider verifies GitHub webhooks using X-Hub-Signature-256 (sha256=<hex>).
type GitHubProvider struct{}

func (p *GitHubProvider) Name() string     { return "github" }
func (p *GitHubProvider) Category() string { return "Developer" }

func (p *GitHubProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["x-hub-signature-256"]
	if !strings.HasPrefix(sigHeader, "sha256=") {
		return false
	}
	sig := strings.ToLower(strings.TrimPrefix(sigHeader, "sha256="))
	if sig == "" {
		return false
	}
	if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, payload), sig) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, payload), sig) {
		return true
	}
	return false
}

func (p *GitHubProvider) ExtractExternalID(payload map[string]any, headers map[string]string) string {
	if delivery := strings.TrimSpace(headers["x-github-delivery"]); delivery != "" {
		return delivery
	}
	if hookID := strings.TrimSpace(headers["x-github-hook-id"]); hookID != "" {
		b, _ := json.Marshal(payload)
		sum := sha256.Sum256(b)
		return fmt.Sprintf("gh-%s-%s", hookID, hex.EncodeToString(sum[:8]))
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("gh-%d-%s", time.Now().UnixMilli(), hex.EncodeToString(sum[:8]))
}

func (p *GitHubProvider) ExtractEventType(payload map[string]any, headers map[string]string) string {
	ev := strings.TrimSpace(headers["x-github-event"])
	action := strings.TrimSpace(strField(payload, "action"))
	if ev != "" && action != "" {
		return ev + "." + action
	}
	if ev != "" {
		return ev
	}
	if action != "" {
		return action
	}
	return "github.event"
}

func (p *GitHubProvider) NormalizeEventType(rawType string) string {
	return rawType
}
