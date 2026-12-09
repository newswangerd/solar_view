package forecast

import (
	"fmt"
	"math"
	"sort"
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

// Compare contrasts a baseline forecast with a scenario forecast.
// See docs/spec/06-forecast.md § Scenarios › Comparison.
func Compare(baseline, scenario model.Forecast) model.ScenarioComparison {
	cmp := model.ScenarioComparison{
		Baseline:      outcome(baseline),
		Scenario:      outcome(scenario),
		NewEvents:     []model.Event{},
		ProfileEnergy: []model.ProfileEnergyDelta{},
	}

	keys := make(map[string]bool, len(baseline.Events))
	for _, e := range baseline.Events {
		keys[e.Type+"|"+e.ProfileID+"|"+e.LocalDay] = true
	}
	for _, e := range scenario.Events {
		if !keys[e.Type+"|"+e.ProfileID+"|"+e.LocalDay] {
			cmp.NewEvents = append(cmp.NewEvents, e)
		}
	}

	baselineWh := map[string]float64{}
	scenarioWh := map[string]float64{}
	for _, s := range baseline.Steps {
		for id, ps := range s.Profiles {
			baselineWh[id] += ps.PowerW * s.StepHours
		}
	}
	for _, s := range scenario.Steps {
		for id, ps := range s.Profiles {
			scenarioWh[id] += ps.PowerW * s.StepHours
		}
	}
	ids := make(map[string]bool, len(baselineWh)+len(scenarioWh))
	for id := range baselineWh {
		ids[id] = true
	}
	for id := range scenarioWh {
		ids[id] = true
	}
	for id := range ids {
		b, s := baselineWh[id], scenarioWh[id]
		if math.Abs(s-b) >= 1 {
			cmp.ProfileEnergy = append(cmp.ProfileEnergy, model.ProfileEnergyDelta{
				ProfileID: id, BaselineWh: b, ScenarioWh: s,
			})
		}
	}
	sort.Slice(cmp.ProfileEnergy, func(i, j int) bool {
		di := cmp.ProfileEnergy[i].ScenarioWh - cmp.ProfileEnergy[i].BaselineWh
		dj := cmp.ProfileEnergy[j].ScenarioWh - cmp.ProfileEnergy[j].BaselineWh
		if di != dj {
			return di < dj
		}
		return cmp.ProfileEnergy[i].ProfileID < cmp.ProfileEnergy[j].ProfileID
	})
	return cmp
}

func outcome(f model.Forecast) model.ForecastOutcome {
	o := model.ForecastOutcome{
		MinSOCPct: f.StartSOCPct,
		EndSOCPct: f.StartSOCPct,
	}
	if len(f.Steps) > 0 {
		best := f.Steps[0].StateOfChargeEndPct
		var bestTime *time.Time
		for i, s := range f.Steps {
			if i == 0 || s.StateOfChargeEndPct < best {
				best = s.StateOfChargeEndPct
				end := s.Time.Add(time.Duration(s.StepHours * float64(time.Hour)))
				bestTime = &end
			}
		}
		// StartSOCPct wins only when it is strictly lower than every step end.
		if best <= f.StartSOCPct {
			o.MinSOCPct = best
			o.MinSOCTime = bestTime
		}
		o.EndSOCPct = f.Steps[len(f.Steps)-1].StateOfChargeEndPct
	}
	for _, s := range f.Steps {
		o.UnmetWh += s.UnmetW * s.StepHours
		o.CurtailedWh += s.CurtailedW * s.StepHours
	}
	for i := range f.Events {
		if f.Events[i].Type == model.AlertBatteryEmpty {
			t := f.Events[i].Time
			o.BatteryEmptyAt = &t
			break
		}
	}
	return o
}
