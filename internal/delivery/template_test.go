package delivery

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/VisiOffice/Transyt/internal/crypto"
)

func TestRenderTemplateTextAndJSON(t *testing.T) {
	env := TemplateEnv{
		EventID:     "evt-1",
		Provider:    "github",
		AccountSlug: "core",
		EventType:   "pull_request.opened",
		EventURL:    "https://app.transyt.com/events/evt-1",
		Payload: map[string]any{
			"repository": map[string]any{"full_name": "VisiOffice/Transyt"},
			"pull_request": map[string]any{
				"title": "Add outbound events",
			},
		},
	}

	textOut, err := RenderTemplate(
		"[{{ provider }}] {{ get(payload, 'repository.full_name') }} — {{ default(get(payload, 'pull_request.title'), event_type) }} ({{ event_url }})",
		env,
	)
	if err != nil {
		t.Fatalf("render text template failed: %v", err)
	}
	want := "[github] VisiOffice/Transyt — Add outbound events (https://app.transyt.com/events/evt-1)"
	if textOut != want {
		t.Fatalf("got %q, want %q", textOut, want)
	}

	jsonOut, err := RenderTemplate(
		`{"title": {{ json(event_type) }}, "repo": {{ json(get(payload, "repository.full_name")) }}, "missing": {{ json(default(get(payload, "nope.x"), "n/a")) }}}`,
		env,
	)
	if err != nil {
		t.Fatalf("render json template failed: %v", err)
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("invalid json output %q: %v", jsonOut, err)
	}
	if parsed["title"] != "pull_request.opened" || parsed["repo"] != "VisiOffice/Transyt" || parsed["missing"] != "n/a" {
		t.Fatalf("unexpected parsed json: %+v", parsed)
	}
}

func TestValidateTemplateRejectsErrors(t *testing.T) {
	if err := ValidateTemplate("Hello {{ provider }}"); err != nil {
		t.Fatalf("expected valid template, got %v", err)
	}
	if err := ValidateTemplate("Unclosed {{ provider"); err == nil {
		t.Fatal("expected error for unclosed brace")
	}
	if err := ValidateTemplate("Empty {{   }}"); err == nil {
		t.Fatal("expected error for empty expr")
	}
	if err := ValidateTemplate("Bad {{ unknown_var_xyz }}"); err == nil {
		t.Fatal("expected error for unknown variable")
	}
}

func TestStandardWebhookSigning(t *testing.T) {
	sig := crypto.SignStandardWebhook("whsec_dGVzdF9zZWNyZXQ=", "msg_123", "1735413780", []byte(`{"ok":true}`))
	if !strings.HasPrefix(sig, "v1,") || len(sig) < 40 {
		t.Fatalf("unexpected Standard Webhooks signature %q", sig)
	}
}
