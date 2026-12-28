package netutil

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var blockedPrefixes = mustParsePrefixes([]string{
	"0.0.0.0/8",
	"10.0.0.0/8",
	"100.64.0.0/10",
	"127.0.0.0/8",
	"169.254.0.0/16",
	"172.16.0.0/12",
	"192.0.0.0/24",
	"192.0.2.0/24",
	"192.168.0.0/16",
	"198.18.0.0/15",
	"198.51.100.0/24",
	"203.0.113.0/24",
	"224.0.0.0/4",
	"240.0.0.0/4",
	"::/128",
	"::1/128",
	"fc00::/7",
	"fe80::/10",
	"ff00::/8",
})

var blockedHosts = map[string]struct{}{
	"localhost":                {},
	"localhost.localdomain":    {},
	"metadata.google.internal": {},
	"metadata":                 {},
	"169.254.169.254":          {},
}

func mustParsePrefixes(cidrs []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

// IsPrivateIP returns true if addr falls into any private, loopback, link-local, or reserved range.
func IsPrivateIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return true
	}
	for _, p := range blockedPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ValidateOutboundURL performs upfront validation of a delivery/webhook URL.
// When allowPrivate is false, private hostnames and literal private IPs are rejected.
func ValidateOutboundURL(rawURL string, allowPrivate bool) error {
	if strings.TrimSpace(rawURL) == "" {
		return errors.New("url is empty")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return fmt.Errorf("unsupported url scheme %q (only http/https allowed)", u.Scheme)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("url missing host")
	}
	if allowPrivate {
		return nil
	}
	if _, blocked := blockedHosts[host]; blocked || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("blocked hostname %q", host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if IsPrivateIP(addr) {
			return fmt.Errorf("private ip address %q is not allowed", host)
		}
	}
	return nil
}

// NewSafeHTTPClient returns an http.Client whose dialer enforces SSRF IP filtering at socket
// connect time (protecting against DNS rebinding as well as literal private IPs).
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if !allowPrivate {
		dialer.Control = func(network, address string, c syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return fmt.Errorf("ssrf guard: invalid dial address %q: %w", address, err)
			}
			addr, err := netip.ParseAddr(host)
			if err != nil {
				return fmt.Errorf("ssrf guard: invalid dial ip %q: %w", host, err)
			}
			if IsPrivateIP(addr) {
				return fmt.Errorf("ssrf guard: blocked connection to private ip %s", addr)
			}
			return nil
		}
	}

	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return ValidateOutboundURL(req.URL.String(), allowPrivate)
		},
	}
}

// ValidateAWSSNSURL validates that a URL belongs to an authentic AWS SNS HTTPS endpoint.
func ValidateAWSSNSURL(rawURL string, mustEndWithPEM bool) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("invalid sns url: %w", err)
	}
	if u.Scheme != "https" {
		return errors.New("sns url must use https")
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasPrefix(host, "sns.") || !strings.HasSuffix(host, ".amazonaws.com") {
		return fmt.Errorf("sns url host %q is not an aws sns endpoint", host)
	}
	if mustEndWithPEM && !strings.HasSuffix(u.Path, ".pem") {
		return errors.New("sns cert url must end with .pem")
	}
	return nil
}

// FetchSafe performs an SSRF-protected GET request with a response size cap.
func FetchSafe(ctx context.Context, client *http.Client, rawURL string, maxBytes int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 {
		resp.Body = http.MaxBytesReader(nil, resp.Body, maxBytes)
	}
	return resp, nil
}
