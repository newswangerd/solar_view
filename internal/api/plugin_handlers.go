package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/profile"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

type pluginDescription struct {
	Name            string          `json:"name"`
	Version         string          `json:"version"`
	Type            string          `json:"type"`
	Title           string          `json:"title"`
	Description     string          `json:"description"`
	ConfigSchema    json.RawMessage `json:"config_schema"`
	OAuth           bool            `json:"oauth"`
	Bundled         bool            `json:"bundled"`
	LoadError       string          `json:"load_error"`
	LastReloadError string          `json:"last_reload_error"`
	LoadedAt        time.Time       `json:"loaded_at"`
}

func (s *Server) listPlugins(w http.ResponseWriter, r *http.Request) {
	loaded := s.Registry.List()
	out := make([]pluginDescription, 0, len(loaded))
	for _, p := range loaded {
		d := pluginDescription{
			Name:         p.Name,
			Version:      p.Manifest.Version,
			Type:         p.Manifest.Type,
			Title:        p.Manifest.Title,
			Description:  p.Manifest.Description,
			ConfigSchema: p.Manifest.ConfigSchema,
			OAuth:        p.Manifest.OAuth != nil,
			Bundled:      p.Bundled,
			LoadedAt:     p.LoadedAt,
		}
		if p.Err != nil {
			d.LoadError = p.Err.Error()
		}
		if p.LastReloadErr != nil {
			d.LastReloadError = p.LastReloadErr.Error()
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) maskInstance(inst model.PluginInstance) model.PluginInstance {
	p := s.Registry.Get(inst.PluginName)
	if p == nil {
		return inst
	}
	masked, err := secrets.MaskConfig(inst.Config, p.SecretFields)
	if err == nil {
		inst.Config = masked
	}
	return inst
}

func (s *Server) listInstances(w http.ResponseWriter, r *http.Request) {
	pluginType := r.URL.Query().Get("type")
	if pluginType != "" && !validPluginType(pluginType) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid plugin type", nil)
		return
	}
	instances, err := s.Store.ListPluginInstances(r.Context(), pluginType)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	out := make([]model.PluginInstance, 0, len(instances))
	for _, inst := range instances {
		out = append(out, s.maskInstance(inst))
	}
	writeJSON(w, http.StatusOK, out)
}

func validPluginType(t string) bool {
	switch t {
	case model.PluginTypeInverter, model.PluginTypeWeather,
		model.PluginTypeLoadController, model.PluginTypeAlert:
		return true
	}
	return false
}

func (s *Server) getInstance(w http.ResponseWriter, r *http.Request) {
	inst, err := s.Store.GetPluginInstance(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin instance not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.maskInstance(inst))
}

type instanceCreateInput struct {
	PluginName string          `json:"plugin_name"`
	Name       string          `json:"name"`
	Config     json.RawMessage `json:"config"`
	Enabled    *bool           `json:"enabled"`
}

type instanceUpdateInput struct {
	Name    string          `json:"name"`
	Config  json.RawMessage `json:"config"`
	Enabled bool            `json:"enabled"`
}

func (s *Server) createInstance(w http.ResponseWriter, r *http.Request) {
	var body instanceCreateInput
	if !decodeJSON(w, r, &body) {
		return
	}
	p := s.Registry.Get(body.PluginName)
	if p == nil || !p.Usable() {
		writeValidation(w, "invalid plugin instance", map[string]string{
			"plugin_name": "plugin does not exist or failed to load",
		})
		return
	}
	name := strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		writeValidation(w, "invalid plugin instance", map[string]string{"name": "must be 1-100 characters"})
		return
	}
	sealed, fieldErrs := s.prepareInstanceConfig(p, body.Config, nil)
	if len(fieldErrs) > 0 {
		writeValidation(w, "invalid plugin configuration", fieldErrs)
		return
	}
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	inst := model.PluginInstance{
		ID:         model.NewID(),
		PluginName: p.Name,
		Type:       p.Manifest.Type,
		Name:       name,
		Config:     sealed,
		Enabled:    enabled,
	}
	if err := s.Store.CreatePluginInstance(r.Context(), inst); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	stored, err := s.Store.GetPluginInstance(r.Context(), inst.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.maskInstance(stored))
}

func (s *Server) updateInstance(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetPluginInstance(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin instance not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var body instanceUpdateInput
	if !decodeJSON(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 100 {
		writeValidation(w, "invalid plugin instance", map[string]string{"name": "must be 1-100 characters"})
		return
	}
	p := s.Registry.Get(existing.PluginName)
	if p == nil || !p.Usable() {
		writeValidation(w, "invalid plugin instance", map[string]string{
			"plugin_name": "plugin does not exist or failed to load",
		})
		return
	}
	sealed, fieldErrs := s.prepareInstanceConfig(p, body.Config, existing.Config)
	if len(fieldErrs) > 0 {
		writeValidation(w, "invalid plugin configuration", fieldErrs)
		return
	}
	existing.Name = name
	existing.Config = sealed
	existing.Enabled = body.Enabled
	if err := s.Store.UpdatePluginInstance(r.Context(), existing); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Host != nil && s.Host.Runtime != nil {
		// Credentials or other config may have changed; do not reuse a cached
		// token or other plugin state for this instance.
		s.Host.Runtime.ClearCache([]string{existing.ID})
	}
	if s.Host != nil {
		if err := plugin.Reconcile(r.Context(), s.Host, existing.PluginName); err != nil {
			s.Log.Error("reconciling plugin instances", "plugin", existing.PluginName, "err", err)
		}
	}
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	stored, err := s.Store.GetPluginInstance(r.Context(), existing.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.maskInstance(stored))
}

// prepareInstanceConfig merges secrets, fills schema defaults and validates
// the plaintext config. Field errors are keyed by JSON pointer.
func (s *Server) prepareInstanceConfig(p *plugin.LoadedPlugin, incoming, stored json.RawMessage) (json.RawMessage, map[string]string) {
	sealed, err := s.Box.SealConfig(incoming, stored, p.SecretFields)
	if err != nil {
		return nil, map[string]string{"": "invalid config: " + err.Error()}
	}
	plain, err := s.Box.OpenConfig(sealed, p.SecretFields)
	if err != nil {
		return nil, map[string]string{"": "could not decrypt stored secret: " + err.Error()}
	}
	var cfg map[string]any
	if len(plain) > 0 {
		if err := json.Unmarshal(plain, &cfg); err != nil {
			return nil, map[string]string{"": "config must be an object"}
		}
	}
	filled := profile.FillDefaults(p.Manifest.ConfigSchema, cfg)
	filledRaw, err := json.Marshal(filled)
	if err != nil {
		return nil, map[string]string{"": "invalid config"}
	}
	fieldErrs := plugin.ConfigFieldErrors(p.Schema, filledRaw)
	if len(fieldErrs) > 0 {
		return nil, fieldErrs
	}
	return sealed, nil
}

func (s *Server) deleteInstance(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetPluginInstance(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin instance not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	refs, err := s.Store.InstanceReferences(r.Context(), id)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if len(refs) > 0 {
		writeError(w, http.StatusConflict, "in_use", "plugin instance is in use",
			map[string]string{"references": strings.Join(refs, ", ")})
		return
	}
	if err := s.Store.DeletePluginInstance(r.Context(), id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) testInstance(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PowerPlantID string `json:"power_plant_id"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, &body) {
			return
		}
	}
	inst, err := s.Store.GetPluginInstance(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin instance not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var plant *model.PowerPlant
	if body.PowerPlantID != "" {
		p, err := s.Store.GetPlant(r.Context(), body.PowerPlantID)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
			return
		}
		if err != nil {
			s.writeInternal(w, r, err)
			return
		}
		plant = &p
	}
	if inst.Type == model.PluginTypeWeather && plant == nil {
		writeValidation(w, "power_plant_id is required to test a weather plugin",
			map[string]string{"power_plant_id": "is required for weather plugins"})
		return
	}
	start := time.Now()
	result, err := s.Host.Test(r.Context(), inst, plant)
	resp := map[string]any{
		"ok":          err == nil,
		"result":      result,
		"error":       "",
		"duration_ms": time.Since(start).Milliseconds(),
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}
