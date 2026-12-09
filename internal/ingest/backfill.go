package ingest

import (
	"context"
	"fmt"
	"sort"
	"time"

	"solarview/internal/model"
)

// HistoryBackfillRange is how much past history is loaded for a newly created
// power plant.
const HistoryBackfillRange = 7 * 24 * time.Hour

// BackfillPlant loads up to a week of historical data for a plant when the
// plant has no snapshots yet. It is used after creating a plant so a new
// installation does not start with an empty history.
func (s *Scheduler) BackfillPlant(ctx context.Context, plantID string) error {
	return s.backfillPlant(ctx, plantID, false)
}

// ForceBackfillPlant loads up to a week of historical data even when the
// plant already has snapshots. Used by the manual backfill endpoint.
func (s *Scheduler) ForceBackfillPlant(ctx context.Context, plantID string) error {
	return s.backfillPlant(ctx, plantID, true)
}

func (s *Scheduler) plantsWithoutHistory(ctx context.Context) []string {
	plants, err := s.Store.ListPlants(ctx)
	if err != nil {
		s.Log.Error("loading plants for history backfill", "err", err)
		return nil
	}
	var missing []string
	for _, plant := range plants {
		if _, ok, err := s.Store.LatestPlantSnapshot(ctx, plant.ID); err != nil {
			s.Log.Error("checking plant history", "plant_id", plant.ID, "err", err)
		} else if !ok {
			missing = append(missing, plant.ID)
		}
	}
	return missing
}

func (s *Scheduler) backfillPlant(ctx context.Context, plantID string, force bool) error {
	s.backfillMu.Lock()
	defer s.backfillMu.Unlock()

	if !force {
		if _, ok, err := s.Store.LatestPlantSnapshot(ctx, plantID); err != nil {
			return err
		} else if ok {
			return nil
		}
	}
	if s.Host == nil {
		return fmt.Errorf("history backfill: plugin host is not configured")
	}

	plant, err := s.Store.GetPlant(ctx, plantID)
	if err != nil {
		return err
	}
	now := s.now()
	from := now.Add(-HistoryBackfillRange)

	type inverterHistory struct {
		instance model.PluginInstance
		weight   float64
		snaps    []model.InverterSnapshot
	}
	var histories []inverterHistory
	for _, link := range plant.Inverters {
		inst, err := s.Store.GetPluginInstance(ctx, link.PluginInstanceID)
		if err != nil {
			return fmt.Errorf("loading inverter instance for history: %w", err)
		}
		if !inst.Runnable() || inst.Type != model.PluginTypeInverter {
			continue
		}
		snaps, err := s.Host.FetchInverter(ctx, inst, from, now)
		if err != nil {
			return fmt.Errorf("fetching inverter history for %s: %w", inst.Name, err)
		}
		valid := make([]model.InverterSnapshot, 0, len(snaps))
		for _, snap := range snaps {
			if reason := invalidHistoricalSnapshot(snap, from, now); reason != "" {
				s.Log.Warn("dropping historical inverter snapshot",
					"instance_id", inst.ID, "timestamp", snap.Timestamp, "reason", reason)
				continue
			}
			valid = append(valid, snap)
		}
		if len(valid) == 0 {
			return fmt.Errorf("inverter %s returned no historical snapshots", inst.Name)
		}
		histories = append(histories, inverterHistory{
			instance: inst,
			weight:   link.BatteryCapacityWh,
			snaps:    valid,
		})
	}
	if len(histories) == 0 {
		return nil
	}

	series := make([][]model.InverterSnapshot, 0, len(histories))
	weights := make([]float64, 0, len(histories))
	for _, history := range histories {
		series = append(series, history.snaps)
		weights = append(weights, history.weight)
	}
	plantSnaps := buildHistoricalPlantSnapshots(plantID, series, weights)
	if len(plantSnaps) == 0 {
		return fmt.Errorf("no combined historical snapshots could be built")
	}

	for _, history := range histories {
		if err := s.Store.InsertInverterSnapshots(ctx, history.snaps); err != nil {
			return fmt.Errorf("storing inverter history: %w", err)
		}
	}
	if err := s.Store.UpsertPlantSnapshots(ctx, plantSnaps); err != nil {
		return fmt.Errorf("storing plant history: %w", err)
	}
	for _, hour := range uniqueHours(plantSnaps) {
		if err := s.Store.RollupHour(ctx, plantID, hour); err != nil {
			return fmt.Errorf("rolling up historical hour %s: %w", hour.Format(time.RFC3339), err)
		}
	}

	// Weather history is useful for calibration and forecast accuracy. A
	// failure here must not discard the plant history that was just loaded.
	s.backfillWeather(ctx, plant, from, now)
	if s.Calibrator != nil {
		if err := s.Calibrator.Run(ctx, plantID); err != nil {
			s.Log.Warn("calibrating plant after history backfill", "plant_id", plantID, "err", err)
		}
	}
	if inv, ok := s.Runner.(interface{ InvalidatePlant(string) }); ok {
		inv.InvalidatePlant(plantID)
	}
	if s.Runner != nil {
		s.Runner.Trigger(plantID)
	}
	s.Log.Info("plant history backfilled", "plant_id", plantID,
		"from", from, "to", now, "snapshots", len(plantSnaps))
	return nil
}

func (s *Scheduler) backfillWeather(ctx context.Context, plant model.PowerPlant, from, to time.Time) {
	if plant.WeatherPluginInstanceID == "" || s.Host == nil {
		return
	}
	inst, err := s.Store.GetPluginInstance(ctx, plant.WeatherPluginInstanceID)
	if err != nil || !inst.Runnable() || inst.Type != model.PluginTypeWeather {
		return
	}
	horizon := time.Duration(plant.Forecast.HorizonHours) * time.Hour
	if horizon <= 0 {
		horizon = 168 * time.Hour
	}
	// Include forecast data when backfilling so a fresh installation also has
	// weather for its first forecast runs.
	snaps, err := s.Host.FetchWeather(ctx, inst, plant, from, to.Add(horizon+24*time.Hour))
	if err != nil {
		s.Log.Warn("backfilling weather history", "plant_id", plant.ID, "err", err)
		return
	}
	valid := make([]model.WeatherSnapshot, 0, len(snaps))
	for _, snap := range snaps {
		if invalidWeatherSnapshot(snap) != "" {
			continue
		}
		snap.Source = inst.PluginName
		snap.PowerPlantID = plant.ID
		valid = append(valid, snap)
	}
	if len(valid) == 0 {
		return
	}
	if err := s.Store.UpsertWeatherSnapshots(ctx, valid); err != nil {
		s.Log.Warn("storing weather history", "plant_id", plant.ID, "err", err)
	}
}

func invalidHistoricalSnapshot(snap model.InverterSnapshot, from, to time.Time) string {
	switch {
	case snap.Timestamp.After(to.Add(2 * time.Minute)):
		return "timestamp is in the future"
	case snap.Timestamp.Before(from):
		return "timestamp is before the requested history range"
	case snap.StateOfChargePct < 0 || snap.StateOfChargePct > 100:
		return "state of charge outside 0-100"
	case !finite(snap.PVPowerW) || !finite(snap.LoadPowerW) || !finite(snap.BatteryPowerW):
		return "power value is not finite"
	}
	return ""
}

// buildHistoricalPlantSnapshots combines per-inverter histories into plant
// snapshots. A single inverter keeps every sample. With several inverters the
// snapshots are grouped by UTC hour so data from all inverters can be matched.
func buildHistoricalPlantSnapshots(plantID string, series [][]model.InverterSnapshot, weights []float64) []model.PlantSnapshot {
	if len(series) == 0 {
		return nil
	}
	if len(series) == 1 {
		snaps := dedupeInverterSnapshots(series[0])
		out := make([]model.PlantSnapshot, 0, len(snaps))
		for _, snap := range snaps {
			w := 0.0
			if len(weights) > 0 {
				w = weights[0]
			}
			combined := Combine(plantID, []model.InverterSnapshot{snap}, []float64{w})
			combined.Backfilled = true
			out = append(out, combined)
		}
		return out
	}

	byHour := make([]map[int64]model.InverterSnapshot, len(series))
	union := map[int64]bool{}
	for i, snaps := range series {
		byHour[i] = map[int64]model.InverterSnapshot{}
		for _, snap := range snaps {
			hour := snap.Timestamp.UTC().Truncate(time.Hour).UnixMilli()
			cur, ok := byHour[i][hour]
			if !ok || snap.Timestamp.After(cur.Timestamp) {
				byHour[i][hour] = snap
				union[hour] = true
			}
		}
	}
	hours := make([]int64, 0, len(union))
	for hour := range union {
		hours = append(hours, hour)
	}
	sort.Slice(hours, func(i, j int) bool { return hours[i] < hours[j] })

	out := make([]model.PlantSnapshot, 0, len(hours))
	for _, hour := range hours {
		group := make([]model.InverterSnapshot, 0, len(series))
		groupWeights := make([]float64, 0, len(series))
		complete := true
		for i := range series {
			snap, ok := byHour[i][hour]
			if !ok {
				complete = false
				break
			}
			w := 0.0
			if i < len(weights) {
				w = weights[i]
			}
			group = append(group, snap)
			groupWeights = append(groupWeights, w)
		}
		if complete {
			combined := Combine(plantID, group, groupWeights)
			combined.Backfilled = true
			out = append(out, combined)
		}
	}
	return out
}

func dedupeInverterSnapshots(snaps []model.InverterSnapshot) []model.InverterSnapshot {
	byTime := map[int64]model.InverterSnapshot{}
	for _, snap := range snaps {
		byTime[snap.Timestamp.UnixMilli()] = snap
	}
	out := make([]model.InverterSnapshot, 0, len(byTime))
	for _, snap := range byTime {
		out = append(out, snap)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Timestamp.Before(out[j].Timestamp) })
	return out
}

func uniqueHours(snaps []model.PlantSnapshot) []time.Time {
	byHour := map[int64]time.Time{}
	for _, snap := range snaps {
		hour := snap.Timestamp.UTC().Truncate(time.Hour)
		byHour[hour.UnixMilli()] = hour
	}
	out := make([]time.Time, 0, len(byHour))
	for _, hour := range byHour {
		out = append(out, hour)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}
