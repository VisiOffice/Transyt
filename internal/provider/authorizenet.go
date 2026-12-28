package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"strings"
)

// AuthorizeNetProvider verifies Authorize.net HMAC-SHA512 webhooks.
type AuthorizeNetProvider struct{}

var authorizeNetEventMap = map[string]string{
	"net.authorize.payment.authcapture.created":            "payment.completed",
	"net.authorize.payment.authorization.created":          "payment.authorized",
	"net.authorize.payment.capture.created":                "payment.captured",
	"net.authorize.payment.refund.created":                 "payment.refunded",
	"net.authorize.payment.void.created":                   "payment.voided",
	"net.authorize.payment.priorAuthCapture.created":       "payment.captured",
	"net.authorize.payment.fraud.held":                     "payment.fraud_held",
	"net.authorize.payment.fraud.approved":                 "payment.fraud_approved",
	"net.authorize.payment.fraud.declined":                 "payment.fraud_declined",
	"net.authorize.customer.created":                       "customer.created",
	"net.authorize.customer.updated":                       "customer.updated",
	"net.authorize.customer.deleted":                       "customer.deleted",
	"net.authorize.customer.paymentProfile.created":        "payment_method.created",
	"net.authorize.customer.paymentProfile.updated":        "payment_method.updated",
	"net.authorize.customer.paymentProfile.deleted":        "payment_method.deleted",
	"net.authorize.customer.subscription.created":          "subscription.created",
	"net.authorize.customer.subscription.updated":          "subscription.updated",
	"net.authorize.customer.subscription.cancelled":        "subscription.cancelled",
	"net.authorize.customer.subscription.suspended":        "subscription.suspended",
	"net.authorize.customer.subscription.terminated":       "subscription.terminated",
	"net.authorize.customer.subscription.expiring":         "subscription.expiring",
	"net.authorize.customer.subscription.expired":          "subscription.expired",
	"net.authorize.customer.subscription.failed":           "subscription.failed",
}

func (p *AuthorizeNetProvider) Name() string     { return "authorize_net" }
func (p *AuthorizeNetProvider) Category() string { return "Payments" }

func (p *AuthorizeNetProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["x-anet-signature"]
	if sigHeader == "" {
		return false
	}
	sig := strings.ToLower(strings.TrimPrefix(strings.ToLower(sigHeader), "sha512="))

	if secret != "" && constantTimeEqual(hmacSHA512Hex(secret, payload), sig) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(hmacSHA512Hex(secretPrevious, payload), sig) {
		return true
	}
	return false
}

func hmacSHA512Hex(secret string, msg []byte) string {
	mac := hmac.New(sha512.New, []byte(secret))
	mac.Write(msg)
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *AuthorizeNetProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	return strField(payload, "notificationId")
}

func (p *AuthorizeNetProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if t := strField(payload, "eventType"); t != "" {
		return t
	}
	return "unknown"
}

func (p *AuthorizeNetProvider) NormalizeEventType(rawType string) string {
	return authorizeNetEventMap[rawType]
}
