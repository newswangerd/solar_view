package profile

import (
	"math"
	"testing"
)

func evalPower(t *testing.T, src string, cfg map[string]any, data Data) float64 {
	t.Helper()
	p, err := CompilePower(src)
	if err != nil {
		t.Fatalf("compile %q: %v", src, err)
	}
	w, err := p.Eval(NewEnv(cfg, data))
	if err != nil {
		t.Fatalf("eval %q: %v", src, err)
	}
	return w
}

const heaterExpr = `data.weather.temperature >= cfg.off_above_c ? 0
  : data.weather.temperature >= 10 ? duty(cfg.heater_power_w, 30)
  : duty(cfg.cold_power_w, 60)`

func TestPowerExpressions(t *testing.T) {
	hour := Data{StepHours: 1, StepMinutes: 60}
	at := func(temp float64) Data { d := hour; d.Weather.Temperature = temp; return d }
	heaterCfg := map[string]any{"off_above_c": 15.0, "heater_power_w": 2000.0, "cold_power_w": 3000.0}

	cases := []struct {
		name string
		src  string
		cfg  map[string]any
		data Data
		want float64
	}{
		{"constant int", "3500", nil, hour, 3500},
		{"constant float", "1234.5", nil, hour, 1234.5},
		{"cfg value", "cfg.power_w", map[string]any{"power_w": 3500.0}, hour, 3500},
		{"duty half hour", "duty(2000, 30)", nil, hour, 1000},
		{"duty longer than step", "duty(2000, 90)", nil, hour, 2000},
		{"duty 15 min step", "duty(2000, 30)", nil, Data{StepHours: 0.25, StepMinutes: 15}, 2000},
		{"heater warm", heaterExpr, heaterCfg, at(20), 0},
		{"heater 10C", heaterExpr, heaterCfg, at(10), 1000},
		{"heater 0C", heaterExpr, heaterCfg, at(0), 3000},
		{"negative clamps to 0", "-50", nil, hour, 0},
		{"uses surplus and cfg", "min(data.surplus_power, cfg.max_w)", map[string]any{"max_w": 3500.0},
			Data{StepMinutes: 60, SurplusPower: 1200}, 1200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := evalPower(t, c.src, c.cfg, c.data); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestPowerExpressionCompileErrors(t *testing.T) {
	for _, src := range []string{"", "foo + 1", "data.surplus_power > 0", `"abc"`, "surplus_power"} {
		if _, err := CompilePower(src); err == nil {
			t.Errorf("CompilePower(%q) should fail", src)
		}
	}
}

func TestCheckPowerCatchesBadCfg(t *testing.T) {
	_, samples := PreviewSamples(50)
	if _, err := CheckPower("cfg.missing * 2", map[string]any{}, samples); err == nil {
		t.Error("missing cfg key should fail the check")
	}
	if _, err := CheckPower("cfg.name * 2", map[string]any{"name": "abc"}, samples); err == nil {
		t.Error("non-numeric cfg value should fail the check")
	}
	got, err := CheckPower(heaterExpr, map[string]any{"off_above_c": 15.0, "heater_power_w": 2000.0, "cold_power_w": 3000.0}, samples)
	if err != nil {
		t.Fatal(err)
	}
	want := []float64{3000, 1000, 0} // −5, 10, 25 °C
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("preview = %v, want %v", got, want)
		}
	}
}
