package model

import (
	"time"
)

// PowerPlant is one home with all of its inverters, batteries and panels.
// See docs/spec/02-data.md § Power plant.
type PowerPlant struct {
	ID                      string           `json:"id"`
	Name                    string           `json:"name"`
	Latitude                float64          `json:"latitude"`
	Longitude               float64          `json:"longitude"`
	TimeZone                string           `json:"time_zone"`
	Inverters               []InverterLink   `json:"inverters"`
	WeatherPluginInstanceID string           `json:"weather_plugin_instance_id"`
	Arrays                  []Array          `json:"arrays"`
	Battery                 Battery          `json:"battery"`
	Inverter                Inverter         `json:"inverter"`
	SystemLossesPct         float64          `json:"system_losses_pct"`
	DefaultBaseLoadW        float64          `json:"default_base_load_w"`
	Forecast                ForecastSettings `json:"forecast"`
	Polling                 PollingSettings  `json:"polling"`
	AlertRules              []AlertRule      `json:"alert_rules"`
	CalibrationFactor       float64          `json:"calibration_factor"` // read-only, computed
	CreatedAt               time.Time        `json:"created_at"`
	UpdatedAt               time.Time        `json:"updated_at"`
}

// InverterLink connects an inverter plugin instance to a plant.
type InverterLink struct {
	PluginInstanceID  string  `json:"plugin_instance_id"`
	BatteryCapacityWh float64 `json:"battery_capacity_wh"` // weight for SOC averaging
}

// Array is a group of panels with the same orientation.
type Array struct {
	ID                          string         `json:"id"`
	Name                        string         `json:"name"`
	CapacityW                   float64        `json:"capacity_w"`
	AzimuthDeg                  float64        `json:"azimuth_deg"` // 0 = south, -90 = east, 90 = west
	TiltDeg                     float64        `json:"tilt_deg"`
	TemperatureCoefficientPctPC float64        `json:"temperature_coefficient_pct_per_c"`
	ChargeControllerLimitW      *float64       `json:"charge_controller_limit_w"`
	Horizon                     []HorizonPoint `json:"horizon"`
}

// HorizonPoint is one point of the horizon profile (array azimuth convention).
type HorizonPoint struct {
	AzimuthDeg   float64 `json:"azimuth_deg"`
	ElevationDeg float64 `json:"elevation_deg"`
}

// Battery describes the plant's battery bank.
type Battery struct {
	CapacityWh             float64 `json:"capacity_wh"`
	ReservePct             float64 `json:"reserve_pct"`
	MaxChargeW             float64 `json:"max_charge_w"`
	MaxDischargeW          float64 `json:"max_discharge_w"`
	RoundTripEfficiencyPct float64 `json:"round_trip_efficiency_pct"`
}

// Inverter describes the plant's inverter limits.
type Inverter struct {
	MaxOutputW float64 `json:"max_output_w"`
	IdleW      float64 `json:"idle_w"`
}

// ForecastSettings controls the forecast engine for a plant.
type ForecastSettings struct {
	HorizonHours      int `json:"horizon_hours"`
	StepMinutes       int `json:"step_minutes"`
	StaleAfterMinutes int `json:"stale_after_minutes"`
}

// PollingSettings controls how often plugins are polled.
type PollingSettings struct {
	InverterSeconds int `json:"inverter_seconds"`
	WeatherSeconds  int `json:"weather_seconds"`
}

// Location returns the plant's time zone. TimeZone has been validated, so a
// failure here is a programming error.
func (p *PowerPlant) Location() *time.Location {
	loc, err := time.LoadLocation(p.TimeZone)
	if err != nil {
		panic("model: invalid validated time zone " + p.TimeZone)
	}
	return loc
}

// ApplyDefaults fills zero values with defaults. The time zone default is
// filled by the API (it needs internal/tz). See docs/spec/02-data.md § Defaults.
func (p *PowerPlant) ApplyDefaults() {
	// TODO(M4): implement every default from docs/spec/02-data.md § Defaults
	// (except time_zone, which the API fills via tz.Lookup). Also generate
	// missing Array IDs with NewID() and sort horizon points by azimuth.
}

// Validate checks every rule in docs/spec/02-data.md § Validation that does
// not need the database. Reference checks (plugin instance existence and
// type) are done by the API.
func (p *PowerPlant) Validate() ValidationErrors {
	errs := ValidationErrors{}
	// TODO(M4): implement all rules from docs/spec/02-data.md § Validation.
	return errs
}
