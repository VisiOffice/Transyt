package provider

import (
	"context"
	"strings"
)

// VisiBooksProvider verifies VisiBooks webhooks (HMAC-SHA256 sha256=<hex> in X-VisiHub-Signature).
type VisiBooksProvider struct{}

var visiBooksEventMap = map[string]string{
	"books.contact.created":           "contact.created",
	"books.invoice.created":           "invoice.created",
	"books.invoice.posted":            "invoice.posted",
	"books.invoice.voided":            "invoice.voided",
	"books.invoice.paid":              "invoice.paid",
	"books.payment.created":           "payment.created",
	"books.payment.applied":           "payment.applied",
	"books.payment.voided":            "payment.voided",
	"books.bill.posted":               "bill.posted",
	"books.bill.approved_for_payment": "bill.approved_for_payment",
	"books.reconciliation.completed":  "reconciliation.completed",
	"books.reconciliation.invalidated": "reconciliation.invalidated",
	"books.period.closed":             "period.closed",
	"books.period.reopened":           "period.reopened",
}

func (p *VisiBooksProvider) Name() string     { return "visibooks" }
func (p *VisiBooksProvider) Category() string { return "Accounting" }

func (p *VisiBooksProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["x-visihub-signature"]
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

func (p *VisiBooksProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	data := mapField(payload, "data")
	evType := p.ExtractEventType(payload, nil)
	for _, key := range []string{"invoice_id", "payment_id", "bill_id", "contact_id", "reconciliation_id", "period_id"} {
		if id := strField(data, key); id != "" {
			if extID := strField(data, "external_id"); extID != "" {
				return id + ":" + extID + ":" + evType
			}
			return id + ":" + evType
		}
	}
	fallback := strField(data, "external_id")
	if fallback == "" {
		fallback = strField(payload, "timestamp")
	}
	if fallback == "" {
		fallback = "unknown"
	}
	return fallback + ":" + evType
}

func (p *VisiBooksProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if ev := strField(payload, "event"); ev != "" {
		return ev
	}
	return "unknown"
}

func (p *VisiBooksProvider) NormalizeEventType(rawType string) string {
	return visiBooksEventMap[rawType]
}
