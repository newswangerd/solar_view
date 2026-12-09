package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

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
