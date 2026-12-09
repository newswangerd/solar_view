package model

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Scenario is a saved set of one-off loads for a power plant.
// See docs/spec/02-data.md § Scenario and docs/spec/06-forecast.md § Scenarios.
type Scenario struct {
	ID           string              `json:"id"`
	PowerPlantID string              `json:"power_plant_id"`
	Name         string              `json:"name"`
	Loads        []ScenarioLoad      `json:"loads"`
	Activation   *ScenarioActivation `json:"activation"`  // nil = not active
	FinishedAt   *time.Time          `json:"finished_at"` // set when an activation finished on its own
	CreatedAt    time.Time           `json:"created_at"`
	UpdatedAt    time.Time           `json:"updated_at"`
}

// ScenarioActivation records when and on which local day a scenario was activated.
type ScenarioActivation struct {
	StartDay    string    `json:"start_day"` // plant-local YYYY-MM-DD that "day 0" refers to
	ActivatedAt time.Time `json:"activated_at"`
}

// Scenario load kinds.
const (
	ScenarioLoadFixed   = "fixed"
	ScenarioLoadProfile = "profile"
)

// ScenarioLoad is one load inside a scenario.
type ScenarioLoad struct {
	Kind      string   `json:"kind"` // ScenarioLoadFixed or ScenarioLoadProfile
	Name      string   `json:"name"`
	Day       int      `json:"day"`        // days after the start day: 0 = the start day
	Start     string   `json:"start"`      // local "HH:MM"
	End       string   `json:"end"`        // fixed only: local "HH:MM" or "24:00"
	PowerW    *float64 `json:"power_w"`    // fixed only
	EnergyWh  *float64 `json:"energy_wh"`  // fixed: total energy over the block; profile: energy target
	ProfileID string   `json:"profile_id"` // profile only
}

// Validate checks the rules in docs/spec/02-data.md § Scenario that do not need
// the database. It trims the scenario and load names in place. Name uniqueness
// and profile references are checked by the API.
func (sc *Scenario) Validate() ValidationErrors {
	errs := ValidationErrors{}
	sc.Name = strings.TrimSpace(sc.Name)
	if n := utf8.RuneCountInString(sc.Name); n < 1 || n > 100 {
		errs.Add("name", "must be 1-100 characters")
	}
	if len(sc.Loads) < 1 || len(sc.Loads) > 20 {
		errs.Add("loads", "must have 1-20 loads")
	}

	usedProfiles := map[string]bool{}
	for i := range sc.Loads {
		l := &sc.Loads[i]
		l.Name = strings.TrimSpace(l.Name)
		prefix := fmt.Sprintf("loads[%d]", i)

		if l.Kind != ScenarioLoadFixed && l.Kind != ScenarioLoadProfile {
			errs.Add(prefix+".kind", `must be "fixed" or "profile"`)
			// With an unknown kind only the common checks apply.
			if n := utf8.RuneCountInString(l.Name); n < 1 || n > 100 {
				errs.Add(prefix+".name", "must be 1-100 characters")
			}
			if l.Day < 0 || l.Day > 13 {
				errs.Add(prefix+".day", "must be between 0 and 13")
			}
			if startMin, err := parseClock(l.Start); err != nil || startMin >= 1440 {
				errs.Add(prefix+".start", "must be HH:MM")
			}
			continue
		}

		if n := utf8.RuneCountInString(l.Name); n < 1 || n > 100 {
			errs.Add(prefix+".name", "must be 1-100 characters")
		}
		if l.Day < 0 || l.Day > 13 {
			errs.Add(prefix+".day", "must be between 0 and 13")
		}
		startMin, startErr := parseClock(l.Start)
		if startErr != nil || startMin >= 1440 {
			errs.Add(prefix+".start", "must be HH:MM")
		}

		if l.Kind == ScenarioLoadFixed {
			endMin, endErr := parseClock(l.End)
			if endErr != nil {
				errs.Add(prefix+".end", "must be HH:MM or 24:00")
			} else if startErr == nil && startMin < 1440 && endMin == startMin {
				errs.Add(prefix+".end", "start and end must differ")
			}

			hasPower := l.PowerW != nil
			hasEnergy := l.EnergyWh != nil
			switch {
			case hasPower == hasEnergy:
				errs.Add(prefix+".power_w", "set exactly one of power_w and energy_wh")
			case hasPower:
				if *l.PowerW <= 0 || *l.PowerW > 1_000_000 {
					errs.Add(prefix+".power_w", "must be between 0 and 1000000")
				}
			default:
				if *l.EnergyWh <= 0 || *l.EnergyWh > 10_000_000 {
					errs.Add(prefix+".energy_wh", "must be between 0 and 10000000")
				}
			}
			if l.ProfileID != "" {
				errs.Add(prefix+".profile_id", "must be empty for fixed loads")
			}
			continue
		}

		// Profile load.
		switch {
		case l.ProfileID == "":
			errs.Add(prefix+".profile_id", "is required")
		case usedProfiles[l.ProfileID]:
			errs.Add(prefix+".profile_id", "is already used by another load in this scenario")
		default:
			usedProfiles[l.ProfileID] = true
		}
		if l.EnergyWh == nil {
			errs.Add(prefix+".energy_wh", "is required")
		} else if *l.EnergyWh <= 0 || *l.EnergyWh > 10_000_000 {
			errs.Add(prefix+".energy_wh", "must be between 0 and 10000000")
		}
		if l.End != "" {
			errs.Add(prefix+".end", "must be empty for profile loads")
		}
		if l.PowerW != nil {
			errs.Add(prefix+".power_w", "must be empty for profile loads")
		}
	}
	return errs
}

// ScenarioLoadResult is the outcome of one scenario load in a forecast.
type ScenarioLoadResult struct {
	ScenarioID  string     `json:"scenario_id"`
	LoadIndex   int        `json:"load_index"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	ProfileID   string     `json:"profile_id"` // "" for fixed loads
	StartTime   time.Time  `json:"start_time"`
	EndTime     *time.Time `json:"end_time"`
	EnergyWh    float64    `json:"energy_wh"` // fixed: PowerW × block hours; profile: TargetWh
	DeliveredWh float64    `json:"delivered_wh"`
	Completed   bool       `json:"completed"`
}

// ScenarioComparison contrasts a baseline forecast with a scenario forecast.
type ScenarioComparison struct {
	Baseline      ForecastOutcome      `json:"baseline"`
	Scenario      ForecastOutcome      `json:"scenario"`
	NewEvents     []Event              `json:"new_events"`
	ProfileEnergy []ProfileEnergyDelta `json:"profile_energy"`
}

// ForecastOutcome is the summary of one forecast used by Compare.
type ForecastOutcome struct {
	MinSOCPct      float64    `json:"min_soc_pct"`
	MinSOCTime     *time.Time `json:"min_soc_time"`
	EndSOCPct      float64    `json:"end_soc_pct"`
	BatteryEmptyAt *time.Time `json:"battery_empty_at"`
	UnmetWh        float64    `json:"unmet_wh"`
	CurtailedWh    float64    `json:"curtailed_wh"`
}

// ProfileEnergyDelta is the energy one profile uses with and without a scenario.
type ProfileEnergyDelta struct {
	ProfileID  string  `json:"profile_id"`
	BaselineWh float64 `json:"baseline_wh"`
	ScenarioWh float64 `json:"scenario_wh"`
}

// ScenarioSimulation is the response of the simulate endpoint.
type ScenarioSimulation struct {
	StartDay   string             `json:"start_day"`
	Baseline   Forecast           `json:"baseline"`
	Scenario   Forecast           `json:"scenario"`
	Comparison ScenarioComparison `json:"comparison"`
}
