package provider

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// WhatConvertsProvider verifies WhatConverts lead webhooks using the ?key= query parameter.
type WhatConvertsProvider struct{}

var whatConvertsEventMap = map[string]string{
	"phone call":      "lead.phone_call",
	"phone":           "lead.phone_call",
	"call":            "lead.phone_call",
	"web form":        "lead.form",
	"form":            "lead.form",
	"form submission": "lead.form",
	"chat":            "lead.chat",
	"email":           "lead.email",
}

func (p *WhatConvertsProvider) Name() string     { return "whatconverts" }
func (p *WhatConvertsProvider) Category() string { return "Analytics" }

func (p *WhatConvertsProvider) VerifySignature(_ context.Context, _ []byte, headers map[string]string, secret, secretPrevious string) bool {
	return verifyURLKey(headers, "key", secret, secretPrevious)
}

func (p *WhatConvertsProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	if id := strField(payload, "lead_id"); id != "" {
		return id
	}
	if id := strField(payload, "id"); id != "" {
		return id
	}
	return fmt.Sprintf("whatconverts_%d", time.Now().UnixMilli())
}

func (p *WhatConvertsProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if t := strField(payload, "lead_type"); t != "" {
		return strings.ToLower(t)
	}
	if t := strField(payload, "type"); t != "" {
		return strings.ToLower(t)
	}
	return "lead"
}

func (p *WhatConvertsProvider) NormalizeEventType(rawType string) string {
	if norm, ok := whatConvertsEventMap[strings.ToLower(rawType)]; ok {
		return norm
	}
	return "lead.other"
}
