package ingest

import (
	"context"
	"time"

	"solarview/internal/model"
)

// AggregateMaxAge is how recent each inverter's snapshot must be to be combined.
const AggregateMaxAge = 5 * time.Minute

// aggregatePlant combines the latest inverter snapshots into a plant
// snapshot. See docs/spec/04-ingestion.md § Plant aggregation.
func (s *Scheduler) aggregatePlant(ctx context.Context, plantID string) error {
	plant, err := s.Store.GetPlant(ctx, plantID)
	if err != nil {
		return err
	}
	now := s.now()
	var snaps []model.InverterSnapshot
	var weights []float64
	for _, link := range plant.Inverters {
		inst, err := s.Store.GetPluginInstance(ctx, link.PluginInstanceID)
		if err != nil || !inst.Runnable() || inst.Type != model.PluginTypeInverter {
			continue
		}
		snap, ok, err := s.Store.LatestInverterSnapshot(ctx, inst.ID, now.Add(-AggregateMaxAge))
		if err != nil {
			return err
		}
		if !ok {
			return nil // incomplete data; stale_data will flag it if it persists
		}
		snaps = append(snaps, snap)
		weights = append(weights, link.BatteryCapacityWh)
	}
	if len(snaps) == 0 {
		return nil
	}
	combined := Combine(plantID, snaps, weights)
	if latest, ok, err := s.Store.LatestPlantSnapshot(ctx, plantID); err != nil {
		return err
	} else if ok && latest.Timestamp.Equal(combined.Timestamp) {
		return nil
	}
	if err := s.Store.UpsertPlantSnapshot(ctx, combined); err != nil {
		return err
	}
	hourStart := combined.Timestamp.UTC().Truncate(time.Hour)
	if err := s.Store.RollupHour(ctx, plantID, hourStart); err != nil {
		return err
	}
	s.Runner.Trigger(plantID)
	return nil
}

// Combine merges inverter snapshots (pure, for testing). weights are the
// battery capacities in the same order as snaps.
func Combine(plantID string, snaps []model.InverterSnapshot, weights []float64) model.PlantSnapshot {
	out := model.PlantSnapshot{PowerPlantID: plantID}
	if len(snaps) == 0 {
		return out
	}
	var totalWeight float64
	for i, snap := range snaps {
		if snap.Timestamp.After(out.Timestamp) {
			out.Timestamp = snap.Timestamp
		}
		out.PVPowerW += snap.PVPowerW
		out.LoadPowerW += snap.LoadPowerW
		out.BatteryPowerW += snap.BatteryPowerW
		w := 0.0
		if i < len(weights) {
			w = weights[i]
		}
		totalWeight += w
		out.StateOfChargePct += snap.StateOfChargePct * w
	}
	if totalWeight != 0 {
		out.StateOfChargePct /= totalWeight
	} else {
		sum := 0.0
		for _, snap := range snaps {
			sum += snap.StateOfChargePct
		}
		out.StateOfChargePct = sum / float64(len(snaps))
	}

	anyTrue := false
	allFalse := true
	for _, snap := range snaps {
		if snap.Curtailed == nil {
			allFalse = false
			continue
		}
		if *snap.Curtailed {
			anyTrue = true
			allFalse = false
		}
	}
	switch {
	case anyTrue:
		v := true
		out.Curtailed = &v
	case allFalse:
		v := false
		out.Curtailed = &v
	default:
		out.Curtailed = nil
	}
	return out
}
