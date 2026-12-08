// Package plugin loads, runs and watches JavaScript plugins.
// See docs/spec/03-plugins.md.
package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"solarview/internal/model"
	"solarview/internal/secrets"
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
	Functions     map[string]bool // exported callable names
	Hash          string          // sha256 of index.js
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
	Runtime  *Runtime          // optional; cleared on a successful reload
	OnChange func(name string) // set by app; called after Load/Remove changes
	Log      *slog.Logger

	mu      sync.RWMutex
	plugins map[string]*LoadedPlugin
}

// NewRegistry creates an empty registry for dir.
func NewRegistry(dir string, bundled map[string]bool, log *slog.Logger) *Registry {
	if log == nil {
		log = slog.Default()
	}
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
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		r.Log.Error("reading plugin directory", "dir", r.Dir, "err", err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		r.Load(ctx, e.Name())
	}
}

// Load (re)loads one plugin. See docs/spec/03-plugins.md § Registry.
func (r *Registry) Load(ctx context.Context, name string) {
	_ = ctx
	path := filepath.Join(r.Dir, name, "index.js")
	src, err := os.ReadFile(path)
	if err != nil {
		r.handleLoadError(name, err)
		return
	}
	sum := sha256.Sum256(src)
	hash := hex.EncodeToString(sum[:])

	prev := r.Get(name)
	if prev != nil && prev.Hash == hash {
		return
	}

	prog, err := Compile(name, string(src))
	if err == nil {
		var manifest model.PluginManifest
		var schema *jsonschema.Schema
		var funcs map[string]bool
		manifest, schema, funcs, err = loadManifestAndFunctions(prog, name)
		if err == nil {
			secretFields, sErr := secrets.SecretFields(manifest.ConfigSchema)
			if sErr != nil {
				err = sErr
			} else {
				warnStraySecretFields(r.Log, name, manifest.ConfigSchema)
				entry := &LoadedPlugin{
					Name:         name,
					Dir:          filepath.Join(r.Dir, name),
					Manifest:     manifest,
					Program:      prog,
					Schema:       schema,
					SecretFields: secretFields,
					Functions:    funcs,
					Hash:         hash,
					Bundled:      r.Bundled[name],
					LoadedAt:     time.Now().UTC(),
				}
				r.mu.Lock()
				r.plugins[name] = entry
				r.mu.Unlock()
				r.Log.Info("plugin loaded", "plugin", name, "version", manifest.Version)
				if r.Runtime != nil {
					r.Runtime.ClearAllCaches()
				}
				if r.OnChange != nil {
					r.OnChange(name)
				}
				return
			}
		}
	}
	r.handleLoadErrorHash(name, hash, err)
}

func (r *Registry) handleLoadError(name string, err error) {
	r.handleLoadErrorHash(name, "", err)
}

func (r *Registry) handleLoadErrorHash(name, hash string, err error) {
	prev := r.Get(name)
	if prev != nil && prev.Usable() {
		cp := *prev
		cp.LastReloadErr = err
		r.mu.Lock()
		r.plugins[name] = &cp
		r.mu.Unlock()
		r.Log.Error("plugin reload failed; keeping previous version", "plugin", name, "err", err)
	} else {
		entry := &LoadedPlugin{
			Name:          name,
			Dir:           filepath.Join(r.Dir, name),
			Hash:          hash,
			Bundled:       r.Bundled[name],
			Err:           err,
			LastReloadErr: err,
			LoadedAt:      time.Now().UTC(),
		}
		r.mu.Lock()
		r.plugins[name] = entry
		r.mu.Unlock()
		r.Log.Error("plugin load failed", "plugin", name, "err", err)
	}
	if r.OnChange != nil {
		r.OnChange(name)
	}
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

// warnStraySecretFields logs a warning for x-secret markers outside top-level
// string properties (which are silently ignored).
func warnStraySecretFields(log *slog.Logger, name string, schema json.RawMessage) {
	var doc map[string]any
	if err := json.Unmarshal(schema, &doc); err != nil {
		return
	}
	props, _ := doc["properties"].(map[string]any)
	for propName, raw := range props {
		prop, _ := raw.(map[string]any)
		if secret, _ := prop["x-secret"].(bool); secret && prop["type"] != "string" {
			log.Warn("ignoring x-secret on non-string property", "plugin", name, "property", propName)
		}
		for key, nested := range prop {
			if key == "x-secret" {
				continue
			}
			if hasSecretMarker(nested) {
				log.Warn("ignoring nested x-secret marker", "plugin", name, "property", propName, "under", key)
			}
		}
	}
}

func hasSecretMarker(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		if s, _ := t["x-secret"].(bool); s {
			return true
		}
		for _, v := range t {
			if hasSecretMarker(v) {
				return true
			}
		}
	case []any:
		for _, v := range t {
			if hasSecretMarker(v) {
				return true
			}
		}
	}
	return false
}
