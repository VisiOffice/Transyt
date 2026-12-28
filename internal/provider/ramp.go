package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
)

// RampProvider verifies Ramp webhooks and handles Ramp verification challenges.
type RampProvider struct{}

var rampEventMap = map[string]string{
	"transactions.authorized": "transaction.authorized",
	"transactions.cleared":    "transaction.cleared",
	"transactions.declined":   "transaction.declined",
	"TRANSACTION_CREATED":     "transaction.created",
	"TRANSACTION_UPDATED":     "transaction.updated",
	"TRANSACTION_REFUNDED":    "transaction.refunded",
	"USER_CREATED":            "user.created",
	"USER_UPDATED":            "user.updated",
	"USER_INVITED":            "user.invited",
	"USER_DELETED":            "user.deleted",
	"cards.created":           "card.created",
	"cards.activated":         "card.activated",
	"cards.suspended":         "card.suspended",
	"cards.terminated":        "card.terminated",
	"CARD_CREATED":            "card.created",
	"CARD_UPDATED":            "card.updated",
	"CARD_SUSPENDED":          "card.suspended",
	"CARD_TERMINATED":         "card.terminated",
	"LIMIT_CREATED":           "limit.created",
	"LIMIT_UPDATED":           "limit.updated",
	"LIMIT_DELETED":           "limit.deleted",
	"STATEMENT_CREATED":       "statement.created",
	"REIMBURSEMENT_CREATED":   "reimbursement.created",
	"REIMBURSEMENT_UPDATED":   "reimbursement.updated",
	"BILL_CREATED":            "bill.created",
	"BILL_UPDATED":            "bill.updated",
	"BILL_PAID":               "bill.paid",
	"SYNC_COMPLETED":          "accounting.sync_completed",
	"RECEIPT_UPLOADED":        "receipt.uploaded",
	"RECEIPT_MATCHED":         "receipt.matched",
	"webhooks.verification":   "verification",
}

func (p *RampProvider) Name() string     { return "ramp" }
func (p *RampProvider) Category() string { return "Payments" }

func (p *RampProvider) HandleChallenge(_ context.Context, rawBody []byte, _ map[string]string) (bool, int, any, error) {
	var body map[string]any
	if err := json.Unmarshal(rawBody, &body); err != nil {
		return false, 0, nil, nil
	}
	if ch := strField(body, "challenge"); ch != "" {
		return true, http.StatusOK, map[string]string{"challenge": ch}, nil
	}
	return false, 0, nil, nil
}

func (p *RampProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sig := headers["x-ramp-webhook-signature"]
	if sig == "" {
		sig = headers["x-ramp-signature"]
	}
	if sig == "" {
		return false
	}
	if secret != "" && verifyRampHMAC(payload, sig, secret) {
		return true
	}
	if secretPrevious != "" && verifyRampHMAC(payload, sig, secretPrevious) {
		return true
	}
	return false
}

func verifyRampHMAC(payload []byte, sig, secret string) bool {
	if constantTimeEqual(hmacSHA256Hex(secret, payload), sig) {
		return true
	}
	return constantTimeEqual(hmacSHA256Base64(secret, payload), sig)
}

func (p *RampProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	if ch := strField(payload, "challenge"); ch != "" {
		return "challenge_" + ch
	}
	for _, k := range []string{"id", "event_id", "webhook_id"} {
		if v := strField(payload, k); v != "" {
			return v
		}
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func (p *RampProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if strField(payload, "challenge") != "" {
		return "VERIFICATION_CHALLENGE"
	}
	for _, k := range []string{"type", "event_type", "event"} {
		if v := strField(payload, k); v != "" {
			return v
		}
	}
	return "unknown"
}

func (p *RampProvider) NormalizeEventType(rawType string) string {
	return rampEventMap[rawType]
}
