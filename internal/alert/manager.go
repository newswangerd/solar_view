// Package alert manages the alert lifecycle, rules and delivery.
// See docs/spec/07-alerts-control.md.
package alert

import (
	"context"
	"log/slog"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// ResendInterval throttles re-sending a re-activated alert.
const ResendInterval = time.Hour

// RetryDelays are the waits after the 1st and 2nd failed delivery attempts.
var RetryDelays = []time.Duration{5 * time.Second, 30 * time.Second, 120 * time.Second}

// MaxAttempts is the number of delivery attempts before giving up.
const MaxAttempts = 3

// Sender sends an alert through a plugin instance. *plugin.Host implements it;
// tests use a fake.
type Sender interface {
	SendAlert(ctx context.Context, inst model.PluginInstance, msg model.AlertMessage) error
}

// Manager raises, resolves and dispatches alerts.
type Manager struct {
	Store   *store.Store
	Sender  Sender
	Log     *slog.Logger
	Now     func() time.Time
	BaseURL func() string // e.g. "http://localhost:8080"

	wake chan struct{}
}

// NewManager creates a Manager.
func NewManager(s *store.Store, sender Sender, log *slog.Logger) *Manager {
	return &Manager{Store: s, Sender: sender, Log: log, Now: time.Now, wake: make(chan struct{}, 1)}
}

// Key builds an alert identity key.
func Key(plantID, alertType, subjectID, localDay string) string {
	return plantID + "|" + alertType + "|" + subjectID + "|" + localDay
}

// ProcessForecast syncs forecast alerts with the forecast's events.
// Implements forecast.AlertProcessor.
func (m *Manager) ProcessForecast(ctx context.Context, plant model.PowerPlant, f model.Forecast) error {
	// TODO(M8): steps 1-6 of docs/spec/07-alerts-control.md § ProcessForecast.
	return nil
}

// Raise raises (or refreshes) a system alert.
func (m *Manager) Raise(ctx context.Context, plantID, alertType, subjectID, title, message string) error {
	// TODO(M8)
	return nil
}

// Resolve resolves a system alert if it is active.
func (m *Manager) Resolve(ctx context.Context, plantID, alertType, subjectID string) error {
	// TODO(M8)
	return nil
}

// RaisePluginError implements plugin.AlertRaiser.
func (m *Manager) RaisePluginError(ctx context.Context, inst model.PluginInstance, message string) {
	if err := m.Raise(ctx, "", model.AlertPluginError, inst.ID,
		`Plugin "`+inst.Name+`" failing`, message); err != nil {
		m.Log.Error("raising plugin_error", "instance_id", inst.ID, "err", err)
	}
}

// ResolvePluginError implements plugin.AlertRaiser.
func (m *Manager) ResolvePluginError(ctx context.Context, inst model.PluginInstance) {
	if err := m.Resolve(ctx, "", model.AlertPluginError, inst.ID); err != nil {
		m.Log.Error("resolving plugin_error", "instance_id", inst.ID, "err", err)
	}
}

var _ plugin.AlertRaiser = (*Manager)(nil)
