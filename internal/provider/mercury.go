package provider

import (
	"context"
	"math"
	"strconv"
	"time"
)

const mercuryTimestampTolerance = 300 * time.Second

// MercuryProvider verifies Mercury HMAC-SHA256 webhooks.
type MercuryProvider struct{}

var mercuryEventMap = map[string]string{
	"transaction.created":               "transaction.created",
	"transaction.updated":               "transaction.updated",
	"checkingAccount.balance.updated":   "balance.updated",
	"savingsAccount.balance.updated":    "balance.updated",
	"treasuryAccount.balance.updated":   "balance.updated",
	"investmentAccount.balance.updated": "balance.updated",
	"creditAccount.balance.updated":     "balance.updated",
}

func (p *MercuryProvider) Name() string     { return "mercury" }
func (p *MercuryProvider) Category() string { return "Banking" }

func (p *MercuryProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["mercury-signature"]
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
	if math.Abs(float64(time.Now().Unix()-ts)) > mercuryTimestampTolerance.Seconds() {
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

func (p *MercuryProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	return strField(payload, "id")
}

func (p *MercuryProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	resourceType := strField(payload, "resourceType")
	opType := strField(payload, "operationType")
	if resourceType == "" || opType == "" {
		return "unknown"
	}
	opMap := map[string]string{
		"create": "created",
		"update": "updated",
		"delete": "deleted",
	}
	op := opType
	if mapped, ok := opMap[opType]; ok {
		op = mapped
	}
	switch resourceType {
	case "checkingAccount", "savingsAccount", "treasuryAccount", "investmentAccount", "creditAccount":
		return resourceType + ".balance." + op
	default:
		return resourceType + "." + op
	}
}

func (p *MercuryProvider) NormalizeEventType(rawType string) string {
	return mercuryEventMap[rawType]
}
