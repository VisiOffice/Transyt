package provider

import "context"

// RentvineProvider parses Rentvine webhooks. Signature scheme is pending vendor spec;
// configure skip_signature_verification=true on the account until finalized.
type RentvineProvider struct{}

func (p *RentvineProvider) Name() string     { return "rentvine" }
func (p *RentvineProvider) Category() string { return "Property Management" }

func (p *RentvineProvider) VerifySignature(_ context.Context, _ []byte, _ map[string]string, _, _ string) bool {
	return false
}

func (p *RentvineProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	return strField(mapField(payload, "event"), "eventID")
}

func (p *RentvineProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	if ev := mapField(payload, "event"); ev != nil {
		if t := strField(ev, "eventType"); t != "" {
			return t
		}
	}
	if s := strField(payload, "event"); s != "" {
		return s
	}
	return "unknown"
}

func (p *RentvineProvider) NormalizeEventType(_ string) string {
	return ""
}
