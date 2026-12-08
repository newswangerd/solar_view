package plugin

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"solarview/internal/model"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

// AlertRaiser lets the host raise/resolve plugin_error alerts without
// importing internal/alert (which imports this package).
type AlertRaiser interface {
	RaisePluginError(ctx context.Context, inst model.PluginInstance, message string)
	ResolvePluginError(ctx context.Context, inst model.PluginInstance)
}

// FailureAlertThreshold is the consecutive failure count that raises plugin_error.
const FailureAlertThreshold = 3

// Host is the only API other packages use to call plugins.
// See docs/spec/03-plugins.md § Plugin invocation helpers.
type Host struct {
	Registry *Registry
	Runtime  *Runtime
	Store    *store.Store
	Box      *secrets.Box
	Alerts   AlertRaiser // may be nil until wired
	Log      *slog.Logger
	Now      func() time.Time
}

var errHostNotImplemented = fmt.Errorf("plugin: host method not implemented")

// FetchInverter calls an inverter plugin's fetch.
func (h *Host) FetchInverter(ctx context.Context, inst model.PluginInstance, from, to time.Time) ([]model.InverterSnapshot, error) {
	// TODO(M3/M5): prepare (type check, SplitConfig), Runtime.Call "fetch" with
	// {from, to} as RFC 3339, convert []model.PluginInverterSnapshot →
	// []model.InverterSnapshot (drop items with bad timestamps), recordResult.
	return nil, errHostNotImplemented
}

// FetchWeather calls a weather plugin's fetch.
func (h *Host) FetchWeather(ctx context.Context, inst model.PluginInstance, plant model.PowerPlant, from, to time.Time) ([]model.WeatherSnapshot, error) {
	// TODO(M3/M5): args {latitude, longitude, from, to, arrays:[{id, azimuth_deg, tilt_deg}]}
	return nil, errHostNotImplemented
}

// ApplyController calls a load controller's apply.
func (h *Host) ApplyController(ctx context.Context, inst model.PluginInstance, p model.LoadProfile, running bool) error {
	// TODO(M9)
	return errHostNotImplemented
}

// ReadController calls a load controller's optional read. supported is
// false when read is missing or returns null.
func (h *Host) ReadController(ctx context.Context, inst model.PluginInstance, p model.LoadProfile) (reading *model.ControllerReading, supported bool, err error) {
	// TODO(M9)
	return nil, false, errHostNotImplemented
}

// SendAlert calls an alert plugin's send.
func (h *Host) SendAlert(ctx context.Context, inst model.PluginInstance, msg model.AlertMessage) error {
	// TODO(M8)
	return errHostNotImplemented
}

// Test runs the optional test function or the type's default test action.
// See docs/spec/08-api.md § Test behaviour by type.
func (h *Host) Test(ctx context.Context, inst model.PluginInstance, plant *model.PowerPlant) (any, error) {
	// TODO(M4)
	return nil, errHostNotImplemented
}

// recordResult updates instance health and raises/resolves plugin_error
// alerts. See docs/spec/03-plugins.md § Plugin invocation helpers.
func (h *Host) recordResult(ctx context.Context, inst model.PluginInstance, callErr error) {
	// TODO(M3): success → Store.RecordInstanceSuccess + Alerts.ResolvePluginError;
	// failure → Store.RecordInstanceFailure (truncate to 500 chars); when count
	// reaches FailureAlertThreshold → Alerts.RaisePluginError.
}

// Reconcile updates disabled_reason for every instance of a plugin.
// See docs/spec/03-plugins.md § Instance reconciliation.
func Reconcile(ctx context.Context, h *Host, pluginName string) error {
	// TODO(M3)
	return nil
}
