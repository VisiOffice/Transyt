package provider

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

const stripeTimestampTolerance = 300 * time.Second

// StripeProvider verifies Stripe v1 Snapshot webhooks.
type StripeProvider struct{}

var stripeEventMap = map[string]string{
	"charge.succeeded":              "payment.completed",
	"charge.failed":                 "payment.failed",
	"charge.refunded":               "payment.refunded",
	"charge.disputed":               "payment.disputed",
	"invoice.paid":                  "invoice.paid",
	"invoice.payment_failed":        "invoice.payment_failed",
	"invoice.created":               "invoice.created",
	"invoice.finalized":             "invoice.finalized",
	"customer.subscription.created": "subscription.created",
	"customer.subscription.updated": "subscription.updated",
	"customer.subscription.deleted": "subscription.cancelled",
	"customer.subscription.trial_will_end": "subscription.trial_ending",
	"payment_method.attached":       "payment_method.attached",
	"payment_method.detached":       "payment_method.detached",
	"checkout.session.completed":    "checkout.completed",
	"checkout.session.expired":      "checkout.expired",
}

func (p *StripeProvider) Name() string     { return "stripe" }
func (p *StripeProvider) Category() string { return "Payments" }

func (p *StripeProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["stripe-signature"]
	if sigHeader == "" {
		return false
	}
	kv := parseKVHeader(sigHeader)
	tsList := kv["t"]
	v1List := kv["v1"]
	if len(tsList) == 0 || len(v1List) == 0 {
		return false
	}
	timestamp := tsList[0]
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(time.Now().Unix()-ts)) > stripeTimestampTolerance.Seconds() {
		return false
	}

	signed := append([]byte(timestamp+"."), payload...)
	for _, sig := range v1List {
		if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, signed), sig) {
			return true
		}
		if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, signed), sig) {
			return true
		}
	}
	return false
}

func (p *StripeProvider) ValidatePayload(payload map[string]any) error {
	eventType := strField(payload, "type")
	if strings.HasPrefix(eventType, "v1.") || strings.HasPrefix(eventType, "v2.") {
		return errors.New("thin webhook detected: configure Stripe to send Snapshot payloads")
	}
	if _, hasRelated := payload["related_object"]; hasRelated {
		if _, hasData := payload["data"]; !hasData {
			return errors.New("thin webhook format detected: configure Stripe to send Snapshot payloads")
		}
	}
	return nil
}

func (p *StripeProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	return strField(payload, "id")
}

func (p *StripeProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if t := strField(payload, "type"); t != "" {
		return t
	}
	return "unknown"
}

func (p *StripeProvider) NormalizeEventType(rawType string) string {
	return stripeEventMap[rawType]
}
