package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const cipherPrefix = "enc:v1:"

// Box encrypts and decrypts secrets at rest using AES-256-GCM.
type Box struct {
	aead cipher.AEAD
}

// NewBox constructs a Box from a 32-byte key encoded as base64 (standard or URL) or 64-char hex.
func NewBox(encodedKey string) (*Box, error) {
	key, err := decodeKey(strings.TrimSpace(encodedKey))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return &Box{aead: aead}, nil
}

func decodeKey(s string) ([]byte, error) {
	if s == "" {
		return nil, errors.New("encryption key is empty")
	}
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, errors.New("encryption key must decode to 32 bytes (base64 or 64-char hex)")
}

// Encrypt encrypts plaintext and prefixes it with "enc:v1:". Empty strings return empty.
func (b *Box) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if strings.HasPrefix(plaintext, cipherPrefix) {
		return plaintext, nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return cipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt decrypts a value produced by Encrypt. Empty strings return empty.
func (b *Box) Decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	if !strings.HasPrefix(ciphertext, cipherPrefix) {
		return "", errors.New("ciphertext missing enc:v1: prefix")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ciphertext, cipherPrefix))
	if err != nil {
		return "", fmt.Errorf("decode ciphertext: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("ciphertext too short")
	}
	plain, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt ciphertext: %w", err)
	}
	return string(plain), nil
}

// RandomHex generates n random bytes encoded as 2*n lowercase hex characters.
func RandomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// RandomToken generates n random bytes encoded as URL-safe base64 without padding.
func RandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// RandomStandardWebhookSecret generates a Standard Webhooks compatible "whsec_<base64>" secret.
func RandomStandardWebhookSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return "whsec_" + base64.StdEncoding.EncodeToString(b), nil
}

// SHA256Hex returns the lowercase hex SHA-256 hash of s.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// SignTimestampPayload computes lowercase hex HMAC-SHA256("<timestamp>.<body>", secret).
func SignTimestampPayload(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// SignStandardWebhook computes a Standard Webhooks (Svix) v1 signature:
// "v1," + base64(HMAC-SHA256(key, "<msgID>.<timestamp>.<body>")).
// If secret starts with "whsec_", the remainder is base64-decoded as the key.
func SignStandardWebhook(secret, msgID, timestamp string, body []byte) string {
	key := []byte(secret)
	if strings.HasPrefix(secret, "whsec_") {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_")); err == nil && len(decoded) > 0 {
			key = decoded
		}
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msgID))
	mac.Write([]byte("."))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// ConstantTimeEqual compares two strings in constant time.
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// DecryptFernet decrypts a legacy Python cryptography.fernet token (used only by migrate-legacy).
// Fernet token layout: version(1=0x80) || timestamp(8) || IV(16) || ciphertext(N*16) || hmac-sha256(32).
func DecryptFernet(fernetKeyB64, token string) (string, error) {
	if token == "" || !strings.HasPrefix(token, "gAAAAA") {
		return token, nil
	}
	key, err := base64.URLEncoding.DecodeString(strings.TrimSpace(fernetKeyB64))
	if err != nil {
		return "", fmt.Errorf("decode fernet key: %w", err)
	}
	if len(key) != 32 {
		return "", fmt.Errorf("fernet key must be 32 bytes, got %d", len(key))
	}
	signingKey := key[:16]
	encKey := key[16:]

	raw, err := base64.URLEncoding.DecodeString(strings.TrimSpace(token))
	if err != nil {
		return "", fmt.Errorf("decode fernet token: %w", err)
	}
	// Minimum length: 1 + 8 + 16 + 16 + 32 = 73
	if len(raw) < 73 || raw[0] != 0x80 {
		return "", errors.New("invalid fernet token format")
	}

	macOffset := len(raw) - 32
	payloadToMAC := raw[:macOffset]
	expectedMAC := raw[macOffset:]

	mac := hmac.New(sha256.New, signingKey)
	mac.Write(payloadToMAC)
	if !hmac.Equal(mac.Sum(nil), expectedMAC) {
		return "", errors.New("fernet HMAC verification failed")
	}

	iv := raw[9:25]
	ct := raw[25:macOffset]
	if len(ct) == 0 || len(ct)%aes.BlockSize != 0 {
		return "", errors.New("invalid fernet ciphertext length")
	}

	block, err := aes.NewCipher(encKey)
	if err != nil {
		return "", err
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, ct)

	// Remove PKCS#7 padding
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(plain) {
		return "", errors.New("invalid PKCS7 padding")
	}
	for i := len(plain) - pad; i < len(plain); i++ {
		if int(plain[i]) != pad {
			return "", errors.New("invalid PKCS7 padding bytes")
		}
	}
	return string(plain[:len(plain)-pad]), nil
}
