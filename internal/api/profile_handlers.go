package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/store"
)

type profileControlResponse struct {
	ManualOverride bool   `json:"manual_override"`
	LastError      string `json:"last_error"`
	AppliedRunning bool   `json:"applied_running"`
}

type profileResponse struct {
	model.LoadProfile
	Control *profileControlResponse `json:"control"`
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	plantID := r.PathValue("id")
	if _, err := s.Store.GetPlant(r.Context(), plantID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	profiles, err := s.Store.ListProfiles(r.Context(), plantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	out := make([]profileResponse, 0, len(profiles))
	for _, p := range profiles {
		resp := profileResponse{LoadProfile: p}
		if cs, ok, err := s.Store.GetControlState(r.Context(), p.ID); err == nil && ok {
			resp.Control = &profileControlResponse{
				ManualOverride: cs.ManualOverride,
				LastError:      cs.LastError,
				AppliedRunning: cs.AppliedRunning,
			}
		}
		out = append(out, resp)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var p model.LoadProfile
	if !decodeJSON(w, r, &p) {
		return
	}
	p.ID = model.NewID()
	p.PowerPlantID = plant.ID
	p.Priority = 0
	if p.Config == nil {
		p.Config = map[string]any{}
	}
	if errs := s.prepareProfile(r.Context(), plant, &p, nil); len(errs) > 0 {
		writeValidation(w, "invalid load profile", errs)
		return
	}
	stored, err := s.Store.CreateProfile(r.Context(), p)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.afterProfileChange(plant.ID)
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetProfile(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "load profile not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	plant, err := s.Store.GetPlant(r.Context(), existing.PowerPlantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var p model.LoadProfile
	if !decodeJSON(w, r, &p) {
		return
	}
	p.ID = existing.ID
	p.PowerPlantID = existing.PowerPlantID
	p.Priority = existing.Priority
	p.CreatedAt = existing.CreatedAt
	if p.Builtin != existing.Builtin {
		writeValidation(w, "invalid load profile", map[string]string{"builtin": "cannot be changed"})
		return
	}
	if p.Config == nil {
		p.Config = map[string]any{}
	}
	if errs := s.prepareProfile(r.Context(), plant, &p, &existing); len(errs) > 0 {
		writeValidation(w, "invalid load profile", errs)
		return
	}
	if existing.LoadControllerInstanceID != "" && existing.LoadControllerInstanceID != p.LoadControllerInstanceID {
		if s.Controller != nil {
			s.Controller.SwitchOff(r.Context(), existing)
		}
	}
	if err := s.Store.UpdateProfile(r.Context(), p); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.afterProfileChange(plant.ID)
	stored, err := s.Store.GetProfile(r.Context(), p.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

func (s *Server) getProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.GetProfile(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "load profile not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.GetProfile(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "load profile not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	using, err := s.Store.ScenariosUsingProfile(r.Context(), p.PowerPlantID, p.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if len(using) > 0 {
		refs := make([]string, 0, len(using))
		for _, sc := range using {
			refs = append(refs, "scenario:"+sc.Name)
		}
		writeError(w, http.StatusConflict, "in_use", "load profile is used by scenarios",
			map[string]string{"references": strings.Join(refs, ", ")})
		return
	}
	if s.Controller != nil {
		s.Controller.SwitchOff(r.Context(), p)
	}
	if err := s.Store.DeleteProfile(r.Context(), p.ID); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.afterProfileChange(p.PowerPlantID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) orderProfiles(w http.ResponseWriter, r *http.Request) {
	plantID := r.PathValue("id")
	if _, err := s.Store.GetPlant(r.Context(), plantID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	profiles, err := s.Store.ListProfiles(r.Context(), plantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if len(body.IDs) != len(profiles) {
		writeValidation(w, "invalid profile order",
			map[string]string{"ids": "must contain exactly all profile IDs of the power plant"})
		return
	}
	known := map[string]bool{}
	for _, p := range profiles {
		known[p.ID] = true
	}
	seen := map[string]bool{}
	for _, id := range body.IDs {
		if !known[id] || seen[id] {
			writeValidation(w, "invalid profile order",
				map[string]string{"ids": "must contain exactly all profile IDs of the power plant"})
			return
		}
		seen[id] = true
	}
	if err := s.Store.ReorderProfiles(r.Context(), plantID, body.IDs); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.afterProfileChange(plantID)
	updated, err := s.Store.ListProfiles(r.Context(), plantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) resumeProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.GetProfile(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "load profile not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Controller != nil {
		if err := s.Controller.Resume(r.Context(), p); err != nil {
			s.writeInternal(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) afterProfileChange(plantID string) {
	if s.Runner != nil {
		s.Runner.InvalidatePlant(plantID)
		s.Runner.Trigger(plantID)
	}
}

// prepareProfile applies built-in/template rules and validates everything
// that needs the store. existing is nil on create.
func (s *Server) prepareProfile(ctx context.Context, plant model.PowerPlant, p *model.LoadProfile, existing *model.LoadProfile) model.ValidationErrors {
	p.Name = strings.TrimSpace(p.Name)
	if p.Hours == nil {
		p.Hours = []model.TimeWindow{}
	}
	if existing != nil && p.Builtin != existing.Builtin {
		return model.ValidationErrors{"builtin": "cannot be changed"}
	}

	if p.Builtin != "" {
		def, ok := builtin.Get(p.Builtin)
		if !ok {
			return model.ValidationErrors{"builtin": "unknown built-in profile"}
		}
		p.ConfigSchema = def.ConfigSchema
		cfg := profile.FillDefaults(def.ConfigSchema, p.Config)
		p.Config = cfg
		schema, err := plugin.CompileSchema("builtin-"+def.Name, def.ConfigSchema)
		if err != nil {
			return model.ValidationErrors{"config_schema": err.Error()}
		}
		filled, _ := json.Marshal(cfg)
		fieldErrs := plugin.ConfigFieldErrors(schema, filled)
		errs := model.ValidationErrors{}
		for pointer, msg := range fieldErrs {
			errs.Add("config"+pointer, msg)
		}
		if _, defErr := def.New(cfg); defErr != nil {
			errs.Add("config", defErr.Error())
		}
		p.PowerExpression = ""
		if def.Mandatory {
			p.Hours = []model.TimeWindow{}
			p.MaxEnergy = nil
			p.Flexible = false
			p.MinStateOfChargePct = 0
			p.LoadControllerInstanceID = ""
		}
		for k, v := range p.Validate() {
			errs.Add(k, v)
		}
		s.checkProfileCommon(ctx, plant, p, errs)
		if def.Kind == builtin.KindBaseLoad && p.Enabled {
			s.checkOneBaseLoad(ctx, plant, p, errs)
		}
		return errs
	}

	// Regular profile.
	errs := model.ValidationErrors{}
	if len(p.PowerExpression) == 0 {
		errs.Add("power_expression", "is required")
	} else if _, err := profile.CheckPower(p.PowerExpression, p.Config, previewSamples(50)); err != nil {
		errs.Add("power_expression", err.Error())
	}
	if len(p.ConfigSchema) > 0 && string(p.ConfigSchema) != "null" {
		if containsSecretMarker(p.ConfigSchema) {
			errs.Add("config_schema", "secret fields are not allowed on load profiles")
		} else {
			schema, err := plugin.CompileSchema("profile", p.ConfigSchema)
			if err != nil {
				errs.Add("config_schema", err.Error())
			} else {
				cfg := profile.FillDefaults(p.ConfigSchema, p.Config)
				p.Config = cfg
				filled, _ := json.Marshal(cfg)
				for pointer, msg := range plugin.ConfigFieldErrors(schema, filled) {
					errs.Add("config"+pointer, msg)
				}
				if len(p.PowerExpression) > 0 {
					if _, err := profile.CheckPower(p.PowerExpression, p.Config, previewSamples(50)); err != nil {
						errs.Add("power_expression", err.Error())
					}
				}
			}
		}
	}
	for k, v := range p.Validate() {
		errs.Add(k, v)
	}
	s.checkProfileCommon(ctx, plant, p, errs)
	return errs
}

func previewSamples(soc float64) []profile.Data {
	_, samples := profile.PreviewSamples(soc)
	return samples
}

func (s *Server) checkProfileCommon(ctx context.Context, plant model.PowerPlant, p *model.LoadProfile, errs model.ValidationErrors) {
	if p.LoadControllerInstanceID != "" {
		inst, err := s.Store.GetPluginInstance(ctx, p.LoadControllerInstanceID)
		if errors.Is(err, store.ErrNotFound) {
			errs.Add("load_controller_instance_id", "does not exist")
		} else if err != nil {
			errs.Add("load_controller_instance_id", "could not be loaded")
		} else if inst.Type != model.PluginTypeLoadController {
			errs.Add("load_controller_instance_id", "is not a load controller plugin instance")
		}
	}
	profiles, err := s.Store.ListProfiles(ctx, plant.ID)
	if err == nil {
		for _, other := range profiles {
			if other.ID == p.ID {
				continue
			}
			if strings.EqualFold(other.Name, p.Name) {
				errs.Add("name", "must be unique within the power plant")
				break
			}
		}
	}
	if !p.Enabled {
		return
	}
}

func (s *Server) checkOneBaseLoad(ctx context.Context, plant model.PowerPlant, p *model.LoadProfile, errs model.ValidationErrors) {
	profiles, err := s.Store.ListProfiles(ctx, plant.ID)
	if err != nil {
		return
	}
	for _, other := range profiles {
		if other.ID == p.ID || !other.Enabled || other.Builtin == "" {
			continue
		}
		def, ok := builtin.Get(other.Builtin)
		if ok && def.Kind == builtin.KindBaseLoad {
			errs.Add("builtin", "only one base load profile may be enabled")
			return
		}
	}
}

func containsSecretMarker(raw json.RawMessage) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	return hasSecret(v)
}

func hasSecret(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		if s, _ := t["x-secret"].(bool); s {
			return true
		}
		for _, child := range t {
			if hasSecret(child) {
				return true
			}
		}
	case []any:
		for _, child := range t {
			if hasSecret(child) {
				return true
			}
		}
	}
	return false
}

func (s *Server) validatePowerExpression(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PowerExpression string         `json:"power_expression"`
		Config          map[string]any `json:"config"`
		PowerPlantID    string         `json:"power_plant_id"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.Config == nil {
		body.Config = map[string]any{}
	}
	soc := 50.0
	if body.PowerPlantID != "" {
		if snap, ok, err := s.Store.LatestPlantSnapshot(r.Context(), body.PowerPlantID); err == nil && ok {
			soc = snap.StateOfChargePct
		}
	}
	labels, samples := profile.PreviewSamples(soc)
	results, err := profile.CheckPower(body.PowerExpression, body.Config, samples)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	preview := make([]map[string]any, 0, len(results))
	for i, label := range labels {
		preview = append(preview, map[string]any{"label": label, "power_w": results[i]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "error": "", "preview": preview})
}

func (s *Server) listBuiltinProfiles(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, builtin.List())
}

func (s *Server) listTemplates(w http.ResponseWriter, r *http.Request) {
	templates, err := profile.Templates()
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(templates))
	for _, t := range templates {
		out = append(out, map[string]any{
			"name":          t.Name,
			"title":         t.Title,
			"description":   t.Description,
			"config_schema": t.ConfigSchema,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) instantiateTemplate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	templates, err := profile.Templates()
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var tpl *profile.Template
	for i := range templates {
		if templates[i].Name == name {
			tpl = &templates[i]
			break
		}
	}
	if tpl == nil {
		writeError(w, http.StatusNotFound, "not_found", "template not found", nil)
		return
	}
	var body struct {
		Config map[string]any `json:"config"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	draft, err := profile.Instantiate(*tpl, body.Config)
	if err != nil {
		writeValidation(w, "invalid template configuration", map[string]string{"config": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, draft)
}
