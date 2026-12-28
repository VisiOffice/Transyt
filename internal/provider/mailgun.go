package provider

import (
	"context"
	"encoding/json"
)

// MailgunProvider verifies Mailgun webhook payloads signed in the JSON body.
type MailgunProvider struct{}

var mailgunEventMap = map[string]string{
	"accepted":       "email.accepted",
	"delivered":      "email.delivered",
	"failed":         "email.failed",
	"rejected":       "email.rejected",
	"opened":         "email.opened",
	"clicked":        "email.clicked",
	"unsubscribed":   "email.unsubscribed",
	"complained":     "email.complaint",
	"stored":         "email.stored",
	"temporary_fail": "email.soft_bounce",
	"permanent_fail": "email.hard_bounce",
}

func (p *MailgunProvider) Name() string     { return "mailgun" }
func (p *MailgunProvider) Category() string { return "Email" }

func (p *MailgunProvider) VerifySignature(_ context.Context, payload []byte, _ map[string]string, secret, secretPrevious string) bool {
	var data map[string]any
	if err := json.Unmarshal(payload, &data); err != nil {
		return false
	}
	sigObj := mapField(data, "signature")
	timestamp := strField(sigObj, "timestamp")
	token := strField(sigObj, "token")
	signature := strField(sigObj, "signature")
	if timestamp == "" || token == "" || signature == "" {
		return false
	}

	msg := []byte(timestamp + token)
	if secret != "" && constantTimeEqual(hmacSHA256Hex(secret, msg), signature) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(hmacSHA256Hex(secretPrevious, msg), signature) {
		return true
	}
	return false
}

func (p *MailgunProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	eventData := mapField(payload, "event-data")
	msgHeaders := mapField(mapField(eventData, "message"), "headers")
	messageID := strField(msgHeaders, "message-id")
	if messageID == "" {
		messageID = strField(eventData, "id")
	}
	if messageID == "" {
		messageID = "unknown"
	}
	ev := strField(eventData, "event")
	if ev == "" {
		ev = "unknown"
	}
	return messageID + ":" + ev
}

func (p *MailgunProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if ev := strField(mapField(payload, "event-data"), "event"); ev != "" {
		return ev
	}
	return "unknown"
}

func (p *MailgunProvider) NormalizeEventType(rawType string) string {
	return mailgunEventMap[rawType]
}
