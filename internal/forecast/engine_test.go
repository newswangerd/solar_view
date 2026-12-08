package forecast

import (
	"math"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/solar"
)

func utc(iso string) time.Time {
	v, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		panic(err)
	}
	return v
}

func ptr(v float64) *float64 { return &v }

// testPlant builds a plant whose PV equals the POA irradiance supplied by the
// weather (capacity 1000 W, no losses, cell temperature forced to 25 °C).
func testPlant() model.PowerPlant {
	return model.PowerPlant{
		ID:        "plant-1",
		Name:      "Test",
		Latitude:  0,
		Longitude: 0,
		TimeZone:  "UTC",
		Arrays: []model.Array{{
			ID: "a1", Name: "Array", CapacityW: 1000, AzimuthDeg: 180, TiltDeg: 0,
			TemperatureCoefficientPctPC: -0.4,
		}},
		Battery: model.Battery{
			CapacityWh: 10000, ReservePct: 10, MaxChargeW: 5000, MaxDischargeW: 5000,
			RoundTripEfficiencyPct: 100,
		},
		Inverter:        model.Inverter{MaxOutputW: 100000, IdleW: 0},
		SystemLossesPct: 0,
		Forecast:        model.ForecastSettings{HorizonHours: 24, StepMinutes: 60, StaleAfterMinutes: 15},
	}
}

func hourlyWeather(from time.Time, hours int, poa []float64, temps []float64) []model.WeatherSnapshot {
	out := make([]model.WeatherSnapshot, 0, hours)
	for i := 0; i < hours; i++ {
		p := 0.0
		if i < len(poa) {
			p = poa[i]
		}
		temp := 25 - p/25
		if i < len(temps) {
			temp = temps[i]
		}
		out = append(out, model.WeatherSnapshot{
			PowerPlantID: "plant-1",
			Kind:         model.WeatherKindForecast,
			IssuedAt:     from.Add(-time.Hour),
			PeriodStart:  from.Add(time.Duration(i) * time.Hour),
			PeriodEnd:    from.Add(time.Duration(i+1) * time.Hour),
			Values: model.WeatherValues{
				GHI:           p,
				Temperature:   temp,
				WindSpeed:     0,
				SnowDepth:     0,
				POAIrradiance: map[string]float64{"a1": p},
			},
		})
	}
	return out
}

func constantWeather(from time.Time, hours int, pv float64) []model.WeatherSnapshot {
	vals := make([]float64, hours)
	for i := range vals {
		vals[i] = pv
	}
	return hourlyWeather(from, hours, vals, nil)
}

func baseHours(v float64) [24]float64 {
	var out [24]float64
	for i := range out {
		out[i] = v
	}
	return out
}

func loadProfile(id string, priority int, expr string, flexible bool) model.LoadProfile {
	return model.LoadProfile{
		ID: id, PowerPlantID: "plant-1", Name: id, Enabled: true,
		PowerExpression: expr, Flexible: flexible, Priority: priority,
		Config: map[string]any{},
	}
}

func run(t *testing.T, plant model.PowerPlant, profiles []model.LoadProfile, weather []model.WeatherSnapshot, base [24]float64, soc float64, initial map[string]ProfileInit, builtins map[string]BuiltinProfile) model.Forecast {
	t.Helper()
	// Sort profiles by priority descending, as the runner does.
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
		Builtins:        builtins,
		Start:           utc("2026-06-21T00:00:00Z"),
		StartSOC:        soc,
		Weather:         weather,
		BaseLoad:        base,
		InitialProfiles: initial,
		InitialSnow:     map[string]solar.SnowState{},
		Calibration:     1,
		GeneratedAt:     utc("2026-06-21T00:00:00Z"),
	})
}

func TestCharge(t *testing.T) {
	plant := testPlant()
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 2000), baseHours(500), 50, nil, nil)
	if len(f.Steps) != 24 {
		t.Fatalf("steps = %d, want 24", len(f.Steps))
	}
	if math.Abs(f.Steps[0].StateOfChargeEndPct-65) > 1e-9 {
		t.Fatalf("step0 soc end = %v, want 65", f.Steps[0].StateOfChargeEndPct)
	}
	if f.Steps[len(f.Steps)-1].StateOfChargeEndPct != 100 {
		t.Fatalf("final soc = %v, want 100", f.Steps[len(f.Steps)-1].StateOfChargeEndPct)
	}
	if f.Steps[0].CurtailedW != 0 {
		t.Fatalf("step0 curtailed = %v, want 0", f.Steps[0].CurtailedW)
	}
	if f.Steps[len(f.Steps)-1].CurtailedW != 1500 {
		t.Fatalf("final curtailed = %v, want 1500", f.Steps[len(f.Steps)-1].CurtailedW)
	}
}

func TestChargeEfficiency(t *testing.T) {
	plant := testPlant()
	plant.Battery.RoundTripEfficiencyPct = 90
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 2000), baseHours(500), 50, nil, nil)
	if math.Abs(f.Steps[0].StateOfChargeEndPct-63.5) > 1e-9 {
		t.Fatalf("step0 soc end = %v, want 63.5", f.Steps[0].StateOfChargeEndPct)
	}
}

func TestDischargeToEmpty(t *testing.T) {
	plant := testPlant()
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 0), baseHours(1000), 30, nil, nil)
	if math.Abs(f.Steps[0].StateOfChargeEndPct-20) > 1e-9 {
		t.Fatalf("step0 soc end = %v, want 20", f.Steps[0].StateOfChargeEndPct)
	}
	if math.Abs(f.Steps[1].StateOfChargeEndPct-10) > 1e-9 {
		t.Fatalf("step1 soc end = %v, want 10", f.Steps[1].StateOfChargeEndPct)
	}
	emptyEvents := 0
	for _, ev := range f.Events {
		if ev.Type == model.AlertBatteryEmpty {
			emptyEvents++
		}
	}
	if emptyEvents != 1 {
		t.Fatalf("battery_empty events = %d, want 1", emptyEvents)
	}
	if math.Abs(f.Steps[2].UnmetW-1000) > 1e-9 {
		t.Fatalf("step2 unmet = %v, want 1000", f.Steps[2].UnmetW)
	}
}

func TestMaxDischarge(t *testing.T) {
	plant := testPlant()
	plant.Battery.MaxDischargeW = 3000
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 2, 0), baseHours(4000), 100, nil, nil)
	if math.Abs(f.Steps[0].UnmetW-1000) > 1e-9 {
		t.Fatalf("unmet = %v, want 1000", f.Steps[0].UnmetW)
	}
}

func TestPriorityWins(t *testing.T) {
	plant := testPlant()
	plant.Inverter.MaxOutputW = 3000
	plant.Battery.MaxDischargeW = 0
	a := loadProfile("A", 2, "2000", true)
	b := loadProfile("B", 1, "2000", true)
	f := run(t, plant, []model.LoadProfile{a, b}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 3000), baseHours(0), 50, nil, nil)
	if !f.Steps[0].Profiles["A"].Running || f.Steps[0].Profiles["A"].Reason != model.ReasonRunning {
		t.Fatalf("A decision = %+v", f.Steps[0].Profiles["A"])
	}
	if f.Steps[0].Profiles["B"].Reason != model.ReasonBlocked {
		t.Fatalf("B decision = %+v", f.Steps[0].Profiles["B"])
	}
	count := 0
	for _, ev := range f.Events {
		if ev.Type == model.AlertProfileBlocked && ev.ProfileID == "B" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("profile_blocked events for B = %d, want 1", count)
	}
}

func TestNonFlexibleKept(t *testing.T) {
	plant := testPlant()
	plant.Inverter.MaxOutputW = 3000
	a := loadProfile("A", 2, "2000", true)
	b := loadProfile("B", 1, "2000", false)
	f := run(t, plant, []model.LoadProfile{a, b}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 3000), baseHours(0), 50,
		map[string]ProfileInit{"B": {Running: true}}, nil)
	if f.Steps[0].Profiles["B"].Reason != model.ReasonKeptRunning {
		t.Fatalf("B = %+v, want kept_running", f.Steps[0].Profiles["B"])
	}
	if f.Steps[0].Profiles["A"].Reason != model.ReasonBlocked {
		t.Fatalf("A = %+v, want blocked", f.Steps[0].Profiles["A"])
	}
}

func TestFlexiblePreempted(t *testing.T) {
	plant := testPlant()
	plant.Inverter.MaxOutputW = 3000
	a := loadProfile("A", 2, "2000", true)
	b := loadProfile("B", 1, "2000", true)
	f := run(t, plant, []model.LoadProfile{a, b}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 3000), baseHours(0), 50,
		map[string]ProfileInit{"B": {Running: true}}, nil)
	if f.Steps[0].Profiles["A"].Reason != model.ReasonRunning {
		t.Fatalf("A = %+v, want running", f.Steps[0].Profiles["A"])
	}
	if f.Steps[0].Profiles["B"].Reason != model.ReasonBlocked {
		t.Fatalf("B = %+v, want blocked", f.Steps[0].Profiles["B"])
	}
}

func TestMinSOC(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "1000", true)
	p.MinStateOfChargePct = 60
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 0), baseHours(0), 50, nil, nil)
	if f.Steps[0].Profiles["A"].Reason != model.ReasonBelowMinSOC {
		t.Fatalf("reason = %q, want below_min_soc", f.Steps[0].Profiles["A"].Reason)
	}
	count := 0
	for _, ev := range f.Events {
		if ev.Type == model.AlertSOCBelowMinimum {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("soc_below_minimum events = %d, want 1", count)
	}
}

func TestEnergyLimit(t *testing.T) {
	plant := testPlant()
	plant.Forecast.HorizonHours = 26
	p := loadProfile("A", 1, "1000", true)
	p.MaxEnergy = &model.EnergyLimit{AmountWh: 2000, Period: model.EnergyPeriodDay}
	weather := constantWeather(utc("2026-06-21T00:00:00Z"), 26, 2000)
	f := run(t, plant, []model.LoadProfile{p}, weather, baseHours(0), 100, nil, nil)
	if !f.Steps[0].Profiles["A"].Running || !f.Steps[1].Profiles["A"].Running {
		t.Fatalf("steps 0-1 should run: %+v %+v", f.Steps[0].Profiles["A"], f.Steps[1].Profiles["A"])
	}
	if f.Steps[2].Profiles["A"].Reason != model.ReasonEnergyLimit {
		t.Fatalf("step2 reason = %q, want energy_limit", f.Steps[2].Profiles["A"].Reason)
	}
	// At local midnight the counter resets.
	if !f.Steps[24].Profiles["A"].Running {
		t.Fatalf("step24 reason = %q, want running", f.Steps[24].Profiles["A"].Reason)
	}
}

func TestEnergyClip(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "1000", true)
	p.MaxEnergy = &model.EnergyLimit{AmountWh: 1500, Period: model.EnergyPeriodDay}
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 2000), baseHours(0), 100, nil, nil)
	if f.Steps[0].Profiles["A"].PowerW != 1000 {
		t.Fatalf("step0 power = %v, want 1000", f.Steps[0].Profiles["A"].PowerW)
	}
	if f.Steps[1].Profiles["A"].PowerW != 500 {
		t.Fatalf("step1 power = %v, want 500", f.Steps[1].Profiles["A"].PowerW)
	}
	if f.Steps[2].Profiles["A"].Reason != model.ReasonEnergyLimit {
		t.Fatalf("step2 reason = %q", f.Steps[2].Profiles["A"].Reason)
	}
}

func TestHoursWindow(t *testing.T) {
	plant := testPlant()
	plant.TimeZone = "America/Denver"
	p := loadProfile("A", 1, "1000", true)
	p.Hours = []model.TimeWindow{{Start: "10:00", End: "12:00"}}
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T08:00:00Z"), 24, 2000), baseHours(0), 100, nil, nil)
	loc := plant.Location()
	for i, step := range f.Steps {
		hour := step.Time.In(loc).Hour()
		got := step.Profiles["A"].Running
		want := hour == 10 || hour == 11
		if got != want {
			t.Fatalf("step %d (local hour %d) running = %v, want %v (reason %s)", i, hour, got, want, step.Profiles["A"].Reason)
		}
	}
}

func TestWeatherDrivenPower(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, `data.weather.temperature >= cfg.off_above_c ? 0
	  : data.weather.temperature >= 10 ? duty(cfg.heater_power_w, 30)
	  : duty(cfg.cold_power_w, 60)`, true)
	p.Config = map[string]any{"off_above_c": 15.0, "heater_power_w": 2000.0, "cold_power_w": 3000.0}
	temps := make([]float64, 24)
	for i := range temps {
		switch {
		case i < 2:
			temps[i] = 20
		case i < 4:
			temps[i] = 10
		default:
			temps[i] = 0
		}
	}
	f := run(t, plant, []model.LoadProfile{p}, hourlyWeather(utc("2026-06-21T00:00:00Z"), 24, make([]float64, 24), temps), baseHours(0), 100, nil, nil)
	for i := 0; i < 2; i++ {
		if f.Steps[i].Profiles["A"].Reason != model.ReasonNoDemand || f.Steps[i].Profiles["A"].PowerW != 0 {
			t.Fatalf("step %d = %+v, want no_demand 0", i, f.Steps[i].Profiles["A"])
		}
	}
	for i := 2; i < 4; i++ {
		if f.Steps[i].Profiles["A"].PowerW != 1000 {
			t.Fatalf("step %d power = %v, want 1000", i, f.Steps[i].Profiles["A"].PowerW)
		}
	}
	for i := 4; i < 8; i++ {
		if f.Steps[i].Profiles["A"].PowerW != 3000 {
			t.Fatalf("step %d power = %v, want 3000", i, f.Steps[i].Profiles["A"].PowerW)
		}
	}
	if f.Steps[4].ProfileLoadW != 3000 {
		t.Fatalf("profile load = %v, want 3000", f.Steps[4].ProfileLoadW)
	}
}

func TestNoDemandBeatsSOC(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "0", true)
	p.MinStateOfChargePct = 60
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 0), baseHours(0), 50, nil, nil)
	if f.Steps[0].Profiles["A"].Reason != model.ReasonNoDemand {
		t.Fatalf("reason = %q, want no_demand", f.Steps[0].Profiles["A"].Reason)
	}
	for _, ev := range f.Events {
		if ev.Type == model.AlertSOCBelowMinimum {
			t.Fatal("unexpected soc_below_minimum event")
		}
	}
}

func TestSurplusFollowing(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "data.surplus_power > 1000 ? min(data.surplus_power, cfg.charger_power_w) : 0", true)
	p.Config = map[string]any{"charger_power_w": 3500.0}
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 2500), baseHours(500), 100, nil, nil)
	if f.Steps[0].Profiles["A"].PowerW != 2000 {
		t.Fatalf("power = %v, want 2000", f.Steps[0].Profiles["A"].PowerW)
	}
}

func TestNonFlexibleFinishes(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "0", false)
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 1000), baseHours(0), 100,
		map[string]ProfileInit{"A": {Running: true}}, nil)
	if f.Steps[0].Profiles["A"].Reason != model.ReasonNoDemand || f.Steps[0].Profiles["A"].Running {
		t.Fatalf("step0 = %+v, want no_demand not running", f.Steps[0].Profiles["A"])
	}
	if f.Steps[1].Profiles["A"].Running {
		t.Fatalf("step1 should not be running")
	}
}

func TestExpressionError(t *testing.T) {
	plant := testPlant()
	p := loadProfile("A", 1, "cfg.missing_key", true)
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 1000), baseHours(0), 100, nil, nil)
	if f.Steps[0].Profiles["A"].Reason != model.ReasonExpressionErr || f.Steps[0].Profiles["A"].PowerW != 0 {
		t.Fatalf("step0 = %+v, want expression_error 0", f.Steps[0].Profiles["A"])
	}
	if len(f.Steps) != 24 {
		t.Fatalf("steps = %d, want 24 (forecast must continue)", len(f.Steps))
	}
}

func TestWeatherMissing(t *testing.T) {
	plant := testPlant()
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 5, 1000), baseHours(0), 100, nil, nil)
	if len(f.Steps) != 5 {
		t.Fatalf("steps = %d, want 5", len(f.Steps))
	}
	if f.TruncatedReason != "weather_missing" {
		t.Fatalf("truncated reason = %q", f.TruncatedReason)
	}
}

func TestDST(t *testing.T) {
	plant := testPlant()
	plant.TimeZone = "America/Denver"
	from := utc("2026-11-01T06:00:00Z")
	f := run(t, plant, nil, constantWeather(from, 24, 1000), baseHours(0), 100, nil, nil)
	// Adjust start to the requested t0 (run() hardcodes June).
	_ = f
	// Re-run with the right start using the input directly.
	weather := constantWeather(from, 24, 1000)
	f = Run(Input{
		Plant: plant, Profiles: nil, Powers: map[string]*profile.PowerExpr{},
		Builtins: map[string]BuiltinProfile{}, Start: from, StartSOC: 100,
		Weather: weather, BaseLoad: baseHours(0), InitialProfiles: map[string]ProfileInit{},
		InitialSnow: map[string]solar.SnowState{}, Calibration: 1, GeneratedAt: from,
	})
	loc := plant.Location()
	want := []int{0, 1, 1, 2, 3}
	for i, hour := range want {
		if got := f.Steps[i].Time.In(loc).Hour(); got != hour {
			t.Fatalf("step %d local hour = %d, want %d", i, got, hour)
		}
	}
}

func TestCurtailmentEvent(t *testing.T) {
	plant := testPlant()
	plant.Battery.MaxChargeW = 5000
	f := run(t, plant, nil, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 5000), baseHours(0), 100, nil, nil)
	count := 0
	for _, ev := range f.Events {
		if ev.Type == model.AlertCurtailment {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("curtailment events = %d, want 1", count)
	}
}

func TestBuiltinBaseLoad(t *testing.T) {
	plant := testPlant()
	p := loadProfile("B", 1, "", true)
	p.Builtin = "constant-base-load"
	p.Config = map[string]any{"power_w": 200.0}
	inst, _, err := builtin.Instantiate("constant-base-load", p.Config)
	if err != nil {
		t.Fatal(err)
	}
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 1000), baseHours(500), 100,
		nil, map[string]BuiltinProfile{"B": {Instance: inst, Kind: builtin.KindBaseLoad, Mandatory: true}})
	for _, step := range f.Steps {
		if step.BaseLoadW != 200 {
			t.Fatalf("base load = %v, want 200", step.BaseLoadW)
		}
		d := step.Profiles["B"]
		if !d.Running || d.PowerW != 200 || d.Reason != model.ReasonMandatory {
			t.Fatalf("builtin decision = %+v", d)
		}
		if step.ProfileLoadW != 0 {
			t.Fatalf("profile load = %v, want 0", step.ProfileLoadW)
		}
	}
}

type fixedMandatoryLoad struct{ power float64 }

func (f fixedMandatoryLoad) PowerW(profile.Env) float64 { return f.power }

func TestMandatoryLoadNeverBlocked(t *testing.T) {
	plant := testPlant()
	plant.Inverter.MaxOutputW = 3000
	plant.Battery.MaxDischargeW = 0
	p := loadProfile("M", 1, "", true)
	p.Builtin = "test-mandatory"
	f := run(t, plant, []model.LoadProfile{p}, constantWeather(utc("2026-06-21T00:00:00Z"), 24, 0), baseHours(0), 100,
		nil, map[string]BuiltinProfile{"M": {
			Instance: fixedMandatoryLoad{power: 4000}, Kind: builtin.KindLoad, Mandatory: true,
		}})
	d := f.Steps[0].Profiles["M"]
	if d.Reason != model.ReasonMandatory || !d.Running || d.PowerW != 4000 {
		t.Fatalf("decision = %+v", d)
	}
	if f.Steps[0].UnmetW <= 0 {
		t.Fatalf("unmet = %v, want > 0", f.Steps[0].UnmetW)
	}
	for _, ev := range f.Events {
		if ev.Type == model.AlertProfileBlocked && ev.ProfileID == "M" {
			t.Fatal("mandatory load must never be blocked")
		}
	}
}
