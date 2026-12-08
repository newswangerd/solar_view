package ingest

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

// Maintenance intervals.
const (
	RetentionInterval  = 6 * time.Hour
	RetentionDelay     = time.Minute
	StaleCheckInterval = time.Minute
)

// StaleAlerter raises/resolves stale_data alerts (alert.Manager).
type StaleAlerter interface {
	Raise(ctx context.Context, plantID, alertType, subjectID, title, message string) error
	Resolve(ctx context.Context, plantID, alertType, subjectID string) error
}

// Calibrator runs calibration for one plant (calibration.Calibrator).
type Calibrator interface {
	Run(ctx context.Context, plantID string) error
}

// Maintenance runs retention, stale data checks and daily calibration.
type Maintenance struct {
	Store      *store.Store
	Alerts     StaleAlerter
	Calibrator Calibrator
	Log        *slog.Logger
	Now        func() time.Time

	started            time.Time
	lastRetention      time.Time
	startupCalibrated  bool
	lastCalibrationDay map[string]string
}

// Run loops until ctx is cancelled. It ticks every minute and:
//   - runs Store.ApplyRetention every RetentionInterval (first after RetentionDelay)
//   - checks stale data for every plant (docs/spec/04-ingestion.md § Stale data checks)
//   - runs calibration at 03:30 plant-local time and once 2 minutes after start
func (m *Maintenance) Run(ctx context.Context) {
	m.started = m.now()
	m.lastCalibrationDay = map[string]string{}
	ticker := time.NewTicker(StaleCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.tick(ctx)
		}
	}
}

func (m *Maintenance) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Maintenance) tick(ctx context.Context) {
	now := m.now()
	if m.lastRetention.IsZero() {
		if now.Sub(m.started) >= RetentionDelay {
			m.runRetention(ctx, now)
		}
	} else if now.Sub(m.lastRetention) >= RetentionInterval {
		m.runRetention(ctx, now)
	}

	plants, err := m.Store.ListPlants(ctx)
	if err != nil {
		m.Log.Error("maintenance: loading plants", "err", err)
		return
	}
	for _, p := range plants {
		m.checkStale(ctx, p, now)
	}
	m.runCalibration(ctx, plants, now)
}

func (m *Maintenance) runRetention(ctx context.Context, now time.Time) {
	m.lastRetention = now
	if err := m.Store.ApplyRetention(ctx, now); err != nil {
		m.Log.Error("applying retention", "err", err)
	}
}

func (m *Maintenance) checkStale(ctx context.Context, p model.PowerPlant, now time.Time) {
	if m.Alerts == nil {
		return
	}
	if len(p.Inverters) > 0 {
		staleAfter := time.Duration(p.Forecast.StaleAfterMinutes) * time.Minute
		if staleAfter <= 0 {
			staleAfter = 15 * time.Minute
		}
		snap, ok, err := m.Store.LatestPlantSnapshot(ctx, p.ID)
		if err != nil {
			m.Log.Error("stale check: loading snapshot", "plant_id", p.ID, "err", err)
		} else if !ok || now.Sub(snap.Timestamp) > staleAfter {
			msg := "No inverter snapshot has been received."
			if ok {
				msg = fmt.Sprintf("The last inverter snapshot was %d minutes ago.", int(now.Sub(snap.Timestamp).Minutes()))
			}
			if err := m.Alerts.Raise(ctx, p.ID, model.AlertStaleData, "snapshot",
				"No data from inverter", msg); err != nil {
				m.Log.Error("raising stale snapshot alert", "plant_id", p.ID, "err", err)
			}
		} else if err := m.Alerts.Resolve(ctx, p.ID, model.AlertStaleData, "snapshot"); err != nil {
			m.Log.Error("resolving stale snapshot alert", "plant_id", p.ID, "err", err)
		}
	} else if err := m.Alerts.Resolve(ctx, p.ID, model.AlertStaleData, "snapshot"); err != nil {
		m.Log.Error("resolving stale snapshot alert", "plant_id", p.ID, "err", err)
	}

	if p.WeatherPluginInstanceID != "" {
		limit := 3 * time.Duration(p.Polling.WeatherSeconds) * time.Second
		issued, ok, err := m.Store.LatestWeatherIssuedAt(ctx, p.ID)
		if err != nil {
			m.Log.Error("stale check: loading weather", "plant_id", p.ID, "err", err)
		} else if !ok || now.Sub(issued) > limit {
			msg := "No weather forecast has been received."
			if ok {
				msg = fmt.Sprintf("The last weather update was %d minutes ago.", int(now.Sub(issued).Minutes()))
			}
			if err := m.Alerts.Raise(ctx, p.ID, model.AlertStaleData, "weather",
				"No weather forecast", msg); err != nil {
				m.Log.Error("raising stale weather alert", "plant_id", p.ID, "err", err)
			}
		} else if err := m.Alerts.Resolve(ctx, p.ID, model.AlertStaleData, "weather"); err != nil {
			m.Log.Error("resolving stale weather alert", "plant_id", p.ID, "err", err)
		}
	} else if err := m.Alerts.Resolve(ctx, p.ID, model.AlertStaleData, "weather"); err != nil {
		m.Log.Error("resolving stale weather alert", "plant_id", p.ID, "err", err)
	}
}

func (m *Maintenance) runCalibration(ctx context.Context, plants []model.PowerPlant, now time.Time) {
	if m.Calibrator == nil {
		return
	}
	if m.lastCalibrationDay == nil {
		m.lastCalibrationDay = map[string]string{}
	}
	if !m.startupCalibrated && now.Sub(m.started) >= 2*time.Minute {
		m.startupCalibrated = true
		for _, p := range plants {
			if err := m.Calibrator.Run(ctx, p.ID); err != nil {
				m.Log.Error("startup calibration", "plant_id", p.ID, "err", err)
			}
		}
	}
	for _, p := range plants {
		local := now.In(p.Location())
		if local.Hour() != 3 || local.Minute() != 30 {
			continue
		}
		day := local.Format("2006-01-02")
		if m.lastCalibrationDay[p.ID] == day {
			continue
		}
		if err := m.Calibrator.Run(ctx, p.ID); err != nil {
			m.Log.Error("daily calibration", "plant_id", p.ID, "err", err)
			continue
		}
		m.lastCalibrationDay[p.ID] = day
	}
}
