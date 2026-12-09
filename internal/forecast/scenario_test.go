package forecast

import (
	"math"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/solar"
)

func fixedLoad(index int, start, end time.Time, powerW float64) ResolvedLoad {
	return ResolvedLoad{
		ScenarioID: "s1", LoadIndex: index, Name: "fixed", Kind: model.ScenarioLoadFixed,
		Start: start, End: end, PowerW: powerW,
	}
}

func profileRun(index int, start time.Time, profileID string, targetWh float64) ResolvedLoad {
	return ResolvedLoad{
		ScenarioID: "s1", LoadIndex: index, Name: "run", Kind: model.ScenarioLoadProfile,
		Start: start, ProfileID: profileID, TargetWh: targetWh,
	}
}

func runScenario(t *testing.T, plant model.PowerPlant, profiles []model.LoadProfile, loads []ResolvedLoad, weather []model.WeatherSnapshot, base [24]float64, soc float64) model.Forecast {
	t.Helper()
	sorted := append([]model.LoadProfile(nil), profiles...)
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[j].Priority > sorted[i].Priority {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	powers := map[string]*profile.PowerExpr{}
	for _, p := range sorted {
		if p.Builtin != "" {
			continue
		}
		e, err := profile.CompilePower(p.PowerExpression)
		if err != nil {
			t.Fatalf("compile %q: %v", p.PowerExpression, err)
		}
		powers[p.ID] = e
	}
	return Run(Input{
		Plant:           plant,
		Profiles:        sorted,
		Powers:          powers,
		Builtins:        map[string]BuiltinProfile{},
		ScenarioLoads:   loads,
		Start:           utc("2026-06-21T00:00:00Z"),
		StartSOC:        soc,
		Weather:         weather,
		BaseLoad:        base,
		InitialProfiles: map[string]ProfileInit{},
		InitialSnow:     map[string]solar.SnowState{},
		Calibration:     1,
		GeneratedAt:     utc("2026-06-21T00:00:00Z"),
	})
}

func TestResolveScenario(t *testing.T) {
	loc, err := time.LoadLocation("America/Denver")
	if err != nil {
		t.Fatal(err)
	}
	p800 := 800.0
	p3000 := 3000.0
	e4000 := 4000.0
	e24000 := 24000.0
	e25000 := 25000.0
	e50000 := 50000.0

	tests := []struct {
		name     string
		startDay string
		load     model.ScenarioLoad
		start    time.Time
		end      time.Time
		powerW   float64
		profile  string
		targetWh float64
		duration time.Duration
		wantErr  bool
	}{
		{
			name: "fixed evening", startDay: "2026-12-09",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 0, Start: "17:00", End: "23:00", PowerW: &p800},
			start: utc("2026-12-10T00:00:00Z"), end: utc("2026-12-10T06:00:00Z"), powerW: 800,
		},
		{
			name: "fixed next day", startDay: "2026-12-09",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 1, Start: "09:00", End: "10:30", PowerW: &p3000},
			start: utc("2026-12-10T16:00:00Z"), end: utc("2026-12-10T17:30:00Z"), powerW: 3000,
		},
		{
			name: "fixed across midnight", startDay: "2026-12-09",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 0, Start: "22:00", End: "02:00", EnergyWh: &e4000},
			start: utc("2026-12-10T05:00:00Z"), end: utc("2026-12-10T09:00:00Z"), powerW: 1000,
		},
		{
			name: "fixed all day", startDay: "2026-12-09",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 0, Start: "00:00", End: "24:00", EnergyWh: &e24000},
			start: utc("2026-12-09T07:00:00Z"), end: utc("2026-12-10T07:00:00Z"), powerW: 1000,
		},
		{
			name: "fixed all day across DST", startDay: "2026-11-01",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 0, Start: "00:00", End: "24:00", EnergyWh: &e25000},
			start: utc("2026-11-01T06:00:00Z"), end: utc("2026-11-02T07:00:00Z"), powerW: 1000,
			duration: 25 * time.Hour,
		},
		{
			name: "profile", startDay: "2026-12-09",
			load:  model.ScenarioLoad{Kind: model.ScenarioLoadProfile, Day: 0, Start: "14:00", EnergyWh: &e50000, ProfileID: "p1"},
			start: utc("2026-12-09T21:00:00Z"), profile: "p1", targetWh: 50000,
		},
		{
			name: "bad start day", startDay: "2026-13-01",
			load:    model.ScenarioLoad{Kind: model.ScenarioLoadFixed, Day: 0, Start: "17:00", End: "18:00", PowerW: &p800},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sc := model.Scenario{ID: "s1", Loads: []model.ScenarioLoad{tt.load}}
			loads, err := ResolveScenario(sc, tt.startDay, loc)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(loads) != 1 {
				t.Fatalf("loads = %d", len(loads))
			}
			l := loads[0]
			if !l.Start.Equal(tt.start) {
				t.Errorf("start = %s, want %s", l.Start, tt.start)
			}
			if !l.End.Equal(tt.end) {
				t.Errorf("end = %s, want %s", l.End, tt.end)
			}
			if math.Abs(l.PowerW-tt.powerW) > 1e-9 {
				t.Errorf("power = %v, want %v", l.PowerW, tt.powerW)
			}
			if l.ProfileID != tt.profile || math.Abs(l.TargetWh-tt.targetWh) > 1e-9 {
				t.Errorf("profile = %q / %v", l.ProfileID, l.TargetWh)
			}
			if l.ScenarioID != "s1" || l.LoadIndex != 0 {
				t.Errorf("scenario/load = %q / %d", l.ScenarioID, l.LoadIndex)
			}
			if tt.duration != 0 && l.End.Sub(l.Start) != tt.duration {
				t.Errorf("duration = %v, want %v", l.End.Sub(l.Start), tt.duration)
			}
		})
	}
}

func TestEngineScenarioLoads(t *testing.T) {
	t0 := utc("2026-06-21T00:00:00Z")
	weather := constantWeather(t0, 24, 0)

	t.Run("fixed block", func(t *testing.T) {
		f := runScenario(t, testPlant(), nil, []ResolvedLoad{
			fixedLoad(0, t0.Add(2*time.Hour), t0.Add(4*time.Hour), 1000),
		}, weather, baseHours(0), 80)
		for i, s := range f.Steps {
			want := 0.0
			if i == 2 || i == 3 {
				want = 1000
			}
			if s.ScenarioLoadW != want {
				t.Fatalf("step %d scenario load = %v, want %v", i, s.ScenarioLoadW, want)
			}
			if s.ProfileLoadW != 0 {
				t.Fatalf("step %d profile load = %v", i, s.ProfileLoadW)
			}
			if s.LoadPowerW != want {
				t.Fatalf("step %d load = %v, want %v", i, s.LoadPowerW, want)
			}
		}
		if math.Abs(f.Steps[3].StateOfChargeEndPct-60) > 1e-9 {
			t.Fatalf("step 3 soc end = %v, want 60", f.Steps[3].StateOfChargeEndPct)
		}
		r := f.Scenarios[0]
		if math.Abs(r.EnergyWh-2000) > 1e-9 || math.Abs(r.DeliveredWh-2000) > 1e-9 {
			t.Fatalf("energy = %v / delivered = %v", r.EnergyWh, r.DeliveredWh)
		}
		if !r.Completed || r.EndTime == nil || !r.EndTime.Equal(t0.Add(4*time.Hour)) {
			t.Fatalf("completed = %v, end = %v", r.Completed, r.EndTime)
		}
	})

	t.Run("partial overlap", func(t *testing.T) {
		f := runScenario(t, testPlant(), nil, []ResolvedLoad{
			fixedLoad(0, t0.Add(30*time.Minute), t0.Add(90*time.Minute), 2000),
		}, weather, baseHours(0), 80)
		if f.Steps[0].ScenarioLoadW != 1000 || f.Steps[1].ScenarioLoadW != 1000 {
			t.Fatalf("scenario load = %v / %v", f.Steps[0].ScenarioLoadW, f.Steps[1].ScenarioLoadW)
		}
	})

	t.Run("fixed takes power first", func(t *testing.T) {
		plant := testPlant()
		plant.Inverter.MaxOutputW = 3000
		a := loadProfile("A", 1, "1000", true)
		f := runScenario(t, plant, []model.LoadProfile{a}, []ResolvedLoad{
			fixedLoad(0, t0, t0.Add(time.Hour), 2500),
		}, weather, baseHours(0), 80)
		if f.Steps[0].Profiles["A"].Reason != model.ReasonBlocked {
			t.Fatalf("step 0 reason = %q", f.Steps[0].Profiles["A"].Reason)
		}
		if f.Steps[1].Profiles["A"].Reason != model.ReasonRunning {
			t.Fatalf("step 1 reason = %q", f.Steps[1].Profiles["A"].Reason)
		}
		blocked := 0
		for _, ev := range f.Events {
			if ev.Type == model.AlertProfileBlocked {
				blocked++
			}
		}
		if blocked != 1 {
			t.Fatalf("profile_blocked events = %d, want 1", blocked)
		}
	})

	t.Run("fixed never blocked", func(t *testing.T) {
		plant := testPlant()
		plant.Battery.MaxDischargeW = 1000
		f := runScenario(t, plant, nil, []ResolvedLoad{
			fixedLoad(0, t0, t0.Add(time.Hour), 3000),
		}, weather, baseHours(0), 80)
		if f.Steps[0].UnmetW != 2000 {
			t.Fatalf("step 0 unmet = %v, want 2000", f.Steps[0].UnmetW)
		}
	})

	t.Run("profile run", func(t *testing.T) {
		ev := loadProfile("EV", 1, "2000", true)
		ev.Name = "EV"
		ev.Enabled = false
		f := runScenario(t, testPlant(), []model.LoadProfile{ev}, []ResolvedLoad{
			profileRun(0, t0, "EV", 5000),
		}, weather, baseHours(0), 80)
		wantPowers := []float64{2000, 2000, 1000}
		for i := 0; i < 3; i++ {
			d := f.Steps[i].Profiles["EV"]
			if d.PowerW != wantPowers[i] || d.Reason != model.ReasonRunning || !d.Running {
				t.Fatalf("step %d = %+v", i, d)
			}
		}
		if d := f.Steps[3].Profiles["EV"]; d.Running || d.Reason != model.ReasonScenarioInactive {
			t.Fatalf("step 3 = %+v", d)
		}
		r := f.Scenarios[0]
		if math.Abs(r.DeliveredWh-5000) > 1e-9 || !r.Completed || r.EndTime == nil || !r.EndTime.Equal(t0.Add(3*time.Hour)) {
			t.Fatalf("result = %+v", r)
		}
	})

	t.Run("run ignores daily max", func(t *testing.T) {
		p := loadProfile("A", 1, "1000", true)
		p.MaxEnergy = &model.EnergyLimit{AmountWh: 2000, Period: model.EnergyPeriodDay}
		f := runScenario(t, testPlant(), []model.LoadProfile{p}, []ResolvedLoad{
			profileRun(0, t0, "A", 5000),
		}, weather, baseHours(0), 80)
		for i := 0; i < 5; i++ {
			if d := f.Steps[i].Profiles["A"]; d.PowerW != 1000 || d.Reason != model.ReasonRunning {
				t.Fatalf("step %d = %+v", i, d)
			}
		}
		r := f.Scenarios[0]
		if r.EndTime == nil || !r.EndTime.Equal(t0.Add(5*time.Hour)) {
			t.Fatalf("end = %v, want %v", r.EndTime, t0.Add(5*time.Hour))
		}
		if d := f.Steps[5].Profiles["A"]; d.Reason != model.ReasonEnergyLimit {
			t.Fatalf("step 5 reason = %q", d.Reason)
		}
	})

	t.Run("run not started", func(t *testing.T) {
		ev := loadProfile("EV", 1, "2000", true)
		ev.Enabled = false
		f := runScenario(t, testPlant(), []model.LoadProfile{ev}, []ResolvedLoad{
			profileRun(0, t0.Add(3*time.Hour), "EV", 5000),
		}, weather, baseHours(0), 80)
		for i := 0; i < 3; i++ {
			if d := f.Steps[i].Profiles["EV"]; d.Reason != model.ReasonScenarioInactive {
				t.Fatalf("step %d reason = %q", i, d.Reason)
			}
		}
		if d := f.Steps[3].Profiles["EV"]; d.Reason != model.ReasonRunning {
			t.Fatalf("step 3 reason = %q", d.Reason)
		}
	})

	t.Run("delivered before t0", func(t *testing.T) {
		ev := loadProfile("EV", 1, "2000", true)
		ev.Enabled = false
		l := profileRun(0, t0.Add(-2*time.Hour), "EV", 5000)
		l.DeliveredWh = 4000
		f := runScenario(t, testPlant(), []model.LoadProfile{ev}, []ResolvedLoad{l}, weather, baseHours(0), 80)
		if d := f.Steps[0].Profiles["EV"]; d.PowerW != 1000 {
			t.Fatalf("step 0 power = %v, want 1000", d.PowerW)
		}
		r := f.Scenarios[0]
		if math.Abs(r.DeliveredWh-5000) > 1e-9 || r.EndTime == nil || !r.EndTime.Equal(t0.Add(time.Hour)) {
			t.Fatalf("result = %+v", r)
		}
	})

	t.Run("not finished", func(t *testing.T) {
		ev := loadProfile("EV", 1, "1000", true)
		ev.Enabled = false
		f := runScenario(t, testPlant(), []model.LoadProfile{ev}, []ResolvedLoad{
			profileRun(0, t0, "EV", 100000),
		}, weather, baseHours(0), 80)
		for i, s := range f.Steps {
			if d := s.Profiles["EV"]; !d.Running {
				t.Fatalf("step %d not running", i)
			}
		}
		r := f.Scenarios[0]
		if r.Completed || r.EndTime != nil || math.Abs(r.DeliveredWh-24000) > 1e-9 {
			t.Fatalf("result = %+v", r)
		}
	})

	t.Run("run follows hours", func(t *testing.T) {
		plant := testPlant()
		plant.Forecast.HorizonHours = 48
		ev := loadProfile("EV", 1, "2000", true)
		ev.Enabled = false
		ev.Hours = []model.TimeWindow{{Start: "10:00", End: "12:00"}}
		f := runScenario(t, plant, []model.LoadProfile{ev}, []ResolvedLoad{
			profileRun(0, t0, "EV", 5000),
		}, constantWeather(t0, 48, 0), baseHours(0), 80)
		if d := f.Steps[0].Profiles["EV"]; d.Reason != model.ReasonOutsideHours {
			t.Fatalf("step 0 reason = %q", d.Reason)
		}
		if f.Steps[10].Profiles["EV"].PowerW != 2000 || f.Steps[11].Profiles["EV"].PowerW != 2000 {
			t.Fatalf("steps 10/11 = %+v / %+v", f.Steps[10].Profiles["EV"], f.Steps[11].Profiles["EV"])
		}
		if f.Steps[34].Profiles["EV"].PowerW != 1000 {
			t.Fatalf("step 34 power = %v", f.Steps[34].Profiles["EV"].PowerW)
		}
		if d := f.Steps[35].Profiles["EV"]; d.Reason != model.ReasonScenarioInactive {
			t.Fatalf("step 35 reason = %q", d.Reason)
		}
		r := f.Scenarios[0]
		if r.EndTime == nil || !r.EndTime.Equal(utc("2026-06-22T11:00:00Z")) {
			t.Fatalf("end = %v", r.EndTime)
		}
	})

	t.Run("no scenarios", func(t *testing.T) {
		f := run(t, testPlant(), nil, weather, baseHours(0), 80, nil, nil)
		if f.Scenarios == nil || len(f.Scenarios) != 0 {
			t.Fatalf("scenarios = %#v", f.Scenarios)
		}
	})
}

func TestCompare(t *testing.T) {
	t0 := utc("2026-06-21T00:00:00Z")

	baseline := model.Forecast{
		StartSOCPct: 90,
		Steps: []model.ForecastStep{
			{Time: t0, StepHours: 1, StateOfChargeEndPct: 80, Profiles: map[string]model.ProfileStep{
				"A": {Running: true, PowerW: 2000}, "B": {Running: true, PowerW: 500},
			}},
			{Time: t0.Add(time.Hour), StepHours: 1, StateOfChargeEndPct: 70, Profiles: map[string]model.ProfileStep{
				"A": {Running: true, PowerW: 2000},
			}},
			{Time: t0.Add(2 * time.Hour), StepHours: 1, StateOfChargeEndPct: 60},
		},
		Events: []model.Event{{Type: model.AlertCurtailment, Time: t0, LocalDay: "2026-06-21"}},
	}
	scenario := model.Forecast{
		StartSOCPct: 90,
		Steps: []model.ForecastStep{
			{Time: t0, StepHours: 1, StateOfChargeEndPct: 70, Profiles: map[string]model.ProfileStep{
				"A": {Running: true, PowerW: 1000}, "B": {Running: true, PowerW: 500},
			}},
			{Time: t0.Add(time.Hour), StepHours: 1, StateOfChargeEndPct: 50},
			{Time: t0.Add(2 * time.Hour), StepHours: 1, StateOfChargeEndPct: 10, UnmetW: 500},
		},
		Events: []model.Event{
			{Type: model.AlertCurtailment, Time: t0, LocalDay: "2026-06-21"},
			{Type: model.AlertBatteryEmpty, Time: t0.Add(2 * time.Hour), LocalDay: "2026-06-21"},
		},
	}

	c := Compare(baseline, scenario)
	if c.Baseline.MinSOCPct != 60 || c.Baseline.EndSOCPct != 60 || c.Baseline.BatteryEmptyAt != nil || c.Baseline.UnmetWh != 0 {
		t.Fatalf("baseline = %+v", c.Baseline)
	}
	if c.Baseline.MinSOCTime == nil || !c.Baseline.MinSOCTime.Equal(t0.Add(3*time.Hour)) {
		t.Fatalf("baseline min time = %v", c.Baseline.MinSOCTime)
	}
	if c.Scenario.MinSOCPct != 10 || c.Scenario.EndSOCPct != 10 || c.Scenario.UnmetWh != 500 {
		t.Fatalf("scenario = %+v", c.Scenario)
	}
	if c.Scenario.MinSOCTime == nil || !c.Scenario.MinSOCTime.Equal(t0.Add(3*time.Hour)) {
		t.Fatalf("scenario min time = %v", c.Scenario.MinSOCTime)
	}
	if c.Scenario.BatteryEmptyAt == nil || !c.Scenario.BatteryEmptyAt.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("scenario empty at = %v", c.Scenario.BatteryEmptyAt)
	}
	if len(c.NewEvents) != 1 || c.NewEvents[0].Type != model.AlertBatteryEmpty {
		t.Fatalf("new events = %+v", c.NewEvents)
	}
	if len(c.ProfileEnergy) != 1 {
		t.Fatalf("profile energy = %+v", c.ProfileEnergy)
	}
	pe := c.ProfileEnergy[0]
	if pe.ProfileID != "A" || pe.BaselineWh != 4000 || pe.ScenarioWh != 1000 {
		t.Fatalf("profile energy = %+v", pe)
	}
}

func TestCompareEmpty(t *testing.T) {
	c := Compare(model.Forecast{StartSOCPct: 50}, model.Forecast{StartSOCPct: 50})
	if c.Baseline.MinSOCPct != 50 || c.Baseline.EndSOCPct != 50 || c.Baseline.MinSOCTime != nil {
		t.Fatalf("baseline = %+v", c.Baseline)
	}
	if c.NewEvents == nil || len(c.NewEvents) != 0 {
		t.Fatalf("new events = %#v", c.NewEvents)
	}
	if c.ProfileEnergy == nil || len(c.ProfileEnergy) != 0 {
		t.Fatalf("profile energy = %#v", c.ProfileEnergy)
	}
}
