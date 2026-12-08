package ingest

import (
	"context"
	"log/slog"
	"time"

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
}

// Run loops until ctx is cancelled. It ticks every minute and:
//   - runs Store.ApplyRetention every RetentionInterval (first after RetentionDelay)
//   - checks stale data for every plant (docs/spec/04-ingestion.md § Stale data checks)
//   - runs calibration at 03:30 plant-local time and once 2 minutes after start
func (m *Maintenance) Run(ctx context.Context) {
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

func (m *Maintenance) tick(ctx context.Context) {
	// TODO(M5/M8/M10)
}
