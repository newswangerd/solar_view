package model

import (
	"testing"
	"time"
)

func validPlant() PowerPlant {
	return PowerPlant{
		Name: "Cabin", Latitude: 39.74, Longitude: -105.18, TimeZone: "America/Denver",
		Arrays:          []Array{{ID: "a", Name: "Roof", CapacityW: 1000, TiltDeg: 30, AzimuthDeg: 0, TemperatureCoefficientPctPC: -0.4}},
		Battery:         Battery{CapacityWh: 10000, ReservePct: 10, MaxChargeW: 3000, MaxDischargeW: 3000, RoundTripEfficiencyPct: 90},
		Inverter:        Inverter{MaxOutputW: 5000, IdleW: 40},
		SystemLossesPct: 14, DefaultBaseLoadW: 300,
		Forecast: ForecastSettings{HorizonHours: 168, StepMinutes: 60, StaleAfterMinutes: 15},
		Polling:  PollingSettings{InverterSeconds: 60, WeatherSeconds: 3600},
	}
}

func TestApplyDefaults(t *testing.T) {
	p := PowerPlant{Name: "  Cabin  "}
	p.ApplyDefaults()
	if p.Name != "Cabin" {
		t.Fatalf("name = %q", p.Name)
	}
	if p.TimeZone != "UTC" {
		t.Fatalf("tz = %q", p.TimeZone)
	}
	if p.Forecast.HorizonHours != 168 || p.Forecast.StepMinutes != 60 || p.Forecast.StaleAfterMinutes != 15 {
		t.Fatalf("forecast defaults = %+v", p.Forecast)
	}
	if p.Polling.InverterSeconds != 60 || p.Polling.WeatherSeconds != 3600 {
		t.Fatalf("polling defaults = %+v", p.Polling)
	}
	if p.SystemLossesPct != 14 || p.Battery.RoundTripEfficiencyPct != 90 || p.CalibrationFactor != 1 {
		t.Fatalf("numeric defaults = %+v", p)
	}
	if p.BaseLoad.Distribution != BaseLoadDistributionHistory {
		t.Fatalf("base load defaults = %+v", p.BaseLoad)
	}
	if p.Inverters == nil || p.Arrays == nil || p.AlertRules == nil {
		t.Fatal("empty slices should not be nil")
	}

	p = PowerPlant{Arrays: []Array{{Name: "A", CapacityW: 1}, {Name: "B", CapacityW: 1, Horizon: []HorizonPoint{
		{AzimuthDeg: 10, ElevationDeg: 1}, {AzimuthDeg: -10, ElevationDeg: 2},
	}}}}
	p.ApplyDefaults()
	for i, a := range p.Arrays {
		if a.ID == "" || a.TemperatureCoefficientPctPC != -0.4 {
			t.Fatalf("array %d defaults = %+v", i, a)
		}
	}
	if len(p.Arrays[1].Horizon) != 2 || p.Arrays[1].Horizon[0].AzimuthDeg != -10 {
		t.Fatalf("horizon not sorted: %+v", p.Arrays[1].Horizon)
	}
}

func TestPlantValidate(t *testing.T) {
	p := validPlant()
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("valid plant errors = %v", errs)
	}

	p = validPlant()
	p.Name = ""
	p.Latitude = 91
	p.Longitude = -181
	p.TimeZone = "Nope/Zone"
	p.Arrays = append(p.Arrays, Array{
		Name: "", CapacityW: 0, AzimuthDeg: 181, TiltDeg: 91, TemperatureCoefficientPctPC: 1,
		Horizon: []HorizonPoint{{AzimuthDeg: 0, ElevationDeg: -1}, {AzimuthDeg: 0, ElevationDeg: 1}},
	})
	p.Battery = Battery{CapacityWh: 0, ReservePct: 91, MaxChargeW: 0, MaxDischargeW: 0, RoundTripEfficiencyPct: 40}
	p.Inverter = Inverter{MaxOutputW: 0, IdleW: 1001}
	p.SystemLossesPct = 51
	p.DefaultBaseLoadW = -1
	p.BaseLoad = BaseLoadSettings{DailyKWh: -1, Distribution: "sometimes"}
	p.Forecast = ForecastSettings{HorizonHours: 1, StepMinutes: 10, StaleAfterMinutes: 0}
	p.Polling = PollingSettings{InverterSeconds: 1, WeatherSeconds: 1}
	p.AlertRules = []AlertRule{{Types: []string{"nope"}, MinSeverity: "urgent", LeadTimeHours: 1000}}
	errs := p.Validate()
	want := []string{
		"name", "latitude", "longitude", "time_zone",
		"arrays[1].name", "arrays[1].capacity_w", "arrays[1].azimuth_deg",
		"arrays[1].tilt_deg", "arrays[1].temperature_coefficient_pct_per_c",
		"arrays[1].horizon[0].elevation_deg", "arrays[1].horizon[1].azimuth_deg",
		"battery.capacity_wh", "battery.reserve_pct", "battery.max_charge_w",
		"battery.max_discharge_w", "battery.round_trip_efficiency_pct",
		"inverter.max_output_w", "inverter.idle_w", "system_losses_pct",
		"default_base_load_w", "base_load.daily_kwh", "base_load.distribution",
		"forecast.horizon_hours", "forecast.step_minutes",
		"forecast.stale_after_minutes", "polling.inverter_seconds", "polling.weather_seconds",
		"alert_rules[0].types", "alert_rules[0].min_severity", "alert_rules[0].lead_time_hours",
	}
	for _, path := range want {
		if _, ok := errs[path]; !ok {
			t.Errorf("missing validation error for %q (got %v)", path, errs)
		}
	}
}

func TestLoadProfileValidate(t *testing.T) {
	p := LoadProfile{Name: "EV", Hours: []TimeWindow{
		{Start: "10:00", End: "16:00"},
		{Start: "22:00", End: "06:00"},
		{Start: "00:00", End: "24:00"},
	}, MaxEnergy: &EnergyLimit{AmountWh: 1000, Period: "day"}, MinStateOfChargePct: 50}
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("valid profile errors = %v", errs)
	}
	p.Name = ""
	p.Hours = append(p.Hours, TimeWindow{Start: "9:00", End: "10:00"}, TimeWindow{Start: "11:00", End: "11:00"})
	p.MaxEnergy = &EnergyLimit{AmountWh: 0, Period: "week"}
	p.MinStateOfChargePct = 101
	errs := p.Validate()
	for _, path := range []string{"name", "hours[3].start", "hours[4]", "max_energy.amount_wh", "max_energy.period", "min_state_of_charge_pct"} {
		if _, ok := errs[path]; !ok {
			t.Errorf("missing validation error for %q (got %v)", path, errs)
		}
	}
}

func scenarioEnergy(v float64) *float64 { return &v }

func TestLoadProfileScenarioValidate(t *testing.T) {
	start := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	base := func() LoadProfile {
		return LoadProfile{Name: "Hot tub", Scenario: &ScenarioSettings{StartAt: start, EndAt: &end}}
	}
	p := base()
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("valid scenario errors = %v", errs)
	}
	p = LoadProfile{Name: "EV", Scenario: &ScenarioSettings{StartAt: start, EnergyWh: scenarioEnergy(50000)}}
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("valid energy-only scenario errors = %v", errs)
	}
	p = LoadProfile{Name: "Regular"}
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatalf("scenario nil errors = %v", errs)
	}

	tests := []struct {
		name   string
		change func(*LoadProfile)
		want   []string
	}{
		{"zero start", func(p *LoadProfile) { p.Scenario.StartAt = time.Time{} }, []string{"scenario.start_at"}},
		{"no end or energy", func(p *LoadProfile) { p.Scenario.EndAt = nil }, []string{"scenario"}},
		{"end equals start", func(p *LoadProfile) { p.Scenario.EndAt = &start }, []string{"scenario.end_at"}},
		{"end before start", func(p *LoadProfile) {
			v := start.Add(-time.Hour)
			p.Scenario.EndAt = &v
		}, []string{"scenario.end_at"}},
		{"zero energy", func(p *LoadProfile) { p.Scenario.EnergyWh = scenarioEnergy(0) }, []string{"scenario.energy_wh"}},
		{"too much energy", func(p *LoadProfile) { p.Scenario.EnergyWh = scenarioEnergy(10000001) }, []string{"scenario.energy_wh"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := base()
			tt.change(&p)
			errs := p.Validate()
			if len(errs) != len(tt.want) {
				t.Fatalf("errors = %v, want keys %v", errs, tt.want)
			}
			for _, path := range tt.want {
				if _, ok := errs[path]; !ok {
					t.Errorf("missing validation error for %q (got %v)", path, errs)
				}
			}
		})
	}
}
