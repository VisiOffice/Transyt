package provider

import "context"

// LobProvider verifies Lob webhooks (both separate-header and combined formats).
type LobProvider struct{}

var lobEventMap = map[string]string{
	"letter.created":             "mail.created",
	"letter.rendered_pdf":        "mail.rendered",
	"letter.rendered_thumbnails": "mail.thumbnails_ready",
	"letter.deleted":             "mail.deleted",
	"letter.mailed":              "mail.mailed",
	"letter.in_transit":          "mail.in_transit",
	"letter.in_local_area":       "mail.in_local_area",
	"letter.processed_for_delivery": "mail.out_for_delivery",
	"letter.delivered":           "mail.delivered",
	"letter.re-routed":           "mail.rerouted",
	"letter.returned_to_sender":  "mail.returned",
	"letter.certified.mailed":    "mail.certified_mailed",
	"letter.certified.in_transit": "mail.certified_in_transit",
	"letter.certified.delivered": "mail.certified_delivered",
	"postcard.created":           "postcard.created",
	"postcard.rendered_pdf":      "postcard.rendered",
	"postcard.mailed":            "postcard.mailed",
	"postcard.delivered":         "postcard.delivered",
	"check.created":              "check.created",
	"check.mailed":               "check.mailed",
	"check.delivered":            "check.delivered",
}

func (p *LobProvider) Name() string     { return "lob" }
func (p *LobProvider) Category() string { return "Mail" }

func (p *LobProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sigHeader := headers["lob-signature"]
	if sigHeader == "" {
		return false
	}

	var timestamp, signature string
	if tsHeader, ok := headers["lob-signature-timestamp"]; ok && tsHeader != "" {
		timestamp = tsHeader
		signature = sigHeader
	} else {
		kv := parseKVHeader(sigHeader)
		if len(kv["t"]) > 0 {
			timestamp = kv["t"][0]
		}
		if len(kv["s"]) > 0 {
			signature = kv["s"][0]
		}
	}
	if timestamp == "" || signature == "" {
		return false
	}

	signed := append([]byte(timestamp+"."), payload...)
	if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, signed), signature) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, signed), signature) {
		return true
	}
	return false
}

func (p *LobProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	typeID := p.ExtractEventType(payload, nil)
	resourceID := strField(mapField(payload, "body"), "id")
	if resourceID == "" {
		resourceID = "unknown"
	}
	return resourceID + ":" + typeID
}

func (p *LobProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if et := mapField(payload, "event_type"); et != nil {
		if id := strField(et, "id"); id != "" {
			return id
		}
	}
	if s := strField(payload, "event_type"); s != "" {
		return s
	}
	return "unknown"
}

func (p *LobProvider) NormalizeEventType(rawType string) string {
	return lobEventMap[rawType]
}
