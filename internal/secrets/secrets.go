// Package secrets encrypts plugin secrets with AES-256-GCM.
// See docs/spec/01-runtime.md § Secrets.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// Unchanged is the placeholder the API returns (and accepts) for a stored secret.
const Unchanged = "__unchanged__"

// KeySize is the secret key length in bytes.
const KeySize = 32

// Box encrypts and decrypts strings.
type Box struct {
	aead cipher.AEAD
}

// NewBox builds a Box from a 32-byte key.
func NewBox(key []byte) (*Box, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("secret key must be %d bytes, got %d", KeySize, len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// LoadOrCreateKey reads the key file, creating it (mode 0600) if missing.
// created reports whether a new key was generated.
func LoadOrCreateKey(path string) (key []byte, created bool, err error) {
	key, err = os.ReadFile(path)
	if err == nil {
		if len(key) != KeySize {
			return nil, false, fmt.Errorf("%s: expected %d bytes, got %d", path, KeySize, len(key))
		}
		return key, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	key = make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	if err := os.WriteFile(path, key, 0o600); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// Encrypt returns base64(nonce || ciphertext).
func (b *Box) Encrypt(plaintext string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(out), nil
}

// Decrypt reverses Encrypt.
func (b *Box) Decrypt(s string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", fmt.Errorf("decoding secret: %w", err)
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("secret too short")
	}
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", fmt.Errorf("decrypting secret: %w", err)
	}
	return string(pt), nil
}

// SecretFields returns the top-level property names marked "x-secret": true
// in a JSON schema.
func SecretFields(schema json.RawMessage) ([]string, error) {
	// TODO(M3): parse schema.properties and collect names where
	// properties[name]["x-secret"] == true and type == "string".
	return nil, nil
}

// SealConfig converts an incoming API config into its stored form:
// plaintext secrets are encrypted, Unchanged values keep the value from
// stored, and missing/null secrets are removed.
func (b *Box) SealConfig(incoming, stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	// TODO(M4): implement per docs/spec/01-runtime.md § Secrets.
	return nil, errors.New("secrets: SealConfig not implemented")
}

// OpenConfig decrypts a stored config into plaintext (for validation).
func (b *Box) OpenConfig(stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	// TODO(M3)
	return nil, errors.New("secrets: OpenConfig not implemented")
}

// MaskConfig replaces stored secrets with Unchanged for API responses.
func MaskConfig(stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	// TODO(M4)
	return nil, errors.New("secrets: MaskConfig not implemented")
}

// SplitConfig returns the plugin-facing config (secrets removed) and the
// decrypted secrets map for secrets.get().
func (b *Box) SplitConfig(stored json.RawMessage, secretFields []string) (config map[string]any, secretValues map[string]string, err error) {
	// TODO(M3)
	return nil, nil, errors.New("secrets: SplitConfig not implemented")
}
