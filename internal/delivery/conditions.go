package delivery

import (
	"fmt"
	"strings"

	"github.com/expr-lang/expr"
)

// ConditionEnv defines the safe variables exposed to destination routing expressions.
type ConditionEnv struct {
	EventType      string         `expr:"event_type"`
	EventTypeRaw   string         `expr:"event_type_raw"`
	Payload        map[string]any `expr:"payload"`
	Provider       string         `expr:"provider"`
	AccountSlug    string         `expr:"account_slug"`
	DeliveryFailed bool           `expr:"delivery_failed"`
}

// EvaluateCondition compiles and safely evaluates an expr-lang boolean expression.
// Empty conditions always match (return true).
func EvaluateCondition(condition string, env ConditionEnv) (bool, error) {
	trimmed := strings.TrimSpace(condition)
	if trimmed == "" {
		return true, nil
	}
	if env.Payload == nil {
		env.Payload = map[string]any{}
	}

	program, err := expr.Compile(
		trimmed,
		expr.Env(env),
		expr.AsBool(),
		expr.DisableBuiltin("fromJSON"),
	)
	if err != nil {
		return false, fmt.Errorf("compile condition %q: %w", trimmed, err)
	}

	out, err := expr.Run(program, env)
	if err != nil {
		return false, fmt.Errorf("eval condition %q: %w", trimmed, err)
	}
	matched, ok := out.(bool)
	if !ok {
		return false, fmt.Errorf("condition %q did not return a boolean", trimmed)
	}
	return matched, nil
}
