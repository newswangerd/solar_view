package plugin

import (
	"context"
	"encoding/json"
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
	OAuth    *OAuth      // may be nil in tests
	Log      *slog.Logger
	Now      func() time.Time
}

func (h *Host) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h *Host) prepare(inst model.PluginInstance, wantType string) (*LoadedPlugin, map[string]any, map[string]string, error) {
	if !inst.Runnable() {
		return nil, nil, nil, ErrInstanceNotRunnable
	}
	if inst.Type != wantType {
		return nil, nil, nil, fmt.Errorf("%w: instance type %s, want %s", ErrInstanceNotRunnable, inst.Type, wantType)
	}
	p := h.Registry.Get(inst.PluginName)
	if !p.Usable() {
		return nil, nil, nil, fmt.Errorf("plugin %s is not loaded", inst.PluginName)
	}
	if p.Manifest.Type != wantType {
		return nil, nil, nil, fmt.Errorf("plugin %s has type %s, want %s", p.Name, p.Manifest.Type, wantType)
	}
	config, secretValues, err := h.Box.SplitConfig(inst.Config, p.SecretFields)
	if err != nil {
		return nil, nil, nil, err
	}
	return p, config, secretValues, nil
}

func (h *Host) invoke(ctx context.Context, inst model.PluginInstance, p *LoadedPlugin, fn string, config map[string]any, secretValues map[string]string, args any, optional bool) (any, bool, error) {
	req := CallRequest{
		Plugin:     p,
		InstanceID: inst.ID,
		Function:   fn,
		Config:     config,
		Secrets:    secretValues,
		Args:       args,
		Optional:   optional,
	}
	if h.OAuth != nil && p.Manifest.OAuth != nil {
		req.AccessToken = func(ctx context.Context, force bool) (string, error) {
			return h.OAuth.AccessToken(ctx, inst, force)
		}
	}
	res, found, err := h.Runtime.Call(ctx, req)
	h.recordResult(ctx, inst, err)
	return res, found, err
}

// FetchInverter calls an inverter plugin's fetch.
func (h *Host) FetchInverter(ctx context.Context, inst model.PluginInstance, from, to time.Time) ([]model.InverterSnapshot, error) {
	p, config, sec, err := h.prepare(inst, model.PluginTypeInverter)
	if err != nil {
		return nil, err
	}
	args := map[string]any{
		"from": from.UTC().Format(time.RFC3339),
		"to":   to.UTC().Format(time.RFC3339),
	}
	res, _, err := h.invoke(ctx, inst, p, "fetch", config, sec, args, false)
	if err != nil {
		return nil, err
	}
	var raw []model.PluginInverterSnapshot
	if err := decodeResult(res, &raw); err != nil {
		return nil, fmt.Errorf("converting inverter snapshots: %w", err)
	}
	out := make([]model.InverterSnapshot, 0, len(raw))
	for i, r := range raw {
		ts, err := time.Parse(time.RFC3339, r.Timestamp)
		if err != nil {
			h.Log.Warn("dropping inverter snapshot with bad timestamp", "instance_id", inst.ID, "index", i, "timestamp", r.Timestamp)
			continue
		}
		out = append(out, model.InverterSnapshot{
			PluginInstanceID: inst.ID,
			Timestamp:        ts.UTC(),
			StateOfChargePct: r.StateOfCharge,
			PVPowerW:         r.PVPower,
			LoadPowerW:       r.LoadPower,
			BatteryPowerW:    r.BatteryPower,
			Curtailed:        r.Curtailed,
		})
	}
	return out, nil
}

// FetchWeather calls a weather plugin's fetch.
func (h *Host) FetchWeather(ctx context.Context, inst model.PluginInstance, plant model.PowerPlant, from, to time.Time) ([]model.WeatherSnapshot, error) {
	p, config, sec, err := h.prepare(inst, model.PluginTypeWeather)
	if err != nil {
		return nil, err
	}
	arrays := make([]map[string]any, 0, len(plant.Arrays))
	for _, a := range plant.Arrays {
		arrays = append(arrays, map[string]any{
			"id":          a.ID,
			"azimuth_deg": a.AzimuthDeg,
			"tilt_deg":    a.TiltDeg,
		})
	}
	args := map[string]any{
		"latitude":  plant.Latitude,
		"longitude": plant.Longitude,
		"from":      from.UTC().Format(time.RFC3339),
		"to":        to.UTC().Format(time.RFC3339),
		"arrays":    arrays,
	}
	res, _, err := h.invoke(ctx, inst, p, "fetch", config, sec, args, false)
	if err != nil {
		return nil, err
	}
	var raw []model.PluginWeatherSnapshot
	if err := decodeResult(res, &raw); err != nil {
		return nil, fmt.Errorf("converting weather snapshots: %w", err)
	}
	out := make([]model.WeatherSnapshot, 0, len(raw))
	for i, r := range raw {
		if r.GHI == nil || r.Temperature == nil || r.WindSpeed == nil || r.SnowDepth == nil {
			h.Log.Warn("dropping weather snapshot with missing required values", "instance_id", inst.ID, "index", i)
			continue
		}
		start, err1 := time.Parse(time.RFC3339, r.PeriodStart)
		end, err2 := time.Parse(time.RFC3339, r.PeriodEnd)
		issued, err3 := time.Parse(time.RFC3339, r.IssuedAt)
		if err1 != nil || err2 != nil || err3 != nil {
			h.Log.Warn("dropping weather snapshot with bad timestamp", "instance_id", inst.ID, "index", i)
			continue
		}
		out = append(out, model.WeatherSnapshot{
			PowerPlantID: plant.ID,
			Source:       inst.PluginName,
			Kind:         r.Kind,
			IssuedAt:     issued.UTC(),
			PeriodStart:  start.UTC(),
			PeriodEnd:    end.UTC(),
			Values: model.WeatherValues{
				GHI:           *r.GHI,
				DNI:           r.DNI,
				DHI:           r.DHI,
				Temperature:   *r.Temperature,
				WindSpeed:     *r.WindSpeed,
				SnowDepth:     *r.SnowDepth,
				CloudCover:    r.CloudCover,
				Precipitation: r.Precipitation,
				Snowfall:      r.Snowfall,
				Albedo:        r.Albedo,
				POAIrradiance: r.POAIrradiance,
				GHIP10:        r.GHIP10,
				GHIP90:        r.GHIP90,
			},
		})
	}
	return out, nil
}

// ApplyController calls a load controller's apply.
func (h *Host) ApplyController(ctx context.Context, inst model.PluginInstance, p model.LoadProfile, running bool) error {
	plugin, config, sec, err := h.prepare(inst, model.PluginTypeLoadController)
	if err != nil {
		return err
	}
	args := map[string]any{
		"profile": map[string]any{"id": p.ID, "name": p.Name},
		"running": running,
		// The controller API has no decision power available here; plugins
		// that need it should read it back with read().
		"power_w": 0,
	}
	_, _, err = h.invoke(ctx, inst, plugin, "apply", config, sec, args, false)
	return err
}

// ReadController calls a load controller's optional read. supported is
// false when read is missing or returns null.
func (h *Host) ReadController(ctx context.Context, inst model.PluginInstance, p model.LoadProfile) (reading *model.ControllerReading, supported bool, err error) {
	plugin, config, sec, err := h.prepare(inst, model.PluginTypeLoadController)
	if err != nil {
		return nil, false, err
	}
	args := map[string]any{"profile": map[string]any{"id": p.ID, "name": p.Name}}
	res, found, err := h.invoke(ctx, inst, plugin, "read", config, sec, args, true)
	if err != nil {
		return nil, false, err
	}
	if !found || res == nil {
		return nil, false, nil
	}
	var out model.ControllerReading
	if err := decodeResult(res, &out); err != nil {
		return nil, false, fmt.Errorf("converting controller reading: %w", err)
	}
	return &out, true, nil
}

// ControllerSupportsRead reports whether the instance's plugin exports read.
func (h *Host) ControllerSupportsRead(inst model.PluginInstance) bool {
	p := h.Registry.Get(inst.PluginName)
	return p.Usable() && p.Functions["read"]
}

// SendAlert calls an alert plugin's send.
func (h *Host) SendAlert(ctx context.Context, inst model.PluginInstance, msg model.AlertMessage) error {
	p, config, sec, err := h.prepare(inst, model.PluginTypeAlert)
	if err != nil {
		return err
	}
	_, _, err = h.invoke(ctx, inst, p, "send", config, sec, msg, false)
	return err
}

// Test runs the optional test function or the type's default test action.
// See docs/spec/08-api.md § Test behaviour by type.
func (h *Host) Test(ctx context.Context, inst model.PluginInstance, plant *model.PowerPlant) (any, error) {
	p := h.Registry.Get(inst.PluginName)
	if !p.Usable() || !inst.Runnable() {
		return nil, ErrInstanceNotRunnable
	}
	now := h.now()
	switch inst.Type {
	case model.PluginTypeInverter:
		if p.Functions["test"] {
			config, sec, err := h.splitConfig(p, inst)
			if err != nil {
				return nil, err
			}
			res, _, err := h.invoke(ctx, inst, p, "test", config, sec, map[string]any{
				"from": now.Add(-10 * time.Minute).Format(time.RFC3339),
				"to":   now.Format(time.RFC3339),
			}, false)
			return res, err
		}
		snaps, err := h.FetchInverter(ctx, inst, now.Add(-10*time.Minute), now)
		if err != nil {
			return nil, err
		}
		return snaps, nil
	case model.PluginTypeWeather:
		if plant == nil {
			return nil, fmt.Errorf("power_plant_id is required to test a weather plugin")
		}
		if p.Functions["test"] {
			config, sec, err := h.splitConfig(p, inst)
			if err != nil {
				return nil, err
			}
			arrays := make([]map[string]any, 0, len(plant.Arrays))
			for _, a := range plant.Arrays {
				arrays = append(arrays, map[string]any{"id": a.ID, "azimuth_deg": a.AzimuthDeg, "tilt_deg": a.TiltDeg})
			}
			res, _, err := h.invoke(ctx, inst, p, "test", config, sec, map[string]any{
				"latitude": plant.Latitude, "longitude": plant.Longitude,
				"from": now.Format(time.RFC3339), "to": now.Add(24 * time.Hour).Format(time.RFC3339),
				"arrays": arrays,
			}, false)
			return res, err
		}
		snaps, err := h.FetchWeather(ctx, inst, *plant, now, now.Add(24*time.Hour))
		if err != nil {
			return nil, err
		}
		return snaps, nil
	case model.PluginTypeLoadController:
		profile := model.LoadProfile{ID: "test", Name: "Test"}
		if p.Functions["test"] {
			config, sec, err := h.splitConfig(p, inst)
			if err != nil {
				return nil, err
			}
			res, _, err := h.invoke(ctx, inst, p, "test", config, sec, map[string]any{
				"profile": map[string]any{"id": "test", "name": "Test"},
				"running": false,
				"power_w": 0,
			}, false)
			return res, err
		}
		reading, supported, err := h.ReadController(ctx, inst, profile)
		if err != nil {
			return nil, err
		}
		if !supported {
			return "read not supported", nil
		}
		return reading, nil
	case model.PluginTypeAlert:
		msg := testAlertMessage(now, plant)
		if p.Functions["test"] {
			config, sec, err := h.splitConfig(p, inst)
			if err != nil {
				return nil, err
			}
			res, _, err := h.invoke(ctx, inst, p, "test", config, sec, msg, false)
			return res, err
		}
		if err := h.SendAlert(ctx, inst, msg); err != nil {
			return nil, err
		}
		return "test alert sent", nil
	}
	return nil, fmt.Errorf("unknown plugin type %q", inst.Type)
}

func (h *Host) splitConfig(p *LoadedPlugin, inst model.PluginInstance) (map[string]any, map[string]string, error) {
	config, sec, err := h.Box.SplitConfig(inst.Config, p.SecretFields)
	if err != nil {
		return nil, nil, err
	}
	return config, sec, nil
}

func testAlertMessage(now time.Time, plant *model.PowerPlant) model.AlertMessage {
	msg := model.AlertMessage{
		ID:        "test",
		Type:      model.AlertPluginError,
		Severity:  model.SeverityInfo,
		State:     model.AlertStateActive,
		EventTime: &now,
		Title:     "Test alert",
		Message:   "This is a test alert from Solar View.",
		URL:       "/alerts",
		Test:      true,
	}
	if plant != nil {
		msg.PowerPlant = &model.NamedRef{ID: plant.ID, Name: plant.Name}
		msg.URL = "/plants/" + plant.ID
	}
	return msg
}

func decodeResult(res any, out any) error {
	raw, err := json.Marshal(res)
	if err != nil {
		return err
	}
	if string(raw) == "null" {
		raw = []byte("[]")
	}
	return json.Unmarshal(raw, out)
}

// recordResult updates instance health and raises/resolves plugin_error
// alerts. See docs/spec/03-plugins.md § Plugin invocation helpers.
func (h *Host) recordResult(ctx context.Context, inst model.PluginInstance, callErr error) {
	if h.Store == nil {
		return
	}
	if callErr == nil {
		if err := h.Store.RecordInstanceSuccess(ctx, inst.ID, h.now()); err != nil {
			h.Log.Error("recording plugin success", "instance_id", inst.ID, "err", err)
		}
		if h.Alerts != nil {
			h.Alerts.ResolvePluginError(ctx, inst)
		}
		return
	}
	msg := callErr.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	n, err := h.Store.RecordInstanceFailure(ctx, inst.ID, msg)
	if err != nil {
		h.Log.Error("recording plugin failure", "instance_id", inst.ID, "err", err)
		return
	}
	if n >= FailureAlertThreshold && h.Alerts != nil {
		h.Alerts.RaisePluginError(ctx, inst, msg)
	}
}

// Reconcile updates disabled_reason for every instance of a plugin.
// See docs/spec/03-plugins.md § Instance reconciliation.
func Reconcile(ctx context.Context, h *Host, pluginName string) error {
	instances, err := h.Store.ListPluginInstances(ctx, "")
	if err != nil {
		return err
	}
	p := h.Registry.Get(pluginName)
	for _, inst := range instances {
		if inst.PluginName != pluginName {
			continue
		}
		reason := ""
		switch {
		case p == nil:
			reason = model.DisabledPluginMissing
		case !p.Usable():
			reason = model.DisabledPluginLoadError
		default:
			plain, err := h.Box.OpenConfig(inst.Config, p.SecretFields)
			if err != nil {
				reason = model.DisabledConfigInvalid
			} else {
				var cfg map[string]any
				if err := json.Unmarshal(plain, &cfg); err != nil {
					reason = model.DisabledConfigInvalid
				} else {
					cfg = FillConfigDefaults(p.Manifest.ConfigSchema, cfg)
					filled, _ := json.Marshal(cfg)
					if err := ValidateConfig(p.Schema, filled); err != nil {
						reason = model.DisabledConfigInvalid
					}
				}
			}
		}
		if reason == inst.DisabledReason {
			continue
		}
		if err := h.Store.SetInstanceDisabledReason(ctx, inst.ID, reason); err != nil {
			return err
		}
		updated := inst
		updated.DisabledReason = reason
		if h.Alerts != nil {
			if reason == "" {
				h.Alerts.ResolvePluginError(ctx, updated)
			} else {
				msg := "plugin instance disabled: " + reason
				if p != nil && p.Err != nil {
					msg = p.Err.Error()
				}
				h.Alerts.RaisePluginError(ctx, updated, msg)
			}
		}
	}
	return nil
}

// ValidateConfig validates plaintext config JSON against a compiled schema.
func ValidateConfig(schema interface{ Validate(any) error }, raw []byte) error {
	var v any
	if len(raw) == 0 {
		v = map[string]any{}
	} else if err := json.Unmarshal(raw, &v); err != nil {
		return fmt.Errorf("config must be a JSON object: %w", err)
	}
	if err := schema.Validate(v); err != nil {
		return fmt.Errorf("config does not match the plugin's schema: %w", err)
	}
	return nil
}

// ConfigFieldErrors returns schema validation errors keyed by JSON pointer.
func ConfigFieldErrors(schema interface{ Validate(any) error }, raw []byte) map[string]string {
	var v any
	if len(raw) == 0 || string(raw) == "null" {
		v = map[string]any{}
	} else if err := json.Unmarshal(raw, &v); err != nil {
		return map[string]string{"": "config must be a JSON object: " + err.Error()}
	}
	return SchemaFieldErrors(schema, v)
}
