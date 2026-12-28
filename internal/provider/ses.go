package provider

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/VisiOffice/Transyt/internal/netutil"
)

// SESProvider handles AWS SES and generic AWS SNS notifications with X.509 RSA verification
// and SSRF-safe certificate & SubscriptionConfirmation validation.
type SESProvider struct {
	name       string
	category   string
	httpClient *http.Client

	mu        sync.RWMutex
	certCache map[string]*rsa.PublicKey
}

// NewSESProvider creates an AWS SES or SNS provider instance.
func NewSESProvider(name, category string, httpClient *http.Client) *SESProvider {
	return &SESProvider{
		name:       name,
		category:   category,
		httpClient: httpClient,
		certCache:  make(map[string]*rsa.PublicKey),
	}
}

var sesEventMap = map[string]string{
	"Delivery":          "email.delivered",
	"Send":              "email.sent",
	"Reject":            "email.rejected",
	"Bounce":            "email.bounced",
	"Complaint":         "email.complaint",
	"Open":              "email.opened",
	"Click":             "email.clicked",
	"Rendering Failure": "email.render_failed",
	"DeliveryDelay":     "email.delayed",
}

func (p *SESProvider) Name() string     { return p.name }
func (p *SESProvider) Category() string { return p.category }

// HandleChallenge verifies and confirms authentic AWS SNS SubscriptionConfirmation requests.
func (p *SESProvider) HandleChallenge(ctx context.Context, rawBody []byte, headers map[string]string) (bool, int, any, error) {
	if headers["x-amz-sns-message-type"] != "SubscriptionConfirmation" {
		return false, 0, nil, nil
	}
	var msg map[string]any
	if err := json.Unmarshal(rawBody, &msg); err != nil {
		return true, http.StatusBadRequest, nil, errors.New("invalid sns subscription payload")
	}
	// Verify SNS signature BEFORE fetching SubscribeURL to prevent SSRF/spoofing.
	if err := p.verifySNSMessage(ctx, msg); err != nil {
		return true, http.StatusUnauthorized, nil, fmt.Errorf("invalid sns subscription signature: %w", err)
	}
	subURL := strField(msg, "SubscribeURL")
	if err := netutil.ValidateAWSSNSURL(subURL, false); err != nil {
		return true, http.StatusBadRequest, nil, err
	}
	if p.httpClient == nil {
		return true, http.StatusInternalServerError, nil, errors.New("http client not configured")
	}
	resp, err := netutil.FetchSafe(ctx, p.httpClient, subURL, 64*1024)
	if err != nil {
		return true, http.StatusBadGateway, nil, fmt.Errorf("confirm sns subscription: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return true, http.StatusBadGateway, nil, fmt.Errorf("sns confirmation returned http %d", resp.StatusCode)
	}
	return true, http.StatusOK, map[string]string{"status": "subscription_confirmed"}, nil
}

func (p *SESProvider) VerifySignature(ctx context.Context, payload []byte, _ map[string]string, _, _ string) bool {
	var msg map[string]any
	if err := json.Unmarshal(payload, &msg); err != nil {
		return false
	}
	return p.verifySNSMessage(ctx, msg) == nil
}

func (p *SESProvider) verifySNSMessage(ctx context.Context, msg map[string]any) error {
	certURL := strField(msg, "SigningCertURL")
	if err := netutil.ValidateAWSSNSURL(certURL, true); err != nil {
		return err
	}
	pubKey, err := p.fetchPublicKey(ctx, certURL)
	if err != nil {
		return err
	}

	var stringToSign string
	if strField(msg, "Type") == "Notification" {
		stringToSign = buildSNSString(msg, []string{"Message", "MessageId", "Subject", "Timestamp", "TopicArn", "Type"})
	} else {
		stringToSign = buildSNSString(msg, []string{"Message", "MessageId", "SubscribeURL", "Timestamp", "Token", "TopicArn", "Type"})
	}

	sigBytes, err := base64.StdEncoding.DecodeString(strField(msg, "Signature"))
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}

	// Support SignatureVersion 1 (SHA1) and 2 (SHA256).
	if strField(msg, "SignatureVersion") == "2" {
		digest := sha256.Sum256([]byte(stringToSign))
		return rsa.VerifyPKCS1v15(pubKey, crypto.SHA256, digest[:], sigBytes)
	}
	digest := sha1.Sum([]byte(stringToSign))
	return rsa.VerifyPKCS1v15(pubKey, crypto.SHA1, digest[:], sigBytes)
}

func (p *SESProvider) fetchPublicKey(ctx context.Context, certURL string) (*rsa.PublicKey, error) {
	p.mu.RLock()
	if key, ok := p.certCache[certURL]; ok {
		p.mu.RUnlock()
		return key, nil
	}
	p.mu.RUnlock()

	if p.httpClient == nil {
		return nil, errors.New("http client not configured")
	}
	resp, err := netutil.FetchSafe(ctx, p.httpClient, certURL, 128*1024)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cert fetch returned http %d", resp.StatusCode)
	}
	pemBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("failed to decode certificate PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, err
	}
	rsaPub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("certificate public key is not RSA")
	}

	p.mu.Lock()
	p.certCache[certURL] = rsaPub
	p.mu.Unlock()
	return rsaPub, nil
}

func buildSNSString(msg map[string]any, fields []string) string {
	var b strings.Builder
	for _, f := range fields {
		v, ok := msg[f]
		if !ok || v == nil {
			continue
		}
		s := fmt.Sprintf("%v", v)
		b.WriteString(f)
		b.WriteByte('\n')
		b.WriteString(s)
		b.WriteByte('\n')
	}
	return b.String()
}

func unwrapSNSMessage(payload map[string]any) map[string]any {
	if raw, ok := payload["Message"].(string); ok {
		var inner map[string]any
		if err := json.Unmarshal([]byte(raw), &inner); err == nil {
			return inner
		}
	}
	return payload
}

func (p *SESProvider) ExtractExternalID(payload map[string]any, _ map[string]string) string {
	inner := unwrapSNSMessage(payload)
	msgID := strField(mapField(inner, "mail"), "messageId")
	if msgID == "" {
		msgID = strField(inner, "MessageId")
	}
	if msgID == "" {
		msgID = strField(payload, "MessageId")
	}
	if msgID == "" {
		msgID = "unknown"
	}
	notifType := p.ExtractEventType(payload, nil)
	return msgID + ":" + notifType
}

func (p *SESProvider) ExtractEventType(payload map[string]any, _ map[string]string) string {
	inner := unwrapSNSMessage(payload)
	if t := strField(inner, "notificationType"); t != "" {
		return t
	}
	if t := strField(inner, "eventType"); t != "" {
		return t
	}
	if t := strField(payload, "Type"); t != "" {
		return t
	}
	return "unknown"
}

func (p *SESProvider) NormalizeEventType(rawType string) string {
	return sesEventMap[rawType]
}
