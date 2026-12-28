package provider

import (
	"context"
	"strings"
)

// LinearProvider verifies Linear webhooks using HMAC-SHA256 in Linear-Signature.
type LinearProvider struct{}

var linearEventMap = map[string]string{
	"Issue":            "issue.updated",
	"IssueComment":     "comment.created",
	"Project":          "project.updated",
	"ProjectUpdate":    "project_update.created",
	"ProjectMilestone": "milestone.updated",
	"Cycle":            "cycle.updated",
	"IssueLabel":       "label.updated",
	"User":             "user.updated",
	"Document":         "document.updated",
	"Customer":         "customer.updated",
	"CustomerNeed":     "customer_need.updated",
	"Initiative":       "initiative.updated",
}

func (p *LinearProvider) Name() string     { return "linear" }
func (p *LinearProvider) Category() string { return "Developer" }

func (p *LinearProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sig := strings.ToLower(headers["linear-signature"])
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

func (p *LinearProvider) ExtractExternalID(payload map[string]any, headers map[string]string) string {
	if delivery := headers["linear-delivery"]; delivery != "" {
		return delivery
	}
	objID := strField(mapField(payload, "data"), "id")
	action := strField(payload, "action")
	ts := strField(payload, "webhookTimestamp")
	if objID != "" && action != "" && ts != "" {
		return objID + ":" + action + ":" + ts
	}
	if objID != "" && ts != "" {
		return objID + ":" + ts
	}
	if objID != "" {
		return objID
	}
	return ts
}

func (p *LinearProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	t := strField(payload, "type")
	action := strField(payload, "action")
	if t != "" && action != "" {
		return t + "." + action
	}
	if t != "" {
		return t
	}
	return "unknown"
}

func (p *LinearProvider) NormalizeEventType(rawType string) string {
	base, _, _ := strings.Cut(rawType, ".")
	if norm, ok := linearEventMap[rawType]; ok {
		return norm
	}
	return linearEventMap[base]
}
