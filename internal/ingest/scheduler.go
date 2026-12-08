// Package ingest polls plugins, stores snapshots, aggregates them per plant
// and runs maintenance. See docs/spec/04-ingestion.md.
package ingest

import (
	"context"
	"log/slog"
	"sync"
	"time"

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
	Log         *slog.Logger
	Now         func() time.Time

	mu     sync.Mutex
	parent context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// Start remembers the parent context and starts the jobs.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	s.parent = ctx
	s.mu.Unlock()
	s.Reload()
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

	// TODO(M5): build inverter jobs (one per runnable, referenced inverter
	// instance, interval = min polling.inverter_seconds) and weather jobs
	// (one per plant with a runnable weather instance) and start them with
	// s.startJob. Also start the controller poll job (ControllerPollInterval).
	_ = ctx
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
}

// runInverterJob implements docs/spec/04-ingestion.md § Inverter job.
func (s *Scheduler) runInverterJob(ctx context.Context, instanceID string) {
	// TODO(M5)
}

// runWeatherJob implements docs/spec/04-ingestion.md § Weather job.
func (s *Scheduler) runWeatherJob(ctx context.Context, plantID string) {
	// TODO(M5)
}
