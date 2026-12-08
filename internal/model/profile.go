package model

import (
	"encoding/json"
	"time"
)

// LoadProfile describes when a load may run and how much power it draws.
// See docs/spec/02-data.md § Load profile and docs/spec/06-forecast.md.
type LoadProfile struct {
	ID           string       `json:"id"`
	PowerPlantID string       `json:"power_plant_id"`
	Name         string       `json:"name"`
	Enabled      bool         `json:"enabled"`
	Hours        []TimeWindow `json:"hours"`
	// PowerExpression is an expr expression evaluated every forecast step.
	// It returns the AVERAGE power in W the load would draw over the step
	// window if it is allowed to run (e.g. "3500", "cfg.power_w", or
	// "data.weather.temperature < 10 ? duty(cfg.heater_power_w, 30) : 0").
	// 0 means no demand. Inputs come only from the `cfg` (Config) and `data`
	// variables; expressions are never templated.
	// Required for regular profiles; ignored for built-ins.
	// See docs/spec/06-forecast.md § Power expressions.
	PowerExpression string `json:"power_expression"`
	// Config holds the profile's configuration values, exposed to the power
	// expression as `cfg` (and passed to built-ins' New). Validated against
	// ConfigSchema when one is set.
	Config map[string]any `json:"config"`
	// ConfigSchema is an optional JSON Schema for Config. It is copied from
	// the template or built-in that created the profile, and lets the UI
	// render a form for Config.
	ConfigSchema             json.RawMessage `json:"config_schema"`
	MaxEnergy                *EnergyLimit    `json:"max_energy"`
	Flexible                 bool            `json:"flexible"`
	Priority                 int             `json:"priority"` // larger = higher priority
	MinStateOfChargePct      float64         `json:"min_state_of_charge_pct"`
	LoadControllerInstanceID string          `json:"load_controller_instance_id"`
	Template                 string          `json:"template"`
	// Builtin is the name of a built-in profile (internal/profile/builtin),
	// or "" for a regular profile. When set, Config is validated against the
	// built-in's config_schema and the built-in computes the power each step
	// (PowerExpression is ignored). See docs/spec/06-forecast.md.
	Builtin   string    `json:"builtin"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TimeWindow is a local-time window "HH:MM"–"HH:MM". End may be "24:00".
// End < Start means the window crosses midnight.
type TimeWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

// EnergyLimit bounds the energy a profile may use per period.
type EnergyLimit struct {
	AmountWh float64 `json:"amount_wh"`
	Period   string  `json:"period"` // only "day" is supported for now
}

// EnergyPeriodDay is the only supported EnergyLimit period.
const EnergyPeriodDay = "day"

// Validate checks the rules in docs/spec/02-data.md § Load profile that do
// not need the database. Power expression compilation, name uniqueness and the
// controller reference are checked by the API.
func (p *LoadProfile) Validate() ValidationErrors {
	errs := ValidationErrors{}
	// TODO(M4): implement.
	return errs
}
