package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
)

// Provider handles webhook verification, ID extraction, and event classification for a vendor.
type Provider interface {
	Name() string
	Category() string
	VerifySignature(ctx context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool
	ExtractExternalID(payload map[string]any, headers map[string]string) string
	ExtractEventType(payload map[string]any, headers map[string]string) string
	NormalizeEventType(rawType string) string
}

// PayloadValidator is optionally implemented by providers that reject unsupported payload formats
// (for example, Stripe "Thin" webhooks).
type PayloadValidator interface {
	ValidatePayload(payload map[string]any) error
}

// RequestPreprocessor is optionally implemented by providers that merge query parameters into the
// raw payload (for example, Beds24 V1 webhooks).
type RequestPreprocessor interface {
	PreprocessRequest(rawBody []byte, query url.Values) ([]byte, error)
}

// ChallengeHandler is optionally implemented by providers with handshake/subscription confirmation
// flows (for example, Ramp verification challenges and AWS SNS SubscriptionConfirmation).
type ChallengeHandler interface {
	HandleChallenge(ctx context.Context, rawBody []byte, headers map[string]string) (handled bool, status int, response any, err error)
}

func hmacSHA256Hex(secret string, msg []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(msg)
	return hex.EncodeToString(mac.Sum(nil))
}

func hmacSHA256Base64(secret string, msg []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(msg)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func constantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func queryParamFromHeader(headers map[string]string, param string) string {
	origURL := headers["x-original-url"]
	if origURL == "" {
		return ""
	}
	u, err := url.Parse(origURL)
	if err != nil {
		return ""
	}
	return u.Query().Get(param)
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case float64:
		if t == float64(int64(t)) {
			return fmt.Sprintf("%d", int64(t))
		}
		return fmt.Sprintf("%v", t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func mapField(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	v, ok := m[key].(map[string]any)
	if !ok {
		return nil
	}
	return v
}

func verifyURLKey(headers map[string]string, param, secret, secretPrevious string) bool {
	if secret == "" && secretPrevious == "" {
		return false
	}
	key := queryParamFromHeader(headers, param)
	if key == "" {
		return false
	}
	if secret != "" && constantTimeEqual(key, secret) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(key, secretPrevious) {
		return true
	}
	return false
}

func parseKVHeader(header string) map[string][]string {
	out := make(map[string][]string)
	for _, part := range strings.Split(header, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		out[k] = append(out[k], v)
	}
	return out
}
