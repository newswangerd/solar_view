// Package plugin loads, runs and watches JavaScript plugins.
// See docs/spec/03-plugins.md.
package plugin

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"solarview/internal/model"
)

// ErrInstanceNotRunnable is returned when an instance is disabled or the
// plugin type does not match the call.
var ErrInstanceNotRunnable = errors.New("plugin instance is not runnable")

// LoadedPlugin is one plugin in the registry.
type LoadedPlugin struct {
	Name          string
	Dir           string
	Manifest      model.PluginManifest
	Program       *goja.Program // nil if Err != nil
	Schema        *jsonschema.Schema
	SecretFields  []string
	Hash          string // sha256 of index.js
	Bundled       bool
	Err           error // load error when no good version is loaded
	LastReloadErr error // error from the latest reload attempt, if it failed
	LoadedAt      time.Time
}

// Usable reports whether the plugin can be called.
func (p *LoadedPlugin) Usable() bool { return p != nil && p.Err == nil && p.Program != nil }

// Registry holds the loaded plugins.
type Registry struct {
	Dir      string
	Bundled  map[string]bool
	OnChange func(name string) // set by app; called after Load/Remove changes
	Log      *slog.Logger

	mu      sync.RWMutex
	plugins map[string]*LoadedPlugin
}

// NewRegistry creates an empty registry for dir.
func NewRegistry(dir string, bundled map[string]bool, log *slog.Logger) *Registry {
	return &Registry{Dir: dir, Bundled: bundled, Log: log, plugins: map[string]*LoadedPlugin{}}
}

// Get returns the current plugin, or nil.
func (r *Registry) Get(name string) *LoadedPlugin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.plugins[name]
}

// List returns all plugins sorted by name.
func (r *Registry) List() []*LoadedPlugin {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*LoadedPlugin, 0, len(r.plugins))
	for _, p := range r.plugins {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LoadAll loads every subdirectory of Dir.
func (r *Registry) LoadAll(ctx context.Context) {
	// TODO(M3): list subdirectories (skip names starting with "."), call Load for each.
}

// Load (re)loads one plugin. See docs/spec/03-plugins.md § Registry.
func (r *Registry) Load(ctx context.Context, name string) {
	// TODO(M3):
	//  1. read <Dir>/<name>/index.js, hash it; unchanged hash → return
	//  2. compile + LoadManifest; validate (manifest.go)
	//  3. success → replace entry, clear instance caches, fire OnChange
	//  4. failure → keep previous good version with LastReloadErr, or store Err
}

// Remove deletes a plugin from the registry and fires OnChange.
func (r *Registry) Remove(name string) {
	r.mu.Lock()
	_, existed := r.plugins[name]
	delete(r.plugins, name)
	r.mu.Unlock()
	if existed && r.OnChange != nil {
		r.OnChange(name)
	}
}
