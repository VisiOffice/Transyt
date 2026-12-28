package provider

import "context"

// CrispProvider verifies Crisp Website Hooks using the ?key= query parameter.
type CrispProvider struct{}

var crispEventMap = map[string]string{
	"message:send":              "chat.message",
	"message:received":          "chat.message_received",
	"message:compose:send":      "chat.typing",
	"message:compose:receive":   "chat.typing_received",
	"session:set_email":         "chat.email_set",
	"session:set_phone":         "chat.phone_set",
	"session:set_data":          "chat.data_set",
	"session:set_segments":      "chat.segments_set",
	"session:sync:pages":        "chat.pages_synced",
	"session:sync:geolocation":  "chat.geolocation_synced",
	"session:sync:capabilities": "chat.capabilities_synced",
}

func (p *CrispProvider) Name() string     { return "crisp" }
func (p *CrispProvider) Category() string { return "Communication" }

func (p *CrispProvider) VerifySignature(_ context.Context, _ []byte, headers map[string]string, secret, secretPrevious string) bool {
	return verifyURLKey(headers, "key", secret, secretPrevious)
}

func (p *CrispProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	data := mapField(payload, "data")
	sessionID := strField(data, "session_id")
	if sessionID == "" {
		sessionID = "unknown"
	}
	if fp := strField(data, "fingerprint"); fp != "" {
		return sessionID + ":" + fp
	}
	ts := strField(data, "timestamp")
	if ts == "" {
		ts = strField(payload, "timestamp")
	}
	if ts == "" {
		ts = "unknown"
	}
	ev := p.ExtractEventType(payload, nil)
	return sessionID + ":" + ev + ":" + ts
}

func (p *CrispProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if ev := strField(payload, "event"); ev != "" {
		return ev
	}
	return "unknown"
}

func (p *CrispProvider) NormalizeEventType(rawType string) string {
	return crispEventMap[rawType]
}
