package delivery

import "testing"

func TestEvaluateCondition(t *testing.T) {
	env := ConditionEnv{
		EventType:      "charge.failed",
		EventTypeRaw:   "charge.failed",
		Provider:       "stripe",
		AccountSlug:    "billing",
		DeliveryFailed: false,
		Payload: map[string]any{
			"amount": 25000,
			"currency": "usd",
		},
	}

	cases := []struct {
		expr string
		want bool
	}{
		{"", true},
		{`event_type == "charge.failed"`, true},
		{`event_type == "charge.succeeded"`, false},
		{`provider == "stripe" && payload["amount"] > 10000`, true},
		{`event_type startsWith "charge."`, true},
		{`delivery_failed`, false},
		{`!delivery_failed && account_slug == "billing"`, true},
	}

	for _, tc := range cases {
		got, err := EvaluateCondition(tc.expr, env)
		if err != nil {
			t.Fatalf("EvaluateCondition(%q) error: %v", tc.expr, err)
		}
		if got != tc.want {
			t.Errorf("EvaluateCondition(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}
