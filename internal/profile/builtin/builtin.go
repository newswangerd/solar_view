// Package builtin holds built-in load profiles: profile behaviours written in
// Go and shipped with the app. Unlike templates (which only pre-fill a normal
// profile once), a built-in profile keeps its Go behaviour: the engine asks it
// for its power every step.
//
// To add a built-in: create a new file in this package that calls Register
// from an init() function. See constant_base_load.go and
// docs/spec/06-forecast.md § Built-in profiles.
package builtin

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"solarview/internal/profile"
)

// Kind says how the engine treats a built-in profile's power.
type Kind string

const (
	// KindBaseLoad power replaces the learned/default base load.
	KindBaseLoad Kind = "base_load"
	// KindLoad power is a normal profile load.
	KindLoad Kind = "load"
)

// Instance is a configured built-in profile.
type Instance interface {
	// PowerW returns the power the profile draws in the step described by env.
	// Must be pure, fast and never negative.
	PowerW(env profile.Env) float64
}

// Definition describes one built-in profile.
type Definition struct {
	Name         string          `json:"name"` // stable ID stored in LoadProfile.Builtin
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	Kind         Kind            `json:"kind"`
	Mandatory    bool            `json:"mandatory"` // always runs; hours, SOC, energy and power limits ignored
	ConfigSchema json.RawMessage `json:"config_schema"`

	// New parses config (LoadProfile.Config, already validated against
	// ConfigSchema by the caller) and returns an Instance.
	New func(config map[string]any) (Instance, error) `json:"-"`
}

var (
	mu   sync.RWMutex
	defs = map[string]Definition{}
)

// Register adds a definition. Call it from init(). Panics on duplicates.
func Register(d Definition) {
	mu.Lock()
	defer mu.Unlock()
	if _, dup := defs[d.Name]; dup {
		panic("builtin: duplicate profile " + d.Name)
	}
	if d.New == nil {
		panic("builtin: profile " + d.Name + " has no New func")
	}
	defs[d.Name] = d
}

// Get returns a definition by name.
func Get(name string) (Definition, bool) {
	mu.RLock()
	defer mu.RUnlock()
	d, ok := defs[name]
	return d, ok
}

// List returns all definitions sorted by name.
func List() []Definition {
	mu.RLock()
	defer mu.RUnlock()
	out := make([]Definition, 0, len(defs))
	for _, d := range defs {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Instantiate looks up name and builds an Instance from config.
func Instantiate(name string, config map[string]any) (Instance, Definition, error) {
	d, ok := Get(name)
	if !ok {
		return nil, Definition{}, fmt.Errorf("unknown built-in profile %q", name)
	}
	inst, err := d.New(config)
	if err != nil {
		return nil, d, fmt.Errorf("built-in profile %q: %w", name, err)
	}
	return inst, d, nil
}
