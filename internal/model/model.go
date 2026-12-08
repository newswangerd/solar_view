// Package model holds the domain types shared by every other package.
// It must only import the standard library. See docs/spec/02-data.md.
package model

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"strings"
)

// NewID returns a 32-character lowercase hex ID from 16 random bytes.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return hex.EncodeToString(b[:])
}

// ValidationErrors maps a JSON path (e.g. "arrays[0].tilt_deg") to a message.
// An empty map means the value is valid.
type ValidationErrors map[string]string

// Add records an error for path. Only the first error for a path is kept.
func (v ValidationErrors) Add(path, msg string) {
	if _, ok := v[path]; !ok {
		v[path] = msg
	}
}

// OK reports whether there are no errors.
func (v ValidationErrors) OK() bool { return len(v) == 0 }

// Error implements error so ValidationErrors can be returned as one.
func (v ValidationErrors) Error() string {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+v[k])
	}
	return "validation failed: " + strings.Join(parts, "; ")
}
