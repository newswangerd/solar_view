// Package calibration infers curtailment and computes the per-plant PV
// calibration factor. See docs/spec/05-pv-model.md §8.
package calibration

import (
	"context"
	"log/slog"
	"time"

	"solarview/internal/store"
)

// Constants from the spec.
const (
	WindowDays       = 30
	MinQualifying    = 20
	MinFactor        = 0.5
	MaxFactor        = 1.5
	CurtailSOCPct    = 98
	CurtailRatio     = 0.8
	RunAtLocalHour   = 3
	RunAtLocalMinute = 30
	StartupDelay     = 2 * time.Minute
)

// Calibrator runs calibration for plants.
type Calibrator struct {
	Store *store.Store
	Log   *slog.Logger
	Now   func() time.Time
}

// Run recomputes hourly predictions, curtailment flags and the calibration
// factor for one plant.
func (c *Calibrator) Run(ctx context.Context, plantID string) error {
	// TODO(M10): steps 1-5 of docs/spec/05-pv-model.md §8.
	return nil
}
