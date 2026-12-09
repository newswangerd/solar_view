package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"solarview/internal/forecast"
	"solarview/internal/model"
	"solarview/internal/store"
)

func (s *Server) listScenarios(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	scenarios, err := s.Store.ListScenarios(r.Context(), plant.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, scenarios)
}

func (s *Server) createScenario(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var sc model.Scenario
	if !decodeJSON(w, r, &sc) {
		return
	}
	sc.ID = ""
	sc.PowerPlantID = plant.ID
	sc.Activation = nil
	sc.FinishedAt = nil
	if sc.Loads == nil {
		sc.Loads = []model.ScenarioLoad{}
	}
	if errs := s.prepareScenario(r.Context(), plant, &sc, ""); len(errs) > 0 {
		writeValidation(w, "invalid scenario", errs)
		return
	}
	stored, err := s.Store.CreateScenario(r.Context(), sc)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) getScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sc)
}

func (s *Server) updateScenario(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if existing.Activation != nil {
		writeError(w, http.StatusConflict, "conflict", "deactivate the scenario before editing it", nil)
		return
	}
	var sc model.Scenario
	if !decodeJSON(w, r, &sc) {
		return
	}
	sc.ID = existing.ID
	sc.PowerPlantID = existing.PowerPlantID
	sc.Activation = existing.Activation
	sc.FinishedAt = existing.FinishedAt
	sc.CreatedAt = existing.CreatedAt
	if sc.Loads == nil {
		sc.Loads = []model.ScenarioLoad{}
	}
	if errs := s.prepareScenario(r.Context(), model.PowerPlant{ID: existing.PowerPlantID}, &sc, existing.ID); len(errs) > 0 {
		writeValidation(w, "invalid scenario", errs)
		return
	}
	if err := s.Store.UpdateScenario(r.Context(), sc); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	stored, err := s.Store.GetScenario(r.Context(), sc.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

func (s *Server) deleteScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if err := s.Store.DeleteScenario(r.Context(), sc.ID); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if sc.Activation != nil && s.Runner != nil {
		s.Runner.Trigger(sc.PowerPlantID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeStartDay decodes the optional {"start_day": "YYYY-MM-DD"} body. An
// empty body counts as {}.
func decodeStartDay(w http.ResponseWriter, r *http.Request) (string, bool) {
	if r.ContentLength == 0 {
		return "", true
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	var body struct {
		StartDay string `json:"start_day"`
	}
	if err := dec.Decode(&body); err != nil {
		if errors.Is(err, io.EOF) {
			return "", true
		}
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error(), nil)
		return "", false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "bad_request", "body must contain a single JSON value", nil)
		return "", false
	}
	return body.StartDay, true
}

// resolveStartDay defaults an empty start day to the plant's current local day
// and checks the allowed range.
func resolveStartDay(plant model.PowerPlant, raw string) (string, model.ValidationErrors) {
	loc := plant.Location()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	if raw == "" {
		return today.Format("2006-01-02"), nil
	}
	day, err := time.ParseInLocation("2006-01-02", raw, loc)
	errs := model.ValidationErrors{}
	if err != nil || day.Format("2006-01-02") != raw || day.Before(today) || day.After(today.AddDate(0, 0, 13)) {
		errs.Add("start_day", "must be a date from today to 13 days ahead")
		return "", errs
	}
	return raw, nil
}

// activeProfileConflict reports a profile loaded by another active scenario.
func (s *Server) activeProfileConflict(ctx context.Context, sc model.Scenario) (string, bool, error) {
	active, err := s.Store.ActiveScenarios(ctx, sc.PowerPlantID)
	if err != nil {
		return "", false, err
	}
	for _, l := range sc.Loads {
		if l.Kind != model.ScenarioLoadProfile || l.ProfileID == "" {
			continue
		}
		for _, other := range active {
			if other.ID == sc.ID {
				continue
			}
			for _, ol := range other.Loads {
				if ol.Kind != model.ScenarioLoadProfile || ol.ProfileID != l.ProfileID {
					continue
				}
				name := l.ProfileID
				if p, err := s.Store.GetProfile(ctx, l.ProfileID); err == nil {
					name = p.Name
				}
				msg := fmt.Sprintf("load profile %q is already used by active scenario %q", name, other.Name)
				return msg, true, nil
			}
		}
	}
	return "", false, nil
}

func (s *Server) simulateScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if sc.Activation != nil {
		writeError(w, http.StatusConflict, "conflict", "scenario is active; its loads are already in the forecast", nil)
		return
	}
	raw, ok := decodeStartDay(w, r)
	if !ok {
		return
	}
	plant, err := s.Store.GetPlant(r.Context(), sc.PowerPlantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	startDay, errs := resolveStartDay(plant, raw)
	if len(errs) > 0 {
		writeValidation(w, "invalid start day", errs)
		return
	}
	if msg, found, err := s.activeProfileConflict(r.Context(), sc); err != nil {
		s.writeInternal(w, r, err)
		return
	} else if found {
		writeError(w, http.StatusConflict, "conflict", msg, nil)
		return
	}
	if s.Runner == nil {
		writeError(w, http.StatusInternalServerError, "internal", "internal server error", nil)
		return
	}
	sim, err := s.Runner.Simulate(r.Context(), sc.PowerPlantID, sc, startDay)
	if errors.Is(err, forecast.ErrNoData) {
		writeError(w, http.StatusNotFound, "no_data", "no snapshot is available yet", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sim)
}

func (s *Server) activateScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if sc.Activation != nil {
		writeError(w, http.StatusConflict, "conflict", "scenario is already active", nil)
		return
	}
	raw, ok := decodeStartDay(w, r)
	if !ok {
		return
	}
	plant, err := s.Store.GetPlant(r.Context(), sc.PowerPlantID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	startDay, errs := resolveStartDay(plant, raw)
	if len(errs) > 0 {
		writeValidation(w, "invalid start day", errs)
		return
	}
	if msg, found, err := s.activeProfileConflict(r.Context(), sc); err != nil {
		s.writeInternal(w, r, err)
		return
	} else if found {
		writeError(w, http.StatusConflict, "conflict", msg, nil)
		return
	}
	a := &model.ScenarioActivation{StartDay: startDay, ActivatedAt: time.Now().UTC()}
	if err := s.Store.SetScenarioActivation(r.Context(), sc.ID, a, nil); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Runner != nil {
		s.Runner.Trigger(sc.PowerPlantID)
	}
	stored, err := s.Store.GetScenario(r.Context(), sc.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

func (s *Server) deactivateScenario(w http.ResponseWriter, r *http.Request) {
	sc, err := s.Store.GetScenario(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "scenario not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if sc.Activation != nil {
		if err := s.Store.SetScenarioActivation(r.Context(), sc.ID, nil, nil); err != nil {
			s.writeInternal(w, r, err)
			return
		}
		if s.Runner != nil {
			s.Runner.Trigger(sc.PowerPlantID)
		}
	}
	stored, err := s.Store.GetScenario(r.Context(), sc.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

// prepareScenario runs the model rules plus the store checks from
// docs/spec/02-data.md § Scenario. existingID is excluded from the name check.
func (s *Server) prepareScenario(ctx context.Context, plant model.PowerPlant, sc *model.Scenario, existingID string) model.ValidationErrors {
	errs := sc.Validate()
	scenarios, err := s.Store.ListScenarios(ctx, plant.ID)
	if err == nil {
		for _, other := range scenarios {
			if other.ID != existingID && strings.EqualFold(other.Name, sc.Name) {
				errs.Add("name", "must be unique within the power plant")
				break
			}
		}
	}
	for i, l := range sc.Loads {
		if l.Kind != model.ScenarioLoadProfile || l.ProfileID == "" {
			continue
		}
		p, err := s.Store.GetProfile(ctx, l.ProfileID)
		path := fmt.Sprintf("loads[%d].profile_id", i)
		switch {
		case errors.Is(err, store.ErrNotFound) || (err == nil && p.PowerPlantID != plant.ID):
			errs.Add(path, "does not exist")
		case err != nil:
			errs.Add(path, "could not be loaded")
		case p.Builtin != "":
			errs.Add(path, "must be a regular load profile")
		}
	}
	return errs
}
