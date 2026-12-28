package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"testing"
)

func TestBoxRoundTrip(t *testing.T) {
	rawKey := make([]byte, 32)
	for i := range rawKey {
		rawKey[i] = byte(i + 1)
	}
	b64Key := base64.StdEncoding.EncodeToString(rawKey)

	box, err := NewBox(b64Key)
	if err != nil {
		t.Fatalf("NewBox failed: %v", err)
	}

	secret := "whsec_test_1234567890"
	enc, err := box.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if !strings.HasPrefix(enc, "enc:v1:") {
		t.Fatalf("expected enc:v1: prefix, got %q", enc)
	}
	if enc == secret {
		t.Fatalf("ciphertext equals plaintext")
	}

	// Idempotent re-encrypt
	enc2, err := box.Encrypt(enc)
	if err != nil || enc2 != enc {
		t.Fatalf("re-encrypt should be idempotent, got %q err=%v", enc2, err)
	}

	dec, err := box.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if dec != secret {
		t.Fatalf("got %q want %q", dec, secret)
	}
}

func TestDecryptFernet(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 10)
	}
	fernetKey := base64.URLEncoding.EncodeToString(key)

	// Build a valid Fernet token matching Python cryptography.fernet
	plaintext := []byte("legacy-signing-secret")
	pad := aes.BlockSize - (len(plaintext) % aes.BlockSize)
	padded := append([]byte{}, plaintext...)
	for i := 0; i < pad; i++ {
		padded = append(padded, byte(pad))
	}

	iv := make([]byte, 16)
	for i := range iv {
		iv[i] = byte(i)
	}
	block, _ := aes.NewCipher(key[16:])
	ct := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, padded)

	var body []byte
	body = append(body, 0x80)
	ts := make([]byte, 8)
	binary.BigEndian.PutUint64(ts, 1700000000)
	body = append(body, ts...)
	body = append(body, iv...)
	body = append(body, ct...)

	mac := hmac.New(sha256.New, key[:16])
	mac.Write(body)
	body = append(body, mac.Sum(nil)...)
	token := base64.URLEncoding.EncodeToString(body)

	got, err := DecryptFernet(fernetKey, token)
	if err != nil {
		t.Fatalf("DecryptFernet failed: %v", err)
	}
	if got != string(plaintext) {
		t.Fatalf("got %q want %q", got, string(plaintext))
	}
}
