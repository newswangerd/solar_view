package model

import (
	"encoding/json"
	"time"
)

// LoadProfile describes when a load may run and how much power it draws.
// See docs/spec/02-data.md § Load profile and docs/spec/06-forecast.md.
type LoadProfile struct {
	ID                       string       `json:"id"`
	PowerPlantID             string       `json:"power_plant_id"`
	Name                     string       `json:"name"`
	Enabled                  bool         `json:"enabled"`
	Hours                    []TimeWindow `json:"hours"`
	PowerW                   float64      `json:"power_w"`
	MaxEnergy                *EnergyLimit `json:"max_energy"`
	Flexible                 bool         `json:"flexible"`
	Priority                 int          `json:"priority"` // larger = higher priority
	MinStateOfChargePct      float64      `json:"min_state_of_charge_pct"`
	Condition                string       `json:"condition"`
	LoadControllerInstanceID string       `json:"load_controller_instance_id"`
	Template                 string       `json:"template"`
	// Builtin is the name of a built-in profile (internal/profile/builtin),
	// or "" for a regular profile. When set, BuiltinConfig is validated
	// against the built-in's config_schema and the built-in computes the
	// power each step (PowerW is ignored). See docs/spec/06-forecast.md.
	Builtin       string          `json:"builtin"`
	BuiltinConfig json.RawMessage `json:"builtin_config"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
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
// not need the database. Condition compilation, name uniqueness and the
// controller reference are checked by the API.
func (p *LoadProfile) Validate() ValidationErrors {
	errs := ValidationErrors{}
	// TODO(M4): implement.
	return errs
}
