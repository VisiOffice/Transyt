package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"math"
	"strconv"
	"strings"
	"time"
)

const svixTimestampTolerance = 300 * time.Second

// ResendProvider verifies Resend webhooks using the Standard Webhooks / Svix scheme (pure stdlib).
type ResendProvider struct{}

var resendEventMap = map[string]string{
	"email.sent":             "email.sent",
	"email.delivered":        "email.delivered",
	"email.delivery_delayed": "email.delayed",
	"email.complained":       "email.complained",
	"email.bounced":          "email.bounced",
	"email.opened":           "email.opened",
	"email.clicked":          "email.clicked",
	"email.received":         "email.received",
	"email.failed":           "email.failed",
	"contact.created":        "contact.created",
	"contact.updated":        "contact.updated",
	"contact.deleted":        "contact.deleted",
	"domain.created":         "domain.created",
	"domain.updated":         "domain.updated",
	"domain.deleted":         "domain.deleted",
}

func (p *ResendProvider) Name() string     { return "resend" }
func (p *ResendProvider) Category() string { return "Email" }

func (p *ResendProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	svixID := headers["svix-id"]
	svixTS := headers["svix-timestamp"]
	svixSig := headers["svix-signature"]
	if svixID == "" || svixTS == "" || svixSig == "" {
		return false
	}

	ts, err := strconv.ParseInt(svixTS, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(time.Now().Unix()-ts)) > svixTimestampTolerance.Seconds() {
		return false
	}

	signed := append([]byte(svixID+"."+svixTS+"."), payload...)
	if secret != "" && verifySvixSecret(signed, svixSig, secret) {
		return true
	}
	if secretPrevious != "" && verifySvixSecret(signed, svixSig, secretPrevious) {
		return true
	}
	return false
}

func verifySvixSecret(signed []byte, sigHeader, secret string) bool {
	rawKey, err := decodeSvixKey(secret)
	if err != nil || len(rawKey) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, rawKey)
	mac.Write(signed)
	expected := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	for _, part := range strings.Fields(sigHeader) {
		version, sig, ok := strings.Cut(part, ",")
		if !ok || version != "v1" {
			continue
		}
		if constantTimeEqual(expected, sig) {
			return true
		}
	}
	return false
}

func decodeSvixKey(secret string) ([]byte, error) {
	trimmed := strings.TrimPrefix(secret, "whsec_")
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(trimmed)
}

func (p *ResendProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	eventType := p.ExtractEventType(payload, nil)
	data := mapField(payload, "data")
	if id := strField(data, "email_id"); id != "" {
		return eventType + ":" + id
	}
	if id := strField(data, "id"); id != "" {
		return eventType + ":" + id
	}
	return eventType + ":" + strField(payload, "created_at")
}

func (p *ResendProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if t := strField(payload, "type"); t != "" {
		return t
	}
	return "unknown"
}

func (p *ResendProvider) NormalizeEventType(rawType string) string {
	return resendEventMap[rawType]
}
