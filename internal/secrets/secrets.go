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
// in a JSON schema. Only top-level string properties can be secret.
func SecretFields(schema json.RawMessage) ([]string, error) {
	if len(schema) == 0 {
		return nil, nil
	}
	var doc struct {
		Properties map[string]struct {
			Type    string `json:"type"`
			XSecret bool   `json:"x-secret"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil {
		return nil, fmt.Errorf("parsing config schema: %w", err)
	}
	var out []string
	for name, prop := range doc.Properties {
		if prop.XSecret && prop.Type == "string" {
			out = append(out, name)
		}
	}
	return out, nil
}

func unmarshalObject(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("config must be a JSON object: %w", err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, nil
}

func encValue(m map[string]any, name string) (string, bool) {
	v, ok := m[name]
	if !ok {
		return "", false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	s, ok := obj["$enc"].(string)
	return s, ok
}

// SealConfig converts an incoming API config into its stored form:
// plaintext secrets are encrypted, Unchanged values keep the value from
// stored, and missing/null secrets are removed.
func (b *Box) SealConfig(incoming, stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	in, err := unmarshalObject(incoming)
	if err != nil {
		return nil, err
	}
	old, err := unmarshalObject(stored)
	if err != nil {
		return nil, err
	}
	isSecret := map[string]bool{}
	for _, f := range secretFields {
		isSecret[f] = true
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		if !isSecret[k] {
			out[k] = v
		}
	}
	for _, name := range secretFields {
		v, present := in[name]
		if !present || v == nil {
			continue // removed
		}
		s, ok := v.(string)
		if !ok {
			out[name] = v
			continue
		}
		if s == Unchanged {
			if enc, ok := encValue(old, name); ok {
				out[name] = map[string]any{"$enc": enc}
			}
			continue
		}
		enc, err := b.Encrypt(s)
		if err != nil {
			return nil, err
		}
		out[name] = map[string]any{"$enc": enc}
	}
	return json.Marshal(out)
}

// OpenConfig decrypts a stored config into plaintext (for validation).
func (b *Box) OpenConfig(stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	obj, err := unmarshalObject(stored)
	if err != nil {
		return nil, err
	}
	for _, name := range secretFields {
		v, present := obj[name]
		if !present {
			continue
		}
		encObj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		enc, ok := encObj["$enc"].(string)
		if !ok {
			continue
		}
		plain, err := b.Decrypt(enc)
		if err != nil {
			return nil, err
		}
		obj[name] = plain
	}
	return json.Marshal(obj)
}

// MaskConfig replaces stored secrets with Unchanged for API responses.
func MaskConfig(stored json.RawMessage, secretFields []string) (json.RawMessage, error) {
	obj, err := unmarshalObject(stored)
	if err != nil {
		return nil, err
	}
	// Mask any encrypted value even if it is no longer listed in the current
	// schema, so ciphertext never reaches the UI.
	for name, v := range obj {
		if encObj, ok := v.(map[string]any); ok {
			if _, ok := encObj["$enc"].(string); ok {
				obj[name] = Unchanged
			}
		}
	}
	for _, name := range secretFields {
		if v, present := obj[name]; present {
			if v == nil {
				delete(obj, name)
				continue
			}
			if v == Unchanged {
				continue
			}
			if _, ok := v.(map[string]any); ok {
				continue // already masked above
			}
			obj[name] = Unchanged
		}
	}
	return json.Marshal(obj)
}

// SplitConfig returns the plugin-facing config (secrets removed) and the
// decrypted secrets map for secrets.get().
func (b *Box) SplitConfig(stored json.RawMessage, secretFields []string) (config map[string]any, secretValues map[string]string, err error) {
	obj, err := unmarshalObject(stored)
	if err != nil {
		return nil, nil, err
	}
	secretValues = map[string]string{}
	for _, name := range secretFields {
		v, present := obj[name]
		if !present {
			continue
		}
		if encObj, ok := v.(map[string]any); ok {
			if enc, ok := encObj["$enc"].(string); ok {
				plain, err := b.Decrypt(enc)
				if err != nil {
					return nil, nil, fmt.Errorf("decrypting secret %q: %w", name, err)
				}
				secretValues[name] = plain
				delete(obj, name)
				continue
			}
		}
		if s, ok := v.(string); ok {
			secretValues[name] = s
		}
		delete(obj, name)
	}
	return obj, secretValues, nil
}
