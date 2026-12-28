package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const customHMACToleranceSeconds = 300

// CustomHMACProvider supports self-hosted or internal webhook senders that sign payloads
// using the standard timestamped HMAC-SHA256 format:
//
//	<Header>: t=<unix_timestamp>,v1=<hex_hmac_sha256>
//	signature = HMAC-SHA256(secret, "<timestamp>.<raw_body>")
//
// Configured via CUSTOM_HMAC_PROVIDERS=name:X-Custom-Signature
type CustomHMACProvider struct {
	name   string
	header string
}

// NewCustomHMACProvider creates a config-driven timestamped HMAC-SHA256 provider.
func NewCustomHMACProvider(name, header string) *CustomHMACProvider {
	return &CustomHMACProvider{
		name:   strings.ToLower(strings.TrimSpace(name)),
		header: strings.ToLower(strings.TrimSpace(header)),
	}
}

func (p *CustomHMACProvider) Name() string     { return p.name }
func (p *CustomHMACProvider) Category() string { return "Custom" }

func (p *CustomHMACProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	if secret == "" && secretPrevious == "" {
		return false
	}
	sigHeader := headers[p.header]
	if sigHeader == "" {
		return false
	}

	kv := parseKVHeader(sigHeader)
	tsList := kv["t"]
	sigs := kv["v1"]
	if len(tsList) == 0 || len(sigs) == 0 {
		return false
	}

	tsStr := tsList[0]
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	if math.Abs(float64(time.Now().Unix()-ts)) > customHMACToleranceSeconds {
		return false
	}

	signed := make([]byte, 0, len(tsStr)+1+len(payload))
	signed = append(signed, tsStr...)
	signed = append(signed, '.')
	signed = append(signed, payload...)

	for _, candidate := range sigs {
		candidate = strings.ToLower(candidate)
		if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, signed), candidate) {
			return true
		}
		if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, signed), candidate) {
			return true
		}
	}
	return false
}

func (p *CustomHMACProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	for _, field := range []string{"id", "event_id", "eventId", "uuid"} {
		if v := strField(payload, field); v != "" {
			return v
		}
	}
	evType := p.ExtractEventType(payload, nil)
	if data := mapField(payload, "data"); data != nil {
		if rid := strField(data, "id"); rid != "" && evType != "" {
			return evType + ":" + rid
		}
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return fmt.Sprintf("%s-%d-%s", p.name, time.Now().UnixMilli(), hex.EncodeToString(sum[:8]))
}

func (p *CustomHMACProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	for _, field := range []string{"type", "event", "event_type", "eventType"} {
		if v := strField(payload, field); v != "" {
			return v
		}
	}
	return "unknown"
}

func (p *CustomHMACProvider) NormalizeEventType(_ string) string {
	return ""
}
