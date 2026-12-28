package provider

import (
	"context"
	"math"
	"strconv"
	"time"
)

const tellerTimestampTolerance = 180 * time.Second

// TellerProvider verifies Teller multi-v1 HMAC-SHA256 webhooks.
type TellerProvider struct{}

var tellerEventMap = map[string]string{
	"enrollment.disconnected":               "enrollment.disconnected",
	"transactions.processed":                "transaction.processed",
	"account.number_verification.processed": "account.verification_completed",
}

func (p *TellerProvider) Name() string     { return "teller" }
func (p *TellerProvider) Category() string { return "Payments" }

func (p *TellerProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["teller-signature"]
	if sigHeader == "" {
		return false
	}
	kv := parseKVHeader(sigHeader)
	tsList := kv["t"]
	sigs := kv["v1"]
	if len(tsList) == 0 || len(sigs) == 0 {
		return false
	}
	timestamp := tsList[0]
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(time.Now().Unix()-ts)) > tellerTimestampTolerance.Seconds() {
		return false
	}

	signed := append([]byte(timestamp+"."), payload...)
	for _, sig := range sigs {
		if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, signed), sig) {
			return true
		}
		if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, signed), sig) {
			return true
		}
	}
	return false
}

func (p *TellerProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	return strField(payload, "id")
}

func (p *TellerProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if t := strField(payload, "type"); t != "" {
		return t
	}
	return "unknown"
}

func (p *TellerProvider) NormalizeEventType(rawType string) string {
	return tellerEventMap[rawType]
}
