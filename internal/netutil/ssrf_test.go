package netutil

import (
	"net/netip"
	"testing"
)

func TestIsPrivateIP(t *testing.T) {
	cases := []struct {
		ip      string
		private bool
	}{
		{"127.0.0.1", true},
		{"10.0.0.5", true},
		{"172.16.1.1", true},
		{"192.168.1.10", true},
		{"169.254.169.254", true},
		{"::1", true},
		{"fe80::1", true},
		{"fc00::1", true},
		{"::ffff:127.0.0.1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"2606:4700:4700::1111", false},
	}
	for _, tc := range cases {
		addr := netip.MustParseAddr(tc.ip)
		if got := IsPrivateIP(addr); got != tc.private {
			t.Errorf("IsPrivateIP(%s) = %v, want %v", tc.ip, got, tc.private)
		}
	}
}

func TestValidateOutboundURL(t *testing.T) {
	if err := ValidateOutboundURL("https://example.com/webhooks", false); err != nil {
		t.Fatalf("expected valid public url, got %v", err)
	}
	for _, bad := range []string{
		"http://localhost:8080/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal",
		"file:///etc/passwd",
		"http://metadata.google.internal/computeMetadata",
	} {
		if err := ValidateOutboundURL(bad, false); err == nil {
			t.Errorf("expected %q to be blocked", bad)
		}
	}
}

func TestValidateAWSSNSURL(t *testing.T) {
	if err := ValidateAWSSNSURL("https://sns.us-east-1.amazonaws.com/SimpleNotificationService-123.pem", true); err != nil {
		t.Fatalf("expected valid SNS cert url, got %v", err)
	}
	for _, bad := range []string{
		"http://sns.us-east-1.amazonaws.com/cert.pem",
		"https://sns.evil.com/cert.pem",
		"https://sns.us-east-1.amazonaws.com.evil.com/cert.pem",
		"https://sns.us-east-1.amazonaws.com/not-a-cert.txt",
	} {
		if err := ValidateAWSSNSURL(bad, true); err == nil {
			t.Errorf("expected %q to fail AWS SNS validation", bad)
		}
	}
}
