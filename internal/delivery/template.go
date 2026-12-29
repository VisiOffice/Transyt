package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/expr-lang/expr"
)

const (
	maxTemplateInputBytes  = 32 * 1024
	maxTemplateOutputBytes = 256 * 1024
)

// TemplateEnv defines the safe, deterministic variables and helpers exposed inside
// destination payload templates ({{ expr }}).
type TemplateEnv struct {
	EventID     string         `expr:"event_id"`
	Provider    string         `expr:"provider"`
	AccountSlug string         `expr:"account_slug"`
	EventType   string         `expr:"event_type"`
	ExternalID  string         `expr:"external_id"`
	ReceivedAt  string         `expr:"received_at"`
	EventURL    string         `expr:"event_url"`
	AlertReason string         `expr:"alert_reason"`
	Payload     map[string]any `expr:"payload"`

	// Deterministic helper functions
	JSON     func(any) string            `expr:"json"`
	Default  func(any, any) any          `expr:"default"`
	Truncate func(any, int) string       `expr:"truncate"`
	Get      func(any, string) any       `expr:"get"`
}

func newTemplateEnv(base TemplateEnv) TemplateEnv {
	if base.Payload == nil {
		base.Payload = map[string]any{}
	}
	base.JSON = func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			return "null"
		}
		return string(b)
	}
	base.Default = func(v, fallback any) any {
		if v == nil {
			return fallback
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			return fallback
		}
		return v
	}
	base.Truncate = func(v any, n int) string {
		if n <= 0 {
			return ""
		}
		s := stringifyTemplateValue(v)
		if len(s) <= n {
			return s
		}
		return s[:n]
	}
	base.Get = func(root any, path string) any {
		cur := root
		for _, seg := range strings.Split(path, ".") {
			seg = strings.TrimSpace(seg)
			if seg == "" {
				continue
			}
			m, ok := cur.(map[string]any)
			if !ok || m == nil {
				return ""
			}
			next, exists := m[seg]
			if !exists || next == nil {
				return ""
			}
			cur = next
		}
		if cur == nil {
			return ""
		}
		return cur
	}
	return base
}

// ValidateTemplate parses and compiles every {{ expr }} block in a destination payload template.
func ValidateTemplate(tmpl string) error {
	if tmpl == "" {
		return nil
	}
	if len(tmpl) > maxTemplateInputBytes {
		return fmt.Errorf("payload template exceeds %d bytes", maxTemplateInputBytes)
	}
	env := newTemplateEnv(TemplateEnv{})
	return walkTemplate(tmpl, func(exprSrc string) (string, error) {
		if strings.TrimSpace(exprSrc) == "" {
			return "", errors.New("empty {{ }} expression in payload template")
		}
		if _, err := expr.Compile(
			exprSrc,
			expr.Env(env),
			expr.DisableBuiltin("fromJSON"),
		); err != nil {
			return "", fmt.Errorf("invalid template expression %q: %w", exprSrc, err)
		}
		return "", nil
	})
}

// RenderTemplate evaluates every {{ expr }} placeholder against env safely and deterministically.
func RenderTemplate(tmpl string, base TemplateEnv) (string, error) {
	if tmpl == "" {
		return "", nil
	}
	if len(tmpl) > maxTemplateInputBytes {
		return "", fmt.Errorf("payload template exceeds %d bytes", maxTemplateInputBytes)
	}
	env := newTemplateEnv(base)
	var out strings.Builder
	out.Grow(len(tmpl) + 64)

	pos := 0
	for pos < len(tmpl) {
		openIdx := strings.Index(tmpl[pos:], "{{")
		if openIdx < 0 {
			out.WriteString(tmpl[pos:])
			break
		}
		out.WriteString(tmpl[pos : pos+openIdx])
		exprStart := pos + openIdx + 2
		closeIdx := strings.Index(tmpl[exprStart:], "}}")
		if closeIdx < 0 {
			return "", errors.New("unclosed {{ in payload template")
		}
		exprSrc := strings.TrimSpace(tmpl[exprStart : exprStart+closeIdx])
		if exprSrc == "" {
			return "", errors.New("empty {{ }} expression in payload template")
		}
		program, err := expr.Compile(
			exprSrc,
			expr.Env(env),
			expr.DisableBuiltin("fromJSON"),
		)
		if err != nil {
			return "", fmt.Errorf("compile template expression %q: %w", exprSrc, err)
		}
		val, err := expr.Run(program, env)
		if err != nil {
			return "", fmt.Errorf("eval template expression %q: %w", exprSrc, err)
		}
		out.WriteString(stringifyTemplateValue(val))
		if out.Len() > maxTemplateOutputBytes {
			return "", fmt.Errorf("rendered payload template exceeds %d bytes", maxTemplateOutputBytes)
		}
		pos = exprStart + closeIdx + 2
	}

	if out.Len() > maxTemplateOutputBytes {
		return "", fmt.Errorf("rendered payload template exceeds %d bytes", maxTemplateOutputBytes)
	}
	return out.String(), nil
}

func walkTemplate(tmpl string, fn func(exprSrc string) (string, error)) error {
	pos := 0
	for pos < len(tmpl) {
		openIdx := strings.Index(tmpl[pos:], "{{")
		if openIdx < 0 {
			return nil
		}
		exprStart := pos + openIdx + 2
		closeIdx := strings.Index(tmpl[exprStart:], "}}")
		if closeIdx < 0 {
			return errors.New("unclosed {{ in payload template")
		}
		exprSrc := strings.TrimSpace(tmpl[exprStart : exprStart+closeIdx])
		if _, err := fn(exprSrc); err != nil {
			return err
		}
		pos = exprStart + closeIdx + 2
	}
	return nil
}

func stringifyTemplateValue(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	case map[string]any, []any:
		b, err := json.Marshal(t)
		if err != nil {
			return ""
		}
		return string(b)
	default:
		return fmt.Sprintf("%v", t)
	}
}
