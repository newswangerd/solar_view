package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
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
	Builtin string `json:"builtin"`
	// Scenario, when set, makes this profile a one-off scenario: it runs from
	// StartAt until it has used EnergyWh or EndAt passes, in the main forecast.
	// See docs/spec/02-data.md § Scenario profiles.
	Scenario  *ScenarioSettings `json:"scenario"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

// ScenarioSettings turns a load profile into a one-off scenario.
// See docs/spec/02-data.md § Scenario profiles.
type ScenarioSettings struct {
	StartAt  time.Time  `json:"start_at"`  // UTC; the profile can't run before this
	EndAt    *time.Time `json:"end_at"`    // UTC; the profile can't run at or after this
	EnergyWh *float64   `json:"energy_wh"` // stop once the profile has used this much energy since StartAt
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
	if name := strings.TrimSpace(p.Name); utf8.RuneCountInString(name) < 1 || utf8.RuneCountInString(name) > 100 {
		errs.Add("name", "must be 1-100 characters")
	}
	if len(p.Hours) > 8 {
		errs.Add("hours", "must have at most 8 windows")
	}
	for i, w := range p.Hours {
		prefix := fmt.Sprintf("hours[%d]", i)
		s, err := parseClock(w.Start)
		if err != nil {
			errs.Add(prefix+".start", "must be HH:MM")
			continue
		}
		e, err := parseClock(w.End)
		if err != nil {
			errs.Add(prefix+".end", "must be HH:MM or 24:00")
			continue
		}
		if s == e {
			errs.Add(prefix, "start and end must differ")
		}
	}
	if p.MaxEnergy != nil {
		if p.MaxEnergy.AmountWh <= 0 {
			errs.Add("max_energy.amount_wh", "must be greater than 0")
		}
		if p.MaxEnergy.Period != EnergyPeriodDay {
			errs.Add("max_energy.period", `must be "day"`)
		}
	}
	if p.MinStateOfChargePct < 0 || p.MinStateOfChargePct > 100 {
		errs.Add("min_state_of_charge_pct", "must be between 0 and 100")
	}
	if s := p.Scenario; s != nil {
		if s.StartAt.IsZero() {
			errs.Add("scenario.start_at", "is required")
		}
		if s.EndAt == nil && s.EnergyWh == nil {
			errs.Add("scenario", "set end_at, energy_wh or both")
		}
		if s.EndAt != nil && !s.EndAt.After(s.StartAt) {
			errs.Add("scenario.end_at", "must be after start_at")
		}
		if s.EnergyWh != nil && (*s.EnergyWh <= 0 || *s.EnergyWh > 10_000_000) {
			errs.Add("scenario.energy_wh", "must be between 0 and 10000000")
		}
	}
	return errs
}

// parseClock parses HH:MM (or 24:00) into minutes since midnight.
func parseClock(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	hh, err := twoDigits(s[0:2])
	if err != nil {
		return 0, err
	}
	mm, err := twoDigits(s[3:5])
	if err != nil {
		return 0, err
	}
	if mm > 59 {
		return 0, fmt.Errorf("invalid minutes in %q", s)
	}
	if hh == 24 {
		if mm != 0 {
			return 0, fmt.Errorf("invalid time %q", s)
		}
		return 1440, nil
	}
	if hh > 23 {
		return 0, fmt.Errorf("invalid hour in %q", s)
	}
	return hh*60 + mm, nil
}

func twoDigits(s string) (int, error) {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, fmt.Errorf("not a two-digit number")
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), nil
}
