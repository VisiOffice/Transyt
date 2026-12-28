package provider

import (
	"context"
	"math"
	"strconv"
	"time"
)

const visiSignTimestampTolerance = 300 * time.Second

// VisiSignProvider verifies VisiSign webhooks (HMAC-SHA256 in X-VisiSign-Signature).
type VisiSignProvider struct{}

var visiSignEventMap = map[string]string{
	"signature_request.sent":      "signature_request.sent",
	"signature_request.viewed":    "signature_request.viewed",
	"signature_request.signed":    "signature_request.signed",
	"signature_request.declined":  "signature_request.declined",
	"signature_request.completed": "signature_request.completed",
	"signature_request.expired":   "signature_request.expired",
	"signature_request.cancelled": "signature_request.cancelled",
}

func (p *VisiSignProvider) Name() string     { return "visisign" }
func (p *VisiSignProvider) Category() string { return "E-signatures" }

func (p *VisiSignProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["x-visisign-signature"]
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
	if math.Abs(float64(time.Now().Unix()-ts)) > visiSignTimestampTolerance.Seconds() {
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

func (p *VisiSignProvider) ExtractExternalID(payload map[string]any, headers map[string]string) string {
	sr := mapField(payload, "signature_request")
	srID := strField(sr, "id")
	if srID == "" {
		return ""
	}
	evType := headers["x-visisign-event"]
	if evType == "" {
		evType = strField(sr, "status")
	}
	if evType == "" {
		evType = "unknown"
	}
	return srID + ":" + evType
}

func (p *VisiSignProvider) ExtractEventType(payload map[string]any, headers map[string]string) string {
	if ev := headers["x-visisign-event"]; ev != "" {
		return ev
	}
	status := strField(mapField(payload, "signature_request"), "status")
	if status == "" {
		status = "unknown"
	}
	return "signature_request." + status
}

func (p *VisiSignProvider) NormalizeEventType(rawType string) string {
	return visiSignEventMap[rawType]
}
