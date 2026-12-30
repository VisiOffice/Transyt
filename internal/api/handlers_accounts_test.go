package api

import (
	"strings"
	"testing"

	"github.com/VisiOffice/Transyt/internal/crypto"
)

func TestEncryptPastedSecretTrimsWhitespace(t *testing.T) {
	box, err := crypto.NewBox(strings.Repeat("ab", 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{box: box}
	for _, raw := range []string{"key", " key", "key\n", "\t key \r\n"} {
		enc, err := s.encryptPastedSecret(raw)
		if err != nil {
			t.Fatalf("encrypt %q: %v", raw, err)
		}
		got, err := box.Decrypt(enc)
		if err != nil {
			t.Fatalf("decrypt %q: %v", raw, err)
		}
		if got != "key" {
			t.Errorf("stored %q for input %q, want %q", got, raw, "key")
		}
	}
}
