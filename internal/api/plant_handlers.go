package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"solarview/internal/baseload"
	"solarview/internal/forecast"
	"solarview/internal/model"
	"solarview/internal/store"
	"solarview/internal/tz"
)

func (s *Server) listPlants(w http.ResponseWriter, r *http.Request) {
	plants, err := s.Store.ListPlants(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(plants))
	for _, p := range plants {
		out = append(out, s.plantSummary(r.Context(), p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) plantSummary(ctx context.Context, p model.PowerPlant) map[string]any {
	summary := map[string]any{
		"id":                 p.ID,
		"name":               p.Name,
		"time_zone":          p.TimeZone,
		"latest_snapshot":    nil,
		"forecast_summary":   nil,
		"active_alert_count": 0,
	}
	if snap, ok, err := s.Store.LatestPlantSnapshot(ctx, p.ID); err == nil && ok {
		summary["latest_snapshot"] = snap
	}
	if f, err := s.Store.GetForecast(ctx, p.ID); err == nil && len(f.Steps) > 0 {
		minSOC := f.StartSOCPct
		minTime := f.Steps[0].Time
		for _, step := range f.Steps {
			if step.StateOfChargeEndPct < minSOC {
				minSOC = step.StateOfChargeEndPct
				minTime = step.Time
			}
		}
		var next *model.Event
		now := time.Now().UTC()
		for i := range f.Events {
			if !f.Events[i].Time.Before(now) {
				next = &f.Events[i]
				break
			}
		}
		summary["forecast_summary"] = map[string]any{
			"generated_at": f.GeneratedAt,
			"stale":        f.Stale,
			"min_soc_pct":  minSOC,
			"min_soc_time": minTime,
			"next_event":   next,
		}
	}
	summary["active_alert_count"] = s.activeAlertCount(ctx, p)
	return summary
}

func (s *Server) referencedInstanceIDs(ctx context.Context, p model.PowerPlant) map[string]bool {
	ids := map[string]bool{}
	for _, link := range p.Inverters {
		ids[link.PluginInstanceID] = true
	}
	if p.WeatherPluginInstanceID != "" {
		ids[p.WeatherPluginInstanceID] = true
	}
	for _, rule := range p.AlertRules {
		for _, id := range rule.PluginInstanceIDs {
			ids[id] = true
		}
	}
	if profiles, err := s.Store.ListProfiles(ctx, p.ID); err == nil {
		for _, profile := range profiles {
			if profile.LoadControllerInstanceID != "" {
				ids[profile.LoadControllerInstanceID] = true
			}
		}
	}
	return ids
}

func (s *Server) activeAlertCount(ctx context.Context, p model.PowerPlant) int {
	alerts, err := s.Store.ListAlerts(ctx, "", model.AlertStateActive, 0)
	if err != nil {
		return 0
	}
	refs := s.referencedInstanceIDs(ctx, p)
	count := 0
	for _, a := range alerts {
		if a.PowerPlantID == p.ID {
			count++
		} else if a.Type == model.AlertPluginError && refs[a.SubjectID] {
			count++
		}
	}
	return count
}

func (s *Server) getPlant(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) createPlant(w http.ResponseWriter, r *http.Request) {
	var p model.PowerPlant
	if !decodeJSON(w, r, &p) {
		return
	}
	p.ID = model.NewID()
	p.CalibrationFactor = 1
	if errs := s.preparePlant(r.Context(), &p); len(errs) > 0 {
		writeValidation(w, "invalid power plant", errs)
		return
	}
	if err := s.Store.CreatePlant(r.Context(), p); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.backfillPlant(r.Context(), p.ID)
	s.afterPlantChange(p.ID)
	stored, err := s.Store.GetPlant(r.Context(), p.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, stored)
}

func (s *Server) updatePlant(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	var p model.PowerPlant
	if !decodeJSON(w, r, &p) {
		return
	}
	p.ID = existing.ID
	p.CreatedAt = existing.CreatedAt
	p.CalibrationFactor = existing.CalibrationFactor
	if errs := s.preparePlant(r.Context(), &p); len(errs) > 0 {
		writeValidation(w, "invalid power plant", errs)
		return
	}
	if err := s.Store.UpdatePlant(r.Context(), p); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	s.backfillPlant(r.Context(), p.ID)
	s.afterPlantChange(p.ID)
	stored, err := s.Store.GetPlant(r.Context(), p.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, stored)
}

// preparePlant applies defaults and validates, including reference checks.
func (s *Server) preparePlant(ctx context.Context, p *model.PowerPlant) model.ValidationErrors {
	if p.TimeZone == "" {
		if name, err := tz.Lookup(p.Latitude, p.Longitude); err == nil {
			p.TimeZone = name
		}
	}
	p.ApplyDefaults()
	errs := p.Validate()
	for i, link := range p.Inverters {
		inst, err := s.Store.GetPluginInstance(ctx, link.PluginInstanceID)
		if errors.Is(err, store.ErrNotFound) {
			errs.Add("inverters["+strconv.Itoa(i)+"].plugin_instance_id", "does not exist")
			continue
		}
		if err != nil {
			errs.Add("inverters["+strconv.Itoa(i)+"].plugin_instance_id", "could not be loaded")
			continue
		}
		if inst.Type != model.PluginTypeInverter {
			errs.Add("inverters["+strconv.Itoa(i)+"].plugin_instance_id", "is not an inverter plugin instance")
		}
	}
	if p.WeatherPluginInstanceID != "" {
		inst, err := s.Store.GetPluginInstance(ctx, p.WeatherPluginInstanceID)
		if errors.Is(err, store.ErrNotFound) {
			errs.Add("weather_plugin_instance_id", "does not exist")
		} else if err != nil {
			errs.Add("weather_plugin_instance_id", "could not be loaded")
		} else if inst.Type != model.PluginTypeWeather {
			errs.Add("weather_plugin_instance_id", "is not a weather plugin instance")
		}
	}
	for i, rule := range p.AlertRules {
		for _, id := range rule.PluginInstanceIDs {
			inst, err := s.Store.GetPluginInstance(ctx, id)
			if errors.Is(err, store.ErrNotFound) {
				errs.Add("alert_rules["+strconv.Itoa(i)+"].plugin_instance_ids", "contains an unknown instance")
				continue
			}
			if err != nil {
				errs.Add("alert_rules["+strconv.Itoa(i)+"].plugin_instance_ids", "could not be loaded")
				continue
			}
			if inst.Type != model.PluginTypeAlert {
				errs.Add("alert_rules["+strconv.Itoa(i)+"].plugin_instance_ids", "contains a non-alert instance")
			}
		}
	}
	return errs
}

func (s *Server) afterPlantChange(id string) {
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	if s.Runner != nil {
		s.Runner.InvalidatePlant(id)
		s.Runner.Trigger(id)
	}
}

// backfillPlant loads a week of plugin history when the plant has never had a
// snapshot. It is done before normal polling starts so a newly created plant
// does not race its first live sample against its initial history. Failures are
// logged and do not block plant creation.
func (s *Server) backfillPlant(ctx context.Context, id string) {
	if s.Scheduler == nil {
		return
	}
	backfillCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := s.Scheduler.BackfillPlant(backfillCtx, id); err != nil {
		s.Log.Warn("backfilling plant history", "plant_id", id, "err", err)
	}
}

func (s *Server) deletePlant(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Store.GetPlant(r.Context(), id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Controller != nil {
		if profiles, err := s.Store.ListProfiles(r.Context(), id); err == nil {
			for _, p := range profiles {
				if p.LoadControllerInstanceID != "" {
					s.Controller.SwitchOff(r.Context(), p)
				}
			}
		}
	}
	if err := s.Store.DeletePlant(r.Context(), id); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Scheduler != nil {
		s.Scheduler.Reload()
	}
	if s.Runner != nil {
		s.Runner.InvalidatePlant(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

func rangeParams(w http.ResponseWriter, r *http.Request, defaultSpan time.Duration) (time.Time, time.Time, bool) {
	now := time.Now().UTC()
	from := now.Add(-defaultSpan)
	to := now
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid from timestamp", map[string]string{"from": "must be RFC 3339"})
			return time.Time{}, time.Time{}, false
		}
		from = t.UTC()
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid to timestamp", map[string]string{"to": "must be RFC 3339"})
			return time.Time{}, time.Time{}, false
		}
		to = t.UTC()
	}
	if !to.After(from) {
		writeError(w, http.StatusBadRequest, "bad_request", "to must be after from", nil)
		return time.Time{}, time.Time{}, false
	}
	return from, to, true
}

func (s *Server) getSnapshots(w http.ResponseWriter, r *http.Request) {
	plantID := r.PathValue("id")
	if _, err := s.Store.GetPlant(r.Context(), plantID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	from, to, ok := rangeParams(w, r, 24*time.Hour)
	if !ok {
		return
	}
	resolution := r.URL.Query().Get("resolution")
	switch resolution {
	case "", "raw", "hourly":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "resolution must be raw or hourly", nil)
		return
	}
	span := to.Sub(from)
	if resolution == "raw" && span > 3*24*time.Hour {
		writeError(w, http.StatusBadRequest, "bad_request", "raw resolution is only available for ranges up to 3 days", nil)
		return
	}
	if resolution == "" {
		if span <= 2*24*time.Hour {
			resolution = "raw"
		} else {
			resolution = "hourly"
		}
	}
	if resolution == "raw" {
		snaps, err := s.Store.PlantSnapshots(r.Context(), plantID, from, to)
		if err != nil {
			s.writeInternal(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, snaps)
		return
	}
	rows, err := s.Store.PlantHourly(r.Context(), plantID, from, to)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) getWeather(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	horizon := time.Duration(plant.Forecast.HorizonHours) * time.Hour
	if horizon <= 0 {
		horizon = 168 * time.Hour
	}
	now := time.Now().UTC()
	from := now.Add(-48 * time.Hour)
	to := now.Add(horizon)
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid from timestamp", nil)
			return
		}
		from = t.UTC()
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid to timestamp", nil)
			return
		}
		to = t.UTC()
	}
	snaps, err := s.Store.WeatherForRange(r.Context(), plant.ID, from, to)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, snaps)
}

func (s *Server) getForecast(w http.ResponseWriter, r *http.Request) {
	f, err := s.Store.GetForecast(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no_data", "no forecast is available yet", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) runForecast(w http.ResponseWriter, r *http.Request) {
	f, err := s.Runner.RunNow(r.Context(), r.PathValue("id"))
	if errors.Is(err, forecast.ErrNoData) {
		writeError(w, http.StatusNotFound, "no_data", "no snapshot is available yet", nil)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// backfillPlantHistory force-loads up to a week of history from the plant's
// plugins, even when snapshots already exist.
func (s *Server) backfillPlantHistory(w http.ResponseWriter, r *http.Request) {
	plantID := r.PathValue("id")
	if _, err := s.Store.GetPlant(r.Context(), plantID); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	} else if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	if s.Scheduler == nil {
		writeError(w, http.StatusInternalServerError, "internal", "history backfill is unavailable", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.Scheduler.ForceBackfillPlant(ctx, plantID); err != nil {
		s.Log.Warn("manual plant history backfill failed", "plant_id", plantID, "err", err)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	if _, ok, err := s.Store.LatestPlantSnapshot(ctx, plantID); err != nil {
		s.writeInternal(w, r, err)
		return
	} else if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": "no history was available from the plant's plugins",
		})
		return
	}
	if s.Runner != nil {
		s.Runner.InvalidatePlant(plantID)
		s.Runner.Trigger(plantID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "error": ""})
}

func (s *Server) getAccuracy(w http.ResponseWriter, r *http.Request) {
	days := 14
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 400 {
			writeError(w, http.StatusBadRequest, "bad_request", "days must be between 1 and 400", nil)
			return
		}
		days = n
	}
	now := time.Now().UTC()
	rows, err := s.Store.Accuracy(r.Context(), r.PathValue("id"), now.AddDate(0, 0, -days), now)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func (s *Server) getBaseLoad(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	profiles, err := s.Store.ListProfiles(r.Context(), plant.ID)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	now := time.Now().UTC()
	result, err := baseload.Compute(r.Context(), s.Store, plant, profiles, now)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) getPlantAlerts(w http.ResponseWriter, r *http.Request) {
	plant, err := s.Store.GetPlant(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "power plant not found", nil)
		return
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "", "active", "resolved", "all":
	default:
		writeError(w, http.StatusBadRequest, "bad_request", "state must be active, resolved or all", nil)
		return
	}
	filter := state
	if filter == "all" {
		filter = ""
	}
	plantAlerts, err := s.Store.ListAlerts(r.Context(), plant.ID, filter, 0)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	pluginAlerts, err := s.Store.ListAlerts(r.Context(), "", filter, 0)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	refs := s.referencedInstanceIDs(r.Context(), plant)
	out := append([]model.Alert{}, plantAlerts...)
	for _, a := range pluginAlerts {
		if a.Type == model.AlertPluginError && refs[a.SubjectID] {
			out = append(out, a)
		}
	}
	sortAlerts(out)
	writeJSON(w, http.StatusOK, out)
}

func sortAlerts(alerts []model.Alert) {
	sort.SliceStable(alerts, func(i, j int) bool {
		return alerts[i].LastSeenAt.After(alerts[j].LastSeenAt)
	})
}
