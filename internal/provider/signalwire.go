package provider

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/url"
	"sort"
	"strings"
)

// SignalWireProvider verifies SignalWire / Twilio-compatible form webhooks.
type SignalWireProvider struct{}

var signalWireEventMap = map[string]string{
	"received":     "sms.inbound",
	"delivered":    "sms.delivered",
	"sent":         "sms.sent",
	"failed":       "sms.failed",
	"undelivered":  "sms.undelivered",
	"initiated":    "call.initiated",
	"ringing":      "call.ringing",
	"answered":     "call.answered",
	"completed":    "call.completed",
	"busy":         "call.busy",
	"no-answer":    "call.no_answer",
	"fax.received": "fax.inbound",
	"fax.sent":     "fax.sent",
	"fax.failed":   "fax.failed",
}

func (p *SignalWireProvider) Name() string     { return "signalwire" }
func (p *SignalWireProvider) Category() string { return "Communication" }

func (p *SignalWireProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	origURL := headers["x-original-url"]
	sigSW := headers["x-signalwire-signature"]
	sigSW256 := headers["x-signalwire-sha256-signature"]
	sigTW := headers["x-twilio-signature"]
	sigTW256 := headers["x-twilio-sha256-signature"]

	sigSHA1 := sigSW
	if sigSHA1 == "" {
		sigSHA1 = sigTW
	}
	sigSHA256 := sigSW256
	if sigSHA256 == "" {
		sigSHA256 = sigTW256
	}
	if origURL == "" || (sigSHA1 == "" && sigSHA256 == "") {
		return false
	}

	urls := []string{origURL}
	if strings.HasPrefix(origURL, "http://") {
		urls = append(urls, "https://"+strings.TrimPrefix(origURL, "http://"))
	} else if strings.HasPrefix(origURL, "https://") {
		urls = append(urls, "http://"+strings.TrimPrefix(origURL, "https://"))
	}

	params, _ := url.ParseQuery(string(payload))
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var suffix strings.Builder
	for _, k := range keys {
		if vals := params[k]; len(vals) > 0 {
			suffix.WriteString(k)
			suffix.WriteString(vals[0])
		}
	}
	paramSuffix := suffix.String()

	for _, u := range urls {
		msg := []byte(u + paramSuffix)
		if sigSHA256 != "" {
			if secret != "" && constantTimeEqual(hmacSHA256Base64(secret, msg), sigSHA256) {
				return true
			}
			if secretPrevious != "" && constantTimeEqual(hmacSHA256Base64(secretPrevious, msg), sigSHA256) {
				return true
			}
		}
		if sigSHA1 != "" {
			if secret != "" && constantTimeEqual(hmacSHA1Base64(secret, msg), sigSHA1) {
				return true
			}
			if secretPrevious != "" && constantTimeEqual(hmacSHA1Base64(secretPrevious, msg), sigSHA1) {
				return true
			}
		}
	}
	return false
}

func hmacSHA1Base64(secret string, msg []byte) string {
	mac := hmac.New(sha1.New, []byte(secret))
	mac.Write(msg)
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (p *SignalWireProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	if sid := strField(payload, "MessageSid"); sid != "" {
		status := strField(payload, "MessageStatus")
		if status == "" {
			status = strField(payload, "SmsStatus")
		}
		if status != "" {
			return sid + ":" + status
		}
		return sid
	}
	if sid := strField(payload, "CallSid"); sid != "" {
		if status := strField(payload, "CallStatus"); status != "" {
			return sid + ":" + status
		}
		return sid
	}
	if sid := strField(payload, "FaxSid"); sid != "" {
		if status := strField(payload, "FaxStatus"); status != "" {
			return sid + ":" + status
		}
		return sid
	}
	if sid := strField(payload, "Sid"); sid != "" {
		return sid
	}
	return strField(payload, "sid")
}

func (p *SignalWireProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if s := strField(payload, "MessageStatus"); s != "" {
		return s
	}
	if s := strField(payload, "SmsStatus"); s != "" {
		return s
	}
	if s := strField(payload, "CallStatus"); s != "" {
		return s
	}
	if s := strField(payload, "FaxStatus"); s != "" {
		return "fax." + s
	}
	if strField(payload, "From") != "" && strField(payload, "To") != "" {
		if strField(payload, "Body") != "" {
			return "received"
		}
		return "initiated"
	}
	return "unknown"
}

func (p *SignalWireProvider) NormalizeEventType(rawType string) string {
	return signalWireEventMap[rawType]
}
