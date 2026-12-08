// Package forecast contains the pure forecast engine (engine.go, events.go)
// and the runner that loads data and saves results (runner.go).
// See docs/spec/06-forecast.md.
package forecast

import (
	"sort"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/solar"
)

// ProfileInit is a profile's state at the start of the forecast.
type ProfileInit struct {
	Running       bool
	RunningSince  *time.Time
	EnergyTodayWh float64
	LastPowerW    float64 // average W in the step before t0 (exposed as profile.power)
}

// BuiltinProfile is a configured built-in profile plus its definition flags.
type BuiltinProfile struct {
	Instance  builtin.Instance
	Kind      builtin.Kind
	Mandatory bool
}

// Input is everything the engine needs. The engine does no I/O.
type Input struct {
	Plant           model.PowerPlant
	Profiles        []model.LoadProfile           // enabled only, priority descending
	Powers          map[string]*profile.PowerExpr // by profile ID, regular (non-built-in) profiles
	Builtins        map[string]BuiltinProfile     // by profile ID, only for built-in profiles
	Start           time.Time                     // t0, already truncated to the step
	StartSOC        float64
	Weather         []model.WeatherSnapshot    // sorted by PeriodStart
	BaseLoad        [24]float64                // by local hour
	InitialProfiles map[string]ProfileInit     // by profile ID
	InitialSnow     map[string]solar.SnowState // by array ID
	Calibration     float64
	GeneratedAt     time.Time
	Stale           bool
}

// Run simulates the plant over the forecast horizon.
// Follow docs/spec/06-forecast.md § Engine "Per step, in this exact order".
func Run(in Input) model.Forecast {
	f := model.Forecast{
		PowerPlantID: in.Plant.ID,
		GeneratedAt:  in.GeneratedAt,
		Stale:        in.Stale,
		StartSOCPct:  in.StartSOC,
		Steps:        []model.ForecastStep{},
		Events:       []model.Event{},
	}
	// TODO(M7): implement the step loop, battery model, two-pass allocation
	// and events (events.go).
	return f
}

// WeatherAt returns the snapshot whose [PeriodStart, PeriodEnd) contains t,
// or nil. list must be sorted by PeriodStart.
func WeatherAt(list []model.WeatherSnapshot, t time.Time) *model.WeatherSnapshot {
	i := sort.Search(len(list), func(i int) bool { return list[i].PeriodEnd.After(t) })
	if i < len(list) && !list[i].PeriodStart.After(t) {
		return &list[i]
	}
	return nil
}
