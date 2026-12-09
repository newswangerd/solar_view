package forecast

import (
	"fmt"
	"time"

	"solarview/internal/model"
)

// ScenarioDoneToleranceWh is how close to its target a profile run counts as done.
const ScenarioDoneToleranceWh = 0.5

// ResolvedLoad is one scenario load with absolute UTC times.
type ResolvedLoad struct {
	ScenarioID  string
	LoadIndex   int // index in Scenario.Loads
	Name        string
	Kind        string    // model.ScenarioLoadFixed or model.ScenarioLoadProfile
	Start       time.Time // UTC
	End         time.Time // fixed only
	PowerW      float64   // fixed only: average W over [Start, End)
	ProfileID   string    // profile only
	TargetWh    float64   // profile only: Loads[i].EnergyWh
	DeliveredWh float64   // profile only: energy delivered before Input.Start (set by the runner)
}

// ResolveScenario turns a scenario's loads into absolute times for startDay in
// loc. See docs/spec/06-forecast.md § Scenarios › Resolving times.
func ResolveScenario(sc model.Scenario, startDay string, loc *time.Location) ([]ResolvedLoad, error) {
	day, err := time.ParseInLocation("2006-01-02", startDay, loc)
	if err != nil {
		return nil, fmt.Errorf("parsing start day %q: %w", startDay, err)
	}
	y, m, d := day.Date()
	out := make([]ResolvedLoad, 0, len(sc.Loads))
	for i, l := range sc.Loads {
		startMin, err := clockMinutes(l.Start)
		if err != nil {
			return nil, fmt.Errorf("load %d start: %w", i, err)
		}
		start := time.Date(y, m, d+l.Day, 0, startMin, 0, 0, loc)
		rl := ResolvedLoad{
			ScenarioID: sc.ID,
			LoadIndex:  i,
			Name:       l.Name,
			Kind:       l.Kind,
			Start:      start.UTC(),
		}
		switch l.Kind {
		case model.ScenarioLoadFixed:
			endMin, err := clockMinutes(l.End)
			if err != nil {
				return nil, fmt.Errorf("load %d end: %w", i, err)
			}
			var end time.Time
			if endMin > startMin {
				end = time.Date(y, m, d+l.Day, 0, endMin, 0, 0, loc)
			} else {
				end = time.Date(y, m, d+l.Day+1, 0, endMin, 0, 0, loc)
			}
			rl.End = end.UTC()
			switch {
			case l.PowerW != nil:
				rl.PowerW = *l.PowerW
			case l.EnergyWh != nil:
				rl.PowerW = *l.EnergyWh / end.Sub(start).Hours()
			}
		case model.ScenarioLoadProfile:
			rl.ProfileID = l.ProfileID
			if l.EnergyWh != nil {
				rl.TargetWh = *l.EnergyWh
			}
		default:
			return nil, fmt.Errorf("load %d has unknown kind %q", i, l.Kind)
		}
		out = append(out, rl)
	}
	return out, nil
}

// clockMinutes parses "HH:MM" into minutes since midnight, with "24:00" = 1440.
func clockMinutes(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	hh := int(s[0]-'0')*10 + int(s[1]-'0')
	mm := int(s[3]-'0')*10 + int(s[4]-'0')
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' ||
		s[3] < '0' || s[3] > '9' || s[4] < '0' || s[4] > '9' || mm > 59 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	if hh == 24 {
		if mm != 0 {
			return 0, fmt.Errorf("invalid time %q", s)
		}
		return 1440, nil
	}
	if hh > 23 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	return hh*60 + mm, nil
}
