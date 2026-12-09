package model

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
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
	BaseLoad                BaseLoadSettings `json:"base_load"`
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

// Base-load distribution modes.
const (
	BaseLoadDistributionHistory = "history"
	BaseLoadDistributionEven    = "even"
)

// BaseLoadSettings optionally replace the learned base load with a fixed daily
// energy budget. DailyKWh = 0 keeps the learned/default behavior.
type BaseLoadSettings struct {
	DailyKWh     float64 `json:"daily_kwh"`
	Distribution string  `json:"distribution"` // "history" | "even"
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
	p.Name = strings.TrimSpace(p.Name)
	if p.TimeZone == "" {
		p.TimeZone = "UTC"
	}
	if p.Inverters == nil {
		p.Inverters = []InverterLink{}
	}
	if p.Arrays == nil {
		p.Arrays = []Array{}
	}
	if p.AlertRules == nil {
		p.AlertRules = []AlertRule{}
	}
	for i := range p.AlertRules {
		if p.AlertRules[i].ID == "" {
			p.AlertRules[i].ID = NewID()
		}
	}
	for i := range p.Arrays {
		a := &p.Arrays[i]
		a.Name = strings.TrimSpace(a.Name)
		if a.ID == "" {
			a.ID = NewID()
		}
		if a.TemperatureCoefficientPctPC == 0 {
			a.TemperatureCoefficientPctPC = -0.4
		}
		if a.Horizon == nil {
			a.Horizon = []HorizonPoint{}
		}
		sort.SliceStable(a.Horizon, func(i, j int) bool {
			return a.Horizon[i].AzimuthDeg < a.Horizon[j].AzimuthDeg
		})
	}
	if p.Battery.RoundTripEfficiencyPct == 0 {
		p.Battery.RoundTripEfficiencyPct = 90
	}
	if p.SystemLossesPct == 0 {
		p.SystemLossesPct = 14
	}
	p.BaseLoad.Distribution = strings.ToLower(strings.TrimSpace(p.BaseLoad.Distribution))
	if p.BaseLoad.Distribution == "" {
		p.BaseLoad.Distribution = BaseLoadDistributionHistory
	}
	if p.Forecast.HorizonHours == 0 {
		p.Forecast.HorizonHours = 168
	}
	if p.Forecast.StepMinutes == 0 {
		p.Forecast.StepMinutes = 60
	}
	if p.Forecast.StaleAfterMinutes == 0 {
		p.Forecast.StaleAfterMinutes = 15
	}
	if p.Polling.InverterSeconds == 0 {
		p.Polling.InverterSeconds = 60
	}
	if p.Polling.WeatherSeconds == 0 {
		p.Polling.WeatherSeconds = 3600
	}
	if p.CalibrationFactor == 0 {
		p.CalibrationFactor = 1.0
	}
}

// Validate checks every rule in docs/spec/02-data.md § Validation that does
// not need the database. Reference checks (plugin instance existence and
// type) are done by the API.
func (p *PowerPlant) Validate() ValidationErrors {
	errs := ValidationErrors{}
	if name := strings.TrimSpace(p.Name); utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 100 {
		errs.Add("name", "must be 1-100 characters")
	}
	if p.Latitude < -90 || p.Latitude > 90 {
		errs.Add("latitude", "must be between -90 and 90")
	}
	if p.Longitude < -180 || p.Longitude > 180 {
		errs.Add("longitude", "must be between -180 and 180")
	}
	if _, err := time.LoadLocation(p.TimeZone); err != nil {
		errs.Add("time_zone", "is not a valid IANA time zone")
	}

	seenInverters := map[string]bool{}
	for i, link := range p.Inverters {
		if link.PluginInstanceID == "" {
			errs.Add(pathf("inverters[%d].plugin_instance_id", i), "is required")
		} else if seenInverters[link.PluginInstanceID] {
			errs.Add(pathf("inverters[%d].plugin_instance_id", i), "may appear only once")
		}
		seenInverters[link.PluginInstanceID] = true
		if link.BatteryCapacityWh < 0 {
			errs.Add(pathf("inverters[%d].battery_capacity_wh", i), "must be 0 or greater")
		}
	}

	if len(p.Arrays) > 20 {
		errs.Add("arrays", "must have at most 20 entries")
	}
	for i, a := range p.Arrays {
		prefix := pathf("arrays[%d]", i)
		if n := strings.TrimSpace(a.Name); utf8.RuneCountInString(n) < 1 || utf8.RuneCountInString(n) > 100 {
			errs.Add(prefix+".name", "must be 1-100 characters")
		}
		if a.CapacityW <= 0 || a.CapacityW > 1000000 {
			errs.Add(prefix+".capacity_w", "must be greater than 0 and at most 1000000")
		}
		if a.AzimuthDeg < -180 || a.AzimuthDeg > 180 {
			errs.Add(prefix+".azimuth_deg", "must be between -180 and 180")
		}
		if a.TiltDeg < 0 || a.TiltDeg > 90 {
			errs.Add(prefix+".tilt_deg", "must be between 0 and 90")
		}
		if a.TemperatureCoefficientPctPC < -1 || a.TemperatureCoefficientPctPC > 0 {
			errs.Add(prefix+".temperature_coefficient_pct_per_c", "must be between -1 and 0")
		}
		if a.ChargeControllerLimitW != nil && *a.ChargeControllerLimitW <= 0 {
			errs.Add(prefix+".charge_controller_limit_w", "must be greater than 0")
		}
		if len(a.Horizon) > 72 {
			errs.Add(prefix+".horizon", "must have at most 72 points")
		}
		seenAz := map[float64]bool{}
		for j, h := range a.Horizon {
			hp := pathf("%s.horizon[%d]", prefix, j)
			if h.AzimuthDeg < -180 || h.AzimuthDeg > 180 {
				errs.Add(hp+".azimuth_deg", "must be between -180 and 180")
			}
			if h.ElevationDeg < 0 || h.ElevationDeg > 90 {
				errs.Add(hp+".elevation_deg", "must be between 0 and 90")
			}
			if seenAz[h.AzimuthDeg] {
				errs.Add(hp+".azimuth_deg", "duplicate azimuth")
			}
			seenAz[h.AzimuthDeg] = true
		}
	}

	if p.Battery.CapacityWh <= 0 {
		errs.Add("battery.capacity_wh", "must be greater than 0")
	}
	if p.Battery.ReservePct < 0 || p.Battery.ReservePct > 90 {
		errs.Add("battery.reserve_pct", "must be between 0 and 90")
	}
	if p.Battery.MaxChargeW <= 0 {
		errs.Add("battery.max_charge_w", "must be greater than 0")
	}
	if p.Battery.MaxDischargeW <= 0 {
		errs.Add("battery.max_discharge_w", "must be greater than 0")
	}
	if p.Battery.RoundTripEfficiencyPct < 50 || p.Battery.RoundTripEfficiencyPct > 100 {
		errs.Add("battery.round_trip_efficiency_pct", "must be between 50 and 100")
	}

	if p.Inverter.MaxOutputW <= 0 {
		errs.Add("inverter.max_output_w", "must be greater than 0")
	}
	if p.Inverter.IdleW < 0 || p.Inverter.IdleW > 1000 {
		errs.Add("inverter.idle_w", "must be between 0 and 1000")
	}

	if p.SystemLossesPct < 0 || p.SystemLossesPct > 50 {
		errs.Add("system_losses_pct", "must be between 0 and 50")
	}
	if p.DefaultBaseLoadW < 0 {
		errs.Add("default_base_load_w", "must be 0 or greater")
	}
	if p.BaseLoad.DailyKWh < 0 || p.BaseLoad.DailyKWh > 10000 {
		errs.Add("base_load.daily_kwh", "must be between 0 and 10000")
	}
	switch p.BaseLoad.Distribution {
	case "", BaseLoadDistributionEven, BaseLoadDistributionHistory:
	default:
		errs.Add("base_load.distribution", "must be even or history")
	}
	if p.Forecast.HorizonHours < 24 || p.Forecast.HorizonHours > 336 {
		errs.Add("forecast.horizon_hours", "must be between 24 and 336")
	}
	switch p.Forecast.StepMinutes {
	case 15, 30, 60:
	default:
		errs.Add("forecast.step_minutes", "must be one of 15, 30, 60")
	}
	if p.Forecast.StaleAfterMinutes < 1 || p.Forecast.StaleAfterMinutes > 1440 {
		errs.Add("forecast.stale_after_minutes", "must be between 1 and 1440")
	}
	if p.Polling.InverterSeconds < 10 || p.Polling.InverterSeconds > 3600 {
		errs.Add("polling.inverter_seconds", "must be between 10 and 3600")
	}
	if p.Polling.WeatherSeconds < 600 || p.Polling.WeatherSeconds > 86400 {
		errs.Add("polling.weather_seconds", "must be between 600 and 86400")
	}

	for i, rule := range p.AlertRules {
		prefix := pathf("alert_rules[%d]", i)
		for _, t := range rule.Types {
			if !KnownAlertType(t) {
				errs.Add(prefix+".types", "contains unknown alert type "+t)
			}
		}
		if rule.MinSeverity != "" && SeverityRank(rule.MinSeverity) < 0 {
			errs.Add(prefix+".min_severity", "must be info, warning or critical")
		}
		if rule.LeadTimeHours < 0 || rule.LeadTimeHours > 336 {
			errs.Add(prefix+".lead_time_hours", "must be 0 or between 1 and 336")
		}
	}
	return errs
}

// KnownAlertType reports whether t is a defined alert type.
func KnownAlertType(t string) bool {
	switch t {
	case AlertBatteryEmpty, AlertSOCBelowMinimum, AlertProfileBlocked,
		AlertCurtailment, AlertStaleData, AlertPluginError:
		return true
	}
	return false
}

func pathf(format string, args ...any) string {
	return fmt.Sprintf(format, args...)
}
