// Package control switches real loads through load controller plugins and
// detects manual overrides. See docs/spec/07-alerts-control.md § Load control.
package control

import (
	"context"
	"log/slog"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// OverrideGrace is how long after apply a mismatching read is ignored.
const OverrideGrace = 2 * time.Minute

// Triggerer re-runs a plant's forecast (implemented by forecast.Runner).
type Triggerer interface {
	Trigger(plantID string)
}

// Controller applies forecast decisions to load controllers.
type Controller struct {
	Store  *store.Store
	Host   *plugin.Host
	Runner Triggerer // set after construction (the runner depends on Controller)
	Log    *slog.Logger
	Now    func() time.Time
}

// Apply switches controlled profiles to match step0.
// Implements forecast.Controller.
func (c *Controller) Apply(ctx context.Context, plant model.PowerPlant, profiles []model.LoadProfile, step0 model.ForecastStep) error {
	// TODO(M9): steps 1-4 of § Apply.
	return nil
}

// Poll reads controller state for every controlled profile and detects
// manual overrides. Called by the ingest scheduler every 60 s.
func (c *Controller) Poll(ctx context.Context) error {
	// TODO(M9): steps 1-4 of § Poll.
	return nil
}

// Resume clears a manual override and re-triggers the forecast.
func (c *Controller) Resume(ctx context.Context, profile model.LoadProfile) error {
	// TODO(M9)
	return nil
}

// SwitchOff turns a profile's load off (best effort) before the profile is
// deleted or its controller removed, then deletes its control state.
func (c *Controller) SwitchOff(ctx context.Context, profile model.LoadProfile) {
	// TODO(M9)
}
