package directory

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/VisiOffice/Transyt/internal/crypto"
)

func TestVisiWebhookVerification(t *testing.T) {
	secret := "whsec_membership_test"
	dir := NewVisiDirectory("https://accounts.visioffice.app", "cid", "csec", secret, nil)

	orgID := uuid.New()
	now := time.Now().UTC()
	ts := fmt.Sprintf("%d", now.Unix())
	body := []byte(fmt.Sprintf(`{"id":"evt_1","type":"member.left","organisation_id":"%s","sub":"user-123"}`, orgID))
	sig := crypto.SignTimestampPayload(secret, ts, body)

	ev, err := dir.VerifyWebhook(fmt.Sprintf("t=%s,v1=%s", ts, sig), body, now)
	if err != nil {
		t.Fatalf("expected valid webhook, got error: %v", err)
	}
	if ev.EventID != "evt_1" || ev.EventType != "member.left" || ev.OrgID != orgID || ev.Sub != "user-123" {
		t.Fatalf("unexpected parsed event: %+v", ev)
	}

	// Expired timestamp rejected
	if _, err := dir.VerifyWebhook(fmt.Sprintf("t=%s,v1=%s", ts, sig), body, now.Add(10*time.Minute)); err == nil {
		t.Fatal("expected stale timestamp to fail")
	}

	// Bad signature rejected
	if _, err := dir.VerifyWebhook(fmt.Sprintf("t=%s,v1=deadbeef", ts), body, now); err == nil {
		t.Fatal("expected invalid signature to fail")
	}
}
