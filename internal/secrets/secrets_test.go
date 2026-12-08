package secrets

import (
	"encoding/json"
	"strings"
	"testing"
)

func testBox(t *testing.T) *Box {
	t.Helper()
	b, err := NewBox([]byte(strings.Repeat("k", KeySize)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

const testSchema = `{
  "type": "object",
  "properties": {
    "api_key": {"type": "string", "x-secret": true},
    "url": {"type": "string"},
    "nested": {"type": "object", "properties": {"token": {"type": "string", "x-secret": true}}}
  }
}`

func TestSecretFieldsTopLevelOnly(t *testing.T) {
	fields, err := SecretFields(json.RawMessage(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 1 || fields[0] != "api_key" {
		t.Fatalf("fields = %v, want [api_key]", fields)
	}
}

func TestSealOpenMaskSplit(t *testing.T) {
	b := testBox(t)
	fields := []string{"api_key"}
	incoming := json.RawMessage(`{"api_key":"hunter2","url":"https://example.com"}`)
	stored, err := b.SealConfig(incoming, nil, fields)
	if err != nil {
		t.Fatal(err)
	}
	var storedObj map[string]any
	if err := json.Unmarshal(stored, &storedObj); err != nil {
		t.Fatal(err)
	}
	if _, ok := storedObj["api_key"].(map[string]any)["$enc"]; !ok {
		t.Fatalf("secret not encrypted: %s", stored)
	}
	if strings.Contains(string(stored), "hunter2") {
		t.Fatal("plaintext secret leaked into stored config")
	}

	opened, err := b.OpenConfig(stored, fields)
	if err != nil {
		t.Fatal(err)
	}
	var openedObj map[string]any
	json.Unmarshal(opened, &openedObj)
	if openedObj["api_key"] != "hunter2" {
		t.Fatalf("opened api_key = %v", openedObj["api_key"])
	}

	masked, err := MaskConfig(stored, fields)
	if err != nil {
		t.Fatal(err)
	}
	var maskedObj map[string]any
	json.Unmarshal(masked, &maskedObj)
	if maskedObj["api_key"] != Unchanged {
		t.Fatalf("masked api_key = %v", maskedObj["api_key"])
	}

	config, secrets, err := b.SplitConfig(stored, fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := config["api_key"]; ok {
		t.Fatal("plugin config must not contain the secret")
	}
	if secrets["api_key"] != "hunter2" {
		t.Fatalf("secrets = %v", secrets)
	}
}

func TestSealKeepsUnchangedCiphertext(t *testing.T) {
	b := testBox(t)
	fields := []string{"api_key"}
	stored, err := b.SealConfig(json.RawMessage(`{"api_key":"first"}`), nil, fields)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := b.SealConfig(json.RawMessage(`{"api_key":"__unchanged__","url":"x"}`), stored, fields)
	if err != nil {
		t.Fatal(err)
	}
	var a, c map[string]any
	json.Unmarshal(stored, &a)
	json.Unmarshal(updated, &c)
	if a["api_key"].(map[string]any)["$enc"] != c["api_key"].(map[string]any)["$enc"] {
		t.Fatal("ciphertext changed on __unchanged__")
	}
	if c["url"] != "x" {
		t.Fatalf("url = %v", c["url"])
	}

	removed, err := b.SealConfig(json.RawMessage(`{"url":"y"}`), stored, fields)
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	json.Unmarshal(removed, &r)
	if _, ok := r["api_key"]; ok {
		t.Fatal("missing secret should be removed")
	}
	nulled, _ := b.SealConfig(json.RawMessage(`{"api_key":null}`), stored, fields)
	var n map[string]any
	json.Unmarshal(nulled, &n)
	if _, ok := n["api_key"]; ok {
		t.Fatal("null secret should be removed")
	}
}
