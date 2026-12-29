package provider

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRegistryContainsAllPublicProviders(t *testing.T) {
	reg := NewRegistry(http.DefaultClient)
	want := []string{
		"authorize_net", "beds24", "crisp", "generic", "github",
		"jobber", "linear", "lob", "mailgun", "mercury",
		"ramp", "rentvine", "resend", "rustrak", "ses",
		"signalwire", "sns", "stripe", "teller", "visibooks",
		"visisign", "whatconverts",
	}
	got := reg.Names()
	if len(got) != len(want) {
		t.Fatalf("got %d providers (%v), want %d (%v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("provider[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestStripeProvider(t *testing.T) {
	p := &StripeProvider{}
	ctx := context.Background()
	body := []byte(`{"id":"evt_123","type":"charge.succeeded","data":{"object":{}}}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	secret := "whsec_current"
	prev := "whsec_previous"

	sig := hmacSHA256Hex(secret, append([]byte(ts+"."), body...))
	if !p.VerifySignature(ctx, body, map[string]string{"stripe-signature": fmt.Sprintf("t=%s,v1=%s", ts, sig)}, secret, prev) {
		t.Fatal("expected valid current stripe signature")
	}

	prevSig := hmacSHA256Hex(prev, append([]byte(ts+"."), body...))
	if !p.VerifySignature(ctx, body, map[string]string{"stripe-signature": fmt.Sprintf("t=%s,v1=%s", ts, prevSig)}, secret, prev) {
		t.Fatal("expected valid previous stripe signature during rotation")
	}

	if p.VerifySignature(ctx, body, map[string]string{"stripe-signature": fmt.Sprintf("t=%s,v1=deadbeef", ts)}, secret, prev) {
		t.Fatal("expected invalid stripe signature to fail")
	}

	// Thin webhook rejection
	if err := p.ValidatePayload(map[string]any{"type": "v2.core.event", "related_object": map[string]any{}}); err == nil {
		t.Fatal("expected thin webhook to be rejected")
	}
}

func TestResendSvixProvider(t *testing.T) {
	p := &ResendProvider{}
	ctx := context.Background()
	rawKey := []byte("super-secret-svix-key-1234567890")
	secret := "whsec_" + base64.StdEncoding.EncodeToString(rawKey)
	svixID := "msg_abc123"
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	body := []byte(`{"type":"email.delivered","data":{"email_id":"em_1"}}`)

	mac := hmac.New(sha256.New, rawKey)
	mac.Write([]byte(svixID + "." + ts + "."))
	mac.Write(body)
	sig := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))

	headers := map[string]string{
		"svix-id":        svixID,
		"svix-timestamp": ts,
		"svix-signature": sig,
	}
	if !p.VerifySignature(ctx, body, headers, secret, "") {
		t.Fatal("expected valid Svix/Resend signature")
	}
	if p.VerifySignature(ctx, body, headers, "whsec_d3Jvbmc=", "") {
		t.Fatal("expected wrong secret to fail")
	}
}

func TestHMACProviders(t *testing.T) {
	ctx := context.Background()
	body := []byte(`{"id":"123","type":"test"}`)
	secret := "test-secret"
	ts := strconv.FormatInt(time.Now().Unix(), 10)

	// Linear
	lin := &LinearProvider{}
	if !lin.VerifySignature(ctx, body, map[string]string{"linear-signature": hmacSHA256Hex(secret, body)}, secret, "") {
		t.Error("linear failed")
	}

	// Jobber
	job := &JobberProvider{}
	if !job.VerifySignature(ctx, body, map[string]string{"x-jobber-hmac-sha256": hmacSHA256Base64(secret, body)}, secret, "") {
		t.Error("jobber failed")
	}

	// Authorize.net
	anet := &AuthorizeNetProvider{}
	mac512 := hmac.New(sha512.New, []byte(secret))
	mac512.Write(body)
	sig512 := "sha512=" + strings.ToUpper(hex.EncodeToString(mac512.Sum(nil)))
	if !anet.VerifySignature(ctx, body, map[string]string{"x-anet-signature": sig512}, secret, "") {
		t.Error("authorize_net failed")
	}

	// Teller
	tel := &TellerProvider{}
	telSig := hmacSHA256Hex(secret, append([]byte(ts+"."), body...))
	if !tel.VerifySignature(ctx, body, map[string]string{"teller-signature": fmt.Sprintf("t=%s,v1=other,v1=%s", ts, telSig)}, secret, "") {
		t.Error("teller failed")
	}

	// Mercury
	merc := &MercuryProvider{}
	mercSig := hmacSHA256Hex(secret, append([]byte(ts+"."), body...))
	if !merc.VerifySignature(ctx, body, map[string]string{"mercury-signature": fmt.Sprintf("t=%s,v1=%s", ts, mercSig)}, secret, "") {
		t.Error("mercury failed")
	}

	// Lob (new & old format)
	lob := &LobProvider{}
	lobSig := hmacSHA256Hex(secret, append([]byte(ts+"."), body...))
	if !lob.VerifySignature(ctx, body, map[string]string{"lob-signature": lobSig, "lob-signature-timestamp": ts}, secret, "") {
		t.Error("lob new format failed")
	}
	if !lob.VerifySignature(ctx, body, map[string]string{"lob-signature": fmt.Sprintf("t=%s,s=%s", ts, lobSig)}, secret, "") {
		t.Error("lob old format failed")
	}

	// Ramp
	ramp := &RampProvider{}
	if !ramp.VerifySignature(ctx, body, map[string]string{"x-ramp-webhook-signature": hmacSHA256Hex(secret, body)}, secret, "") {
		t.Error("ramp hex failed")
	}
	if !ramp.VerifySignature(ctx, body, map[string]string{"x-ramp-webhook-signature": hmacSHA256Base64(secret, body)}, secret, "") {
		t.Error("ramp base64 failed")
	}

	// Mailgun
	mg := &MailgunProvider{}
	mgSig := hmacSHA256Hex(secret, []byte("1700000000tok123"))
	mgBody := []byte(fmt.Sprintf(`{"signature":{"timestamp":"1700000000","token":"tok123","signature":"%s"},"event-data":{"event":"delivered"}}`, mgSig))
	if !mg.VerifySignature(ctx, mgBody, map[string]string{}, secret, "") {
		t.Error("mailgun failed")
	}

	// SignalWire
	sw := &SignalWireProvider{}
	swURL := "https://ingest.transyt.com/webhooks/signalwire/demo"
	swForm := []byte("Body=Hello&MessageSid=SM123&MessageStatus=received")
	swMsg := []byte(swURL + "BodyHelloMessageSidSM123MessageStatusreceived")
	swSig := hmacSHA1Base64(secret, swMsg)
	if !sw.VerifySignature(ctx, swForm, map[string]string{
		"x-original-url":         swURL,
		"x-signalwire-signature": swSig,
	}, secret, "") {
		t.Error("signalwire failed")
	}

	// VisiSign
	vs := &VisiSignProvider{}
	vsSig := hmacSHA256Hex(secret, append([]byte(ts+"."), body...))
	if !vs.VerifySignature(ctx, body, map[string]string{"x-visisign-signature": fmt.Sprintf("t=%s,v1=%s", ts, vsSig)}, secret, "") {
		t.Error("visisign failed")
	}

	// VisiBooks
	vb := &VisiBooksProvider{}
	if !vb.VerifySignature(ctx, body, map[string]string{"x-visihub-signature": "sha256=" + hmacSHA256Hex(secret, body)}, secret, "") {
		t.Error("visibooks failed")
	}
}

func TestURLKeyAndGenericProviders(t *testing.T) {
	ctx := context.Background()
	headers := map[string]string{
		"x-original-url": "https://ingest.transyt.com/webhooks/crisp/demo?key=my-key",
	}

	if !(&CrispProvider{}).VerifySignature(ctx, nil, headers, "my-key", "") {
		t.Error("crisp url key failed")
	}
	if !(&WhatConvertsProvider{}).VerifySignature(ctx, nil, headers, "my-key", "") {
		t.Error("whatconverts url key failed")
	}
	if !(&GenericProvider{}).VerifySignature(ctx, nil, map[string]string{"authorization": "Bearer my-key"}, "my-key", "") {
		t.Error("generic bearer failed")
	}

	// Beds24 preprocess
	b24 := &Beds24Provider{}
	q := url.Values{"bookid": {"999"}, "status": {"confirmed"}}
	merged, err := b24.PreprocessRequest(nil, q)
	if err != nil {
		t.Fatalf("beds24 preprocess failed: %v", err)
	}
	var m map[string]any
	_ = json.Unmarshal(merged, &m)
	if b24.ExtractEventType(m, nil) != "confirmed" {
		t.Errorf("unexpected beds24 event type: %s", b24.ExtractEventType(m, nil))
	}
}

func TestSESProviderSignatureVerification(t *testing.T) {
	// Generate ephemeral RSA keypair + self-signed cert in memory.
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "sns.us-east-1.amazonaws.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	// Intercept HTTP call for the AWS SNS cert URL.
	certURL := "https://sns.us-east-1.amazonaws.com/SimpleNotificationService-test.pem"
	client := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() != certURL {
				return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
			}
			return &http.Response{
				StatusCode: 200,
				Body:       ioNopCloser(string(certPEM)),
			}, nil
		}),
	}

	ses := NewSESProvider("ses", "Email", client)
	msg := map[string]any{
		"Type":             "Notification",
		"MessageId":        "sns-msg-1",
		"TopicArn":         "arn:aws:sns:us-east-1:123456789012:ses",
		"Message":          `{"notificationType":"Bounce","mail":{"messageId":"mail-42"}}`,
		"Timestamp":        "2026-01-01T00:00:00.000Z",
		"SigningCertURL":   certURL,
		"SignatureVersion": "1",
	}
	toSign := buildSNSString(msg, []string{"Message", "MessageId", "Subject", "Timestamp", "TopicArn", "Type"})
	digest := sha1.Sum([]byte(toSign))
	sigBytes, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA1, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	msg["Signature"] = base64.StdEncoding.EncodeToString(sigBytes)

	payload, _ := json.Marshal(msg)
	if !ses.VerifySignature(context.Background(), payload, map[string]string{}, "", "") {
		t.Fatal("expected valid SNS RSA signature to pass")
	}
	if id := ses.ExtractExternalID(msg, nil); id != "mail-42:Bounce" {
		t.Errorf("got external id %q, want mail-42:Bounce", id)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func ioNopCloser(s string) *stringReadCloser { return &stringReadCloser{Reader: strings.NewReader(s)} }

type stringReadCloser struct{ *strings.Reader }

func (s *stringReadCloser) Close() error { return nil }
