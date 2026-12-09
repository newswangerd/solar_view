// Package ingest polls plugins, stores snapshots, aggregates them per plant
// and runs maintenance. See docs/spec/04-ingestion.md.
package ingest

import (
	"context"
	"log/slog"
	"math"
	"sync"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// Triggerer re-runs a plant's forecast (forecast.Runner).
type Triggerer interface {
	Trigger(plantID string)
}

// ControllerPoller reads load controller state (control.Controller).
type ControllerPoller interface {
	Poll(ctx context.Context) error
}

// ControllerPollInterval is how often load controllers are read.
const ControllerPollInterval = 60 * time.Second

// Scheduler runs one goroutine per poll job.
type Scheduler struct {
	Store       *store.Store
	Host        *plugin.Host
	Runner      Triggerer
	Controllers ControllerPoller
	Calibrator  Calibrator
	Log         *slog.Logger
	Now         func() time.Time

	mu         sync.Mutex
	parent     context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	backfillWG sync.WaitGroup

	backfillMu sync.Mutex
}

// Start remembers the parent context and starts the jobs.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	s.parent = ctx
	s.mu.Unlock()

	// Capture plants that have never received a snapshot before normal polling
	// can create their first current snapshot. Those are backfilled with a week
	// of plugin history in the background.
	missing := s.plantsWithoutHistory(ctx)
	s.Reload()
	if len(missing) > 0 {
		s.backfillWG.Add(1)
		go func() {
			defer s.backfillWG.Done()
			for _, plantID := range missing {
				if err := s.backfillPlant(ctx, plantID, true); err != nil {
					s.Log.Warn("backfilling plant history", "plant_id", plantID, "err", err)
				}
			}
		}()
	}
}

func (s *Scheduler) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Reload stops all jobs and rebuilds them from the database.
// See docs/spec/04-ingestion.md § Scheduler.
func (s *Scheduler) Reload() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.parent == nil {
		return // not started yet
	}
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
	}
	ctx, cancel := context.WithCancel(s.parent)
	s.cancel = cancel

	plants, err := s.Store.ListPlants(ctx)
	if err != nil {
		s.Log.Error("loading plants for scheduler", "err", err)
		return
	}
	instances, err := s.Store.ListPluginInstances(ctx, "")
	if err != nil {
		s.Log.Error("loading plugin instances for scheduler", "err", err)
		return
	}
	byID := make(map[string]model.PluginInstance, len(instances))
	for _, inst := range instances {
		byID[inst.ID] = inst
	}

	inverterIntervals := map[string]int{}
	for _, p := range plants {
		for _, link := range p.Inverters {
			inst, ok := byID[link.PluginInstanceID]
			if !ok || !inst.Runnable() || inst.Type != model.PluginTypeInverter {
				continue
			}
			secs := p.Polling.InverterSeconds
			if secs <= 0 {
				secs = 60
			}
			if cur, ok := inverterIntervals[inst.ID]; !ok || secs < cur {
				inverterIntervals[inst.ID] = secs
			}
		}
	}
	for id, secs := range inverterIntervals {
		instanceID := id
		s.startJob(ctx, time.Duration(secs)*time.Second, func(jobCtx context.Context) {
			s.runInverterJob(jobCtx, instanceID)
		})
	}

	for _, p := range plants {
		if p.WeatherPluginInstanceID == "" {
			continue
		}
		inst, ok := byID[p.WeatherPluginInstanceID]
		if !ok || !inst.Runnable() || inst.Type != model.PluginTypeWeather {
			continue
		}
		plantID := p.ID
		secs := p.Polling.WeatherSeconds
		if secs <= 0 {
			secs = 3600
		}
		s.startJob(ctx, time.Duration(secs)*time.Second, func(jobCtx context.Context) {
			s.runWeatherJob(jobCtx, plantID)
		})
	}

	if s.Controllers != nil {
		s.startJob(ctx, ControllerPollInterval, func(jobCtx context.Context) {
			if err := s.Controllers.Poll(jobCtx); err != nil {
				s.Log.Error("polling load controllers", "err", err)
			}
		})
	}
}

// startJob runs fn immediately and then every interval until ctx is done.
func (s *Scheduler) startJob(ctx context.Context, interval time.Duration, fn func(context.Context)) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		fn(ctx)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				fn(ctx)
			}
		}
	}()
}

// Stop stops all jobs.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
		s.wg.Wait()
		s.cancel = nil
	}
	s.backfillWG.Wait()
}

// runInverterJob implements docs/spec/04-ingestion.md § Inverter job.
func (s *Scheduler) runInverterJob(ctx context.Context, instanceID string) {
	inst, err := s.Store.GetPluginInstance(ctx, instanceID)
	if err != nil {
		s.Log.Error("loading inverter instance", "instance_id", instanceID, "err", err)
		return
	}
	if !inst.Runnable() {
		return
	}
	now := s.now()
	from := now.Add(-10 * time.Minute)
	if latest, ok, err := s.Store.LatestInverterSnapshotTime(ctx, instanceID); err != nil {
		s.Log.Error("loading latest inverter snapshot", "instance_id", instanceID, "err", err)
		return
	} else if ok && now.Sub(latest) <= 10*time.Minute {
		from = latest.Add(time.Millisecond)
	}
	snaps, err := s.Host.FetchInverter(ctx, inst, from, now)
	if err != nil {
		s.Log.Error("fetching inverter snapshots", "instance_id", instanceID, "err", err)
		return
	}
	valid := make([]model.InverterSnapshot, 0, len(snaps))
	for _, snap := range snaps {
		if reason := invalidInverterSnapshot(snap, now); reason != "" {
			s.Log.Warn("dropping inverter snapshot", "instance_id", instanceID,
				"timestamp", snap.Timestamp, "reason", reason)
			continue
		}
		valid = append(valid, snap)
	}
	if len(valid) == 0 {
		return
	}
	if err := s.Store.InsertInverterSnapshots(ctx, valid); err != nil {
		s.Log.Error("storing inverter snapshots", "instance_id", instanceID, "err", err)
		return
	}
	plants, err := s.Store.PlantsReferencingInstance(ctx, instanceID)
	if err != nil {
		s.Log.Error("loading plants for inverter", "instance_id", instanceID, "err", err)
		return
	}
	for _, p := range plants {
		linked := false
		for _, link := range p.Inverters {
			if link.PluginInstanceID == instanceID {
				linked = true
				break
			}
		}
		if !linked {
			continue
		}
		if err := s.aggregatePlant(ctx, p.ID); err != nil {
			s.Log.Error("aggregating plant", "plant_id", p.ID, "err", err)
		}
	}
}

func invalidInverterSnapshot(snap model.InverterSnapshot, now time.Time) string {
	switch {
	case snap.Timestamp.After(now.Add(2 * time.Minute)):
		return "timestamp is in the future"
	case snap.Timestamp.Before(now.Add(-24 * time.Hour)):
		return "timestamp is older than 24 hours"
	case snap.StateOfChargePct < 0 || snap.StateOfChargePct > 100:
		return "state of charge outside 0-100"
	case !finite(snap.PVPowerW) || !finite(snap.LoadPowerW) || !finite(snap.BatteryPowerW):
		return "power value is not finite"
	}
	return ""
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// runWeatherJob implements docs/spec/04-ingestion.md § Weather job.
func (s *Scheduler) runWeatherJob(ctx context.Context, plantID string) {
	plant, err := s.Store.GetPlant(ctx, plantID)
	if err != nil {
		s.Log.Error("loading plant for weather", "plant_id", plantID, "err", err)
		return
	}
	if plant.WeatherPluginInstanceID == "" {
		return
	}
	inst, err := s.Store.GetPluginInstance(ctx, plant.WeatherPluginInstanceID)
	if err != nil {
		s.Log.Error("loading weather instance", "plant_id", plantID, "err", err)
		return
	}
	if !inst.Runnable() || inst.Type != model.PluginTypeWeather {
		return
	}
	now := s.now()
	horizon := time.Duration(plant.Forecast.HorizonHours) * time.Hour
	if horizon <= 0 {
		horizon = 168 * time.Hour
	}
	from := now.Add(-48 * time.Hour)
	to := now.Add(horizon + 24*time.Hour)
	snaps, err := s.Host.FetchWeather(ctx, inst, plant, from, to)
	if err != nil {
		s.Log.Error("fetching weather", "plant_id", plantID, "instance_id", inst.ID, "err", err)
		return
	}
	valid := make([]model.WeatherSnapshot, 0, len(snaps))
	for _, snap := range snaps {
		if reason := invalidWeatherSnapshot(snap); reason != "" {
			s.Log.Warn("dropping weather snapshot", "plant_id", plantID,
				"period_start", snap.PeriodStart, "reason", reason)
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
		s.Log.Error("storing weather snapshots", "plant_id", plantID, "err", err)
		return
	}
	s.Runner.Trigger(plant.ID)
}

func invalidWeatherSnapshot(snap model.WeatherSnapshot) string {
	switch {
	case !snap.PeriodEnd.After(snap.PeriodStart):
		return "period end is not after start"
	case snap.PeriodEnd.Sub(snap.PeriodStart) > 3*time.Hour:
		return "period is longer than 3 hours"
	case snap.Values.GHI < 0:
		return "negative GHI"
	case snap.Kind != model.WeatherKindObservation && snap.Kind != model.WeatherKindForecast:
		return "invalid kind"
	}
	return ""
}
