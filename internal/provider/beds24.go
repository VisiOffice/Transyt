package provider

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Beds24Provider handles Beds24 V1 (query params) and V2 (JSON) webhooks.
type Beds24Provider struct{}

var beds24EventMap = map[string]string{
	"new":             "booking.created",
	"modified":        "booking.updated",
	"cancelled":       "booking.cancelled",
	"confirmed":       "booking.confirmed",
	"checked_in":      "booking.checked_in",
	"checked_out":     "booking.checked_out",
	"no_show":         "booking.no_show",
	"paid":            "payment.completed",
	"partial_payment": "payment.partial",
	"refunded":        "payment.refunded",
}

func (p *Beds24Provider) Name() string     { return "beds24" }
func (p *Beds24Provider) Category() string { return "Hospitality" }

// PreprocessRequest merges Beds24 V1 query parameters into the JSON payload.
func (p *Beds24Provider) PreprocessRequest(rawBody []byte, query url.Values) ([]byte, error) {
	payload := make(map[string]any)
	if len(rawBody) > 0 {
		if err := json.Unmarshal(rawBody, &payload); err != nil {
			payload = make(map[string]any)
		}
	}
	if bookID := query.Get("bookid"); bookID != "" {
		payload["bookId"] = bookID
	}
	if status := query.Get("status"); status != "" {
		payload["status"] = status
	}
	if len(rawBody) == 0 {
		payload["_received_at"] = strconv.FormatInt(time.Now().Unix(), 10)
	}
	return json.Marshal(payload)
}

func (p *Beds24Provider) VerifySignature(_ context.Context, _ []byte, headers map[string]string, secret, secretPrevious string) bool {
	if secret == "" || strings.EqualFold(secret, "skip") {
		return true
	}
	token := headers["x-beds24-token"]
	if token == "" {
		token = queryParamFromHeader(headers, "token")
	}
	if token == "" {
		return false
	}
	if constantTimeEqual(token, secret) {
		return true
	}
	if secretPrevious != "" && constantTimeEqual(token, secretPrevious) {
		return true
	}
	return false
}

func (p *Beds24Provider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	booking := mapField(payload, "booking")
	bookingID := strField(booking, "id")
	if bookingID == "" {
		bookingID = strField(payload, "bookId")
	}
	if bookingID == "" {
		bookingID = strField(payload, "bookid")
	}
	status := strField(booking, "status")
	if status == "" {
		status = strField(payload, "status")
	}
	if status == "" {
		status = "update"
	}
	ts := strField(payload, "timestamp")
	if ts == "" {
		ts = strField(payload, "_received_at")
	}
	if ts != "" {
		return bookingID + ":" + status + ":" + ts
	}
	return bookingID + ":" + status
}

func (p *Beds24Provider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if s := strField(mapField(payload, "booking"), "status"); s != "" {
		return s
	}
	if s := strField(payload, "status"); s != "" {
		return s
	}
	return "update"
}

func (p *Beds24Provider) NormalizeEventType(rawType string) string {
	return beds24EventMap[rawType]
}
