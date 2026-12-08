package forecast

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"solarview/internal/baseload"
	"solarview/internal/model"
	"solarview/internal/store"
)

// ErrNoData means the plant has no snapshot yet, so no forecast can be made.
var ErrNoData = errors.New("no data")

// PeriodicInterval is how often every plant is re-forecast regardless of new data.
const PeriodicInterval = 15 * time.Minute

// CoalesceDelay groups bursts of triggers into one run.
const CoalesceDelay = 2 * time.Second

// AlertProcessor is implemented by alert.Manager.
type AlertProcessor interface {
	ProcessForecast(ctx context.Context, plant model.PowerPlant, f model.Forecast) error
}

// Controller is implemented by control.Controller.
type Controller interface {
	Apply(ctx context.Context, plant model.PowerPlant, profiles []model.LoadProfile, step0 model.ForecastStep) error
}

// Runner loads inputs, runs the engine and saves results.
// See docs/spec/06-forecast.md § Runner.
type Runner struct {
	Store      *store.Store
	BaseLoad   *baseload.Cache
	Alerts     AlertProcessor
	Controller Controller
	Log        *slog.Logger
	Now        func() time.Time

	mu      sync.Mutex
	pending map[string]bool
	wake    chan struct{}

	plantLocksMu sync.Mutex
	plantLocks   map[string]*sync.Mutex
}

// NewRunner creates a Runner.
func NewRunner(s *store.Store, bl *baseload.Cache, alerts AlertProcessor, ctrl Controller, log *slog.Logger) *Runner {
	return &Runner{
		Store: s, BaseLoad: bl, Alerts: alerts, Controller: ctrl, Log: log, Now: time.Now,
		pending:    map[string]bool{},
		wake:       make(chan struct{}, 1),
		plantLocks: map[string]*sync.Mutex{},
	}
}

// Trigger schedules a forecast run for a plant. Never blocks.
func (r *Runner) Trigger(plantID string) {
	r.mu.Lock()
	r.pending[plantID] = true
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// InvalidatePlant drops cached data (base load, compiled power expressions) for a plant.
func (r *Runner) InvalidatePlant(plantID string) {
	if r.BaseLoad != nil {
		r.BaseLoad.Invalidate(plantID)
	}
	// TODO(M7): also drop cached compiled power expressions for the plant.
}

// Start runs the worker until ctx is cancelled.
func (r *Runner) Start(ctx context.Context) {
	ticker := time.NewTicker(PeriodicInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// TODO(M7): Trigger every plant (Store.ListPlants).
		case <-r.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(CoalesceDelay):
			}
			r.mu.Lock()
			ids := make([]string, 0, len(r.pending))
			for id := range r.pending {
				ids = append(ids, id)
			}
			r.pending = map[string]bool{}
			r.mu.Unlock()
			for _, id := range ids {
				if _, err := r.RunNow(ctx, id); err != nil && !errors.Is(err, ErrNoData) {
					r.Log.Error("forecast failed", "plant_id", id, "err", err)
				}
			}
		}
	}
}

// RunNow runs a forecast synchronously (used by the worker and the API).
func (r *Runner) RunNow(ctx context.Context, plantID string) (model.Forecast, error) {
	lock := r.plantLock(plantID)
	lock.Lock()
	defer lock.Unlock()
	return r.run(ctx, plantID)
}

func (r *Runner) run(ctx context.Context, plantID string) (model.Forecast, error) {
	// TODO(M7): steps 1-13 of docs/spec/06-forecast.md § Runner.
	return model.Forecast{}, ErrNoData
}

func (r *Runner) plantLock(id string) *sync.Mutex {
	r.plantLocksMu.Lock()
	defer r.plantLocksMu.Unlock()
	l, ok := r.plantLocks[id]
	if !ok {
		l = &sync.Mutex{}
		r.plantLocks[id] = l
	}
	return l
}
