package provider

import "context"

// JobberProvider verifies Jobber base64 HMAC-SHA256 webhooks.
type JobberProvider struct{}

var jobberEventMap = map[string]string{
	"CLIENT_CREATE":   "client.created",
	"CLIENT_UPDATE":   "client.updated",
	"CLIENT_DESTROY":  "client.deleted",
	"JOB_CREATE":      "job.created",
	"JOB_UPDATE":      "job.updated",
	"JOB_DESTROY":     "job.deleted",
	"JOB_COMPLETE":    "job.completed",
	"QUOTE_CREATE":    "quote.created",
	"QUOTE_UPDATE":    "quote.updated",
	"QUOTE_DESTROY":   "quote.deleted",
	"QUOTE_APPROVAL":  "quote.approved",
	"INVOICE_CREATE":  "invoice.created",
	"INVOICE_UPDATE":  "invoice.updated",
	"INVOICE_DESTROY": "invoice.deleted",
	"REQUEST_CREATE":  "request.created",
	"REQUEST_UPDATE":  "request.updated",
	"REQUEST_DESTROY": "request.deleted",
	"APP_CONNECT":     "app.connected",
	"APP_DISCONNECT":  "app.disconnected",
}

func (p *JobberProvider) Name() string     { return "jobber" }
func (p *JobberProvider) Category() string { return "Field Services" }

func (p *JobberProvider) VerifySignature(_ context.Context, payload []byte, headers map[string]string, secret, secretPrevious string) bool {
	sig := headers["x-jobber-hmac-sha256"]
	if sig == "" {
		return false
	}
	if secret != "" && constantTimeEqual(hmacSHA256Base64(secret, payload), sig) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(hmacSHA256Base64(secretPrevious, payload), sig) {
		return true
	}
	return false
}

func (p *JobberProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	ev := mapField(mapField(payload, "data"), "webHookEvent")
	topic := strField(ev, "topic")
	accountID := strField(ev, "accountId")
	itemID := strField(ev, "itemId")
	occurredAt := strField(ev, "occurredAt")
	if occurredAt == "" {
		occurredAt = strField(ev, "occuredAt")
	}
	if topic == "" && accountID == "" && itemID == "" {
		return ""
	}
	return topic + ":" + accountID + ":" + itemID + ":" + occurredAt
}

func (p *JobberProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	ev := mapField(mapField(payload, "data"), "webHookEvent")
	if t := strField(ev, "topic"); t != "" {
		return t
	}
	return "unknown"
}

func (p *JobberProvider) NormalizeEventType(rawType string) string {
	return jobberEventMap[rawType]
}
