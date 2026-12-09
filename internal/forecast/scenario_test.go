package forecast

import (
	"math"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/solar"
)

func timePtr(t time.Time) *time.Time { return &t }

func scenarioProfile(id string, priority int, expr string, s model.ScenarioSettings) model.LoadProfile {
	p := loadProfile(id, priority, expr, true)
	p.Scenario = &s
	return p
}

func runScenarioProfiles(t *testing.T, plant model.PowerPlant, profiles []model.LoadProfile, weather []model.WeatherSnapshot, delivered map[string]float64) model.Forecast {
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
		Plant:               plant,
		Profiles:            sorted,
		Powers:              powers,
		Builtins:            map[string]BuiltinProfile{},
		ScenarioDeliveredWh: delivered,
		Start:               utc("2026-06-21T00:00:00Z"),
		StartSOC:            80,
		Weather:             weather,
		BaseLoad:            baseHours(0),
		InitialProfiles:     map[string]ProfileInit{},
		InitialSnow:         map[string]solar.SnowState{},
		Calibration:         1,
		GeneratedAt:         utc("2026-06-21T00:00:00Z"),
	})
}

func TestScenarioProfiles(t *testing.T) {
	t0 := utc("2026-06-21T00:00:00Z")
	energy := func(v float64) *float64 { return &v }

	makePlant := func(hours int) model.PowerPlant {
		p := testPlant()
		p.Forecast.HorizonHours = hours
		return p
	}

	tests := []struct {
		name  string
		setup func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64)
		check func(*testing.T, model.Forecast)
	}{
		{
			name: "energy target",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "2000", model.ScenarioSettings{StartAt: t0, EnergyWh: energy(5000)}),
				}, constantWeather(t0, 24, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				want := []float64{2000, 2000, 1000}
				for i, w := range want {
					d := f.Steps[i].Profiles["S"]
					if d.PowerW != w || !d.Running {
						t.Fatalf("step %d = %+v, want %v", i, d, w)
					}
				}
				if d := f.Steps[3].Profiles["S"]; d.Running || d.Reason != model.ReasonScenarioFinished {
					t.Fatalf("step 3 = %+v", d)
				}
				st := f.Scenarios[0]
				if math.Abs(st.DeliveredWh-5000) > 1e-9 || !st.Finished || st.FinishedAt == nil || !st.FinishedAt.Equal(t0.Add(3*time.Hour)) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "window",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "2000", model.ScenarioSettings{
						StartAt: t0.Add(3 * time.Hour), EndAt: timePtr(t0.Add(5 * time.Hour)),
					}),
				}, constantWeather(t0, 24, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				for i := 0; i < 3; i++ {
					if d := f.Steps[i].Profiles["S"]; d.Reason != model.ReasonScenarioNotStarted || d.Running {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				for i := 3; i < 5; i++ {
					if d := f.Steps[i].Profiles["S"]; d.PowerW != 2000 || !d.Running {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				if d := f.Steps[5].Profiles["S"]; d.Reason != model.ReasonScenarioFinished {
					t.Fatalf("step 5 = %+v", d)
				}
				st := f.Scenarios[0]
				if st.DeliveredWh != 4000 || st.FinishedAt == nil || !st.FinishedAt.Equal(t0.Add(5*time.Hour)) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "partial steps",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "3000", model.ScenarioSettings{
						StartAt: t0.Add(20 * time.Minute), EndAt: timePtr(t0.Add(2*time.Hour + 20*time.Minute)),
					}),
				}, constantWeather(t0, 24, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				want := []float64{2000, 3000, 1000}
				for i, w := range want {
					if d := f.Steps[i].Profiles["S"]; d.PowerW != w || !d.Running {
						t.Fatalf("step %d = %+v, want %v", i, d, w)
					}
				}
				if d := f.Steps[3].Profiles["S"]; d.Reason != model.ReasonScenarioFinished {
					t.Fatalf("step 3 = %+v", d)
				}
				st := f.Scenarios[0]
				end := t0.Add(2*time.Hour + 20*time.Minute)
				if math.Abs(st.DeliveredWh-6000) > 1e-9 || st.FinishedAt == nil || !st.FinishedAt.Equal(end) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "daily limit still applies",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				p := loadProfile("S", 1, "1000", true)
				p.MaxEnergy = &model.EnergyLimit{AmountWh: 2000, Period: model.EnergyPeriodDay}
				p.Scenario = &model.ScenarioSettings{StartAt: t0, EnergyWh: energy(5000)}
				return makePlant(72), []model.LoadProfile{p}, constantWeather(t0, 72, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				for _, i := range []int{0, 1, 24, 25, 48} {
					if d := f.Steps[i].Profiles["S"]; d.PowerW != 1000 || d.Reason != model.ReasonRunning {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				for i := 2; i <= 23; i++ {
					if d := f.Steps[i].Profiles["S"]; d.Reason != model.ReasonEnergyLimit {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				if d := f.Steps[49].Profiles["S"]; d.Reason != model.ReasonScenarioFinished {
					t.Fatalf("step 49 = %+v", d)
				}
				st := f.Scenarios[0]
				if st.FinishedAt == nil || !st.FinishedAt.Equal(t0.Add(49*time.Hour)) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "progress before t0",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "2000", model.ScenarioSettings{
						StartAt: t0.Add(-2 * time.Hour), EnergyWh: energy(5000),
					}),
				}, constantWeather(t0, 24, 0), map[string]float64{"S": 4000}
			},
			check: func(t *testing.T, f model.Forecast) {
				if d := f.Steps[0].Profiles["S"]; d.PowerW != 1000 {
					t.Fatalf("step 0 = %+v", d)
				}
				st := f.Scenarios[0]
				if math.Abs(st.DeliveredWh-5000) > 1e-9 || st.FinishedAt == nil || !st.FinishedAt.Equal(t0.Add(time.Hour)) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "already finished",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "2000", model.ScenarioSettings{
						StartAt: t0.Add(-2 * time.Hour), EnergyWh: energy(5000),
					}),
				}, constantWeather(t0, 24, 0), map[string]float64{"S": 5000}
			},
			check: func(t *testing.T, f model.Forecast) {
				if d := f.Steps[0].Profiles["S"]; d.Reason != model.ReasonScenarioFinished || d.Running {
					t.Fatalf("step 0 = %+v", d)
				}
				st := f.Scenarios[0]
				if !st.Finished || st.FinishedAt != nil {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "not within forecast",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				return makePlant(24), []model.LoadProfile{
					scenarioProfile("S", 1, "1000", model.ScenarioSettings{StartAt: t0, EnergyWh: energy(100000)}),
				}, constantWeather(t0, 24, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				for i, s := range f.Steps {
					if d := s.Profiles["S"]; !d.Running {
						t.Fatalf("step %d not running", i)
					}
				}
				st := f.Scenarios[0]
				if st.Finished || st.FinishedAt != nil || math.Abs(st.DeliveredWh-24000) > 1e-9 {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "hot tub",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				p := loadProfile("S", 1, "data.hour >= 17 ? 800 : 3000", false)
				p.Hours = []model.TimeWindow{{Start: "17:00", End: "23:00"}, {Start: "09:00", End: "10:30"}}
				p.Scenario = &model.ScenarioSettings{
					StartAt: utc("2026-06-21T17:00:00Z"),
					EndAt:   timePtr(utc("2026-06-22T10:30:00Z")),
				}
				return makePlant(48), []model.LoadProfile{p}, constantWeather(t0, 48, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				for i := 9; i <= 10; i++ {
					if d := f.Steps[i].Profiles["S"]; d.Reason != model.ReasonScenarioNotStarted {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				for i := 17; i <= 22; i++ {
					if d := f.Steps[i].Profiles["S"]; d.PowerW != 800 {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				for i := 23; i <= 32; i++ {
					if d := f.Steps[i].Profiles["S"]; d.Reason != model.ReasonOutsideHours {
						t.Fatalf("step %d = %+v", i, d)
					}
				}
				if d := f.Steps[33].Profiles["S"]; d.PowerW != 3000 {
					t.Fatalf("step 33 = %+v", d)
				}
				if d := f.Steps[34].Profiles["S"]; d.PowerW != 1500 {
					t.Fatalf("step 34 = %+v", d)
				}
				if d := f.Steps[35].Profiles["S"]; d.Reason != model.ReasonScenarioFinished {
					t.Fatalf("step 35 = %+v", d)
				}
				st := f.Scenarios[0]
				if math.Abs(st.DeliveredWh-9300) > 1e-9 || st.FinishedAt == nil ||
					!st.FinishedAt.Equal(utc("2026-06-22T10:30:00Z")) {
					t.Fatalf("status = %+v", st)
				}
			},
		},
		{
			name: "normal rules apply",
			setup: func() (model.PowerPlant, []model.LoadProfile, []model.WeatherSnapshot, map[string]float64) {
				p := makePlant(24)
				p.Inverter.MaxOutputW = 3000
				a := loadProfile("A", 2, "1000", true)
				s := scenarioProfile("S", 1, "2500", model.ScenarioSettings{StartAt: t0, EnergyWh: energy(5000)})
				return p, []model.LoadProfile{a, s}, constantWeather(t0, 24, 0), nil
			},
			check: func(t *testing.T, f model.Forecast) {
				if d := f.Steps[0].Profiles["A"]; d.Reason != model.ReasonRunning {
					t.Fatalf("A step 0 = %+v", d)
				}
				if d := f.Steps[0].Profiles["S"]; d.Reason != model.ReasonBlocked {
					t.Fatalf("S step 0 = %+v", d)
				}
				blocked := 0
				for _, ev := range f.Events {
					if ev.Type == model.AlertProfileBlocked && ev.ProfileID == "S" {
						blocked++
					}
				}
				if blocked != 1 {
					t.Fatalf("profile_blocked events for S = %d", blocked)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plant, profiles, weather, delivered := tt.setup()
			f := runScenarioProfiles(t, plant, profiles, weather, delivered)
			tt.check(t, f)
		})
	}

	t.Run("no scenarios", func(t *testing.T) {
		p := loadProfile("A", 1, "1000", true)
		f := run(t, testPlant(), []model.LoadProfile{p}, constantWeather(t0, 24, 0), baseHours(0), 80, nil, nil)
		if f.Scenarios == nil || len(f.Scenarios) != 0 {
			t.Fatalf("scenarios = %#v", f.Scenarios)
		}
	})
}
