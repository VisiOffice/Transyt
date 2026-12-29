package api

import "testing"

func TestMatchEventTypePatterns(t *testing.T) {
	cases := []struct {
		patterns []string
		ev       string
		want     bool
	}{
		{nil, "invoice.paid", true},
		{[]string{}, "invoice.paid", true},
		{[]string{"*"}, "anything.goes", true},
		{[]string{"invoice.paid"}, "invoice.paid", true},
		{[]string{"invoice.paid"}, "invoice.voided", false},
		{[]string{"invoice.*"}, "invoice.paid", true},
		{[]string{"invoice.*"}, "invoice.line.updated", true},
		{[]string{"invoice.*"}, "payment.created", false},
		{[]string{"contract.signed", "invoice.*"}, "contract.signed", true},
	}
	for _, tc := range cases {
		if got := matchEventTypePatterns(tc.patterns, tc.ev); got != tc.want {
			t.Errorf("matchEventTypePatterns(%v, %q) = %v, want %v", tc.patterns, tc.ev, got, tc.want)
		}
	}
}

func TestMatchSourceFilter(t *testing.T) {
	if !matchSourceFilter("", "visisign") {
		t.Fatal("empty filter should match any source")
	}
	if !matchSourceFilter("*", "visibooks") {
		t.Fatal("* filter should match any source")
	}
	if !matchSourceFilter("VisiSign", "visisign") {
		t.Fatal("case-insensitive exact match failed")
	}
	if matchSourceFilter("visisign", "visibooks") {
		t.Fatal("mismatched source should not match")
	}
}
