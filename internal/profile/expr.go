package profile

import (
	"fmt"
	"math"
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
)

// MaxExpressionLength limits power expression source size.
const MaxExpressionLength = 2000

// Env is the environment a power expression is evaluated against. It has
// exactly two variables plus helper functions:
//
//	cfg  – the profile's configuration values (LoadProfile.Config), e.g. cfg.heater_power_w
//	data – the data for the step being evaluated, e.g. data.weather.temperature
//
// Expressions are never templated or string-substituted: every input reaches
// the expression through cfg or data. See docs/spec/06-forecast.md § Power expressions.
type Env struct {
	Cfg  map[string]any `expr:"cfg"`
	Data Data           `expr:"data"`

	// Duty converts "power_w for minutes of this step" into average W over
	// the step: power_w × min(minutes, data.step_minutes) / data.step_minutes.
	// Set by NewEnv; callers never set it directly.
	Duty func(powerW, minutes float64) float64 `expr:"duty"`
}

// Data is the per-step input data exposed as `data`.
type Data struct {
	Time            time.Time  `expr:"time"`
	LocalTime       time.Time  `expr:"local_time"`
	Hour            int        `expr:"hour"`
	Minute          int        `expr:"minute"`
	Weekday         int        `expr:"weekday"`
	Month           int        `expr:"month"`
	StepHours       float64    `expr:"step_hours"`
	StepMinutes     float64    `expr:"step_minutes"`
	Weather         WeatherEnv `expr:"weather"`
	PVPower         float64    `expr:"pv_power"`
	BaseLoad        float64    `expr:"base_load"`
	LoadPower       float64    `expr:"load_power"`
	SurplusPower    float64    `expr:"surplus_power"`
	StateOfCharge   float64    `expr:"state_of_charge"`
	BatteryEnergy   float64    `expr:"battery_energy"`
	BatteryCapacity float64    `expr:"battery_capacity"`
	Profile         ProfileEnv `expr:"profile"`
}

// WeatherEnv exposes weather values; missing optional values are 0.
type WeatherEnv struct {
	GHI           float64 `expr:"ghi"`
	DNI           float64 `expr:"dni"`
	DHI           float64 `expr:"dhi"`
	Temperature   float64 `expr:"temperature"`
	WindSpeed     float64 `expr:"wind_speed"`
	SnowDepth     float64 `expr:"snow_depth"`
	CloudCover    float64 `expr:"cloud_cover"`
	Precipitation float64 `expr:"precipitation"`
	Snowfall      float64 `expr:"snowfall"`
}

// ProfileEnv exposes the profile's own state.
type ProfileEnv struct {
	Running        bool    `expr:"running"`         // was running in the previous step
	PowerW         float64 `expr:"power"`           // average W drawn in the previous step
	EnergyToday    float64 `expr:"energy_today"`    // Wh used today (local day)
	RunningMinutes float64 `expr:"running_minutes"` // minutes since it started, 0 if not running
}

// NewEnv builds an evaluation environment with helpers bound to the step
// length. The engine must use this (not a bare Env literal) before Eval.
func NewEnv(cfg map[string]any, data Data) Env {
	if cfg == nil {
		cfg = map[string]any{}
	}
	stepMin := data.StepMinutes
	return Env{
		Cfg:  cfg,
		Data: data,
		Duty: func(powerW, minutes float64) float64 {
			if stepMin <= 0 || minutes <= 0 || powerW <= 0 {
				return 0
			}
			return powerW * math.Min(minutes, stepMin) / stepMin
		},
	}
}

// PowerExpr is a compiled power expression.
type PowerExpr struct {
	src     string
	program *vm.Program
}

// CompilePower compiles a power expression. It must evaluate to a number.
// cfg is not type-checked at compile time (it is a free-form map); use
// CheckPower to catch missing cfg keys before saving.
func CompilePower(src string) (*PowerExpr, error) {
	if src == "" {
		return nil, fmt.Errorf("power expression is required")
	}
	if len(src) > MaxExpressionLength {
		return nil, fmt.Errorf("power expression must be at most %d characters", MaxExpressionLength)
	}
	prog, err := expr.Compile(src, expr.Env(NewEnv(nil, Data{})), expr.AsFloat64())
	if err != nil {
		return nil, err
	}
	return &PowerExpr{src: src, program: prog}, nil
}

// Eval returns the average power in W over the step. Negative results are
// clamped to 0; NaN and ±Inf are errors. env must come from NewEnv.
func (p *PowerExpr) Eval(env Env) (float64, error) {
	out, err := expr.Run(p.program, env)
	if err != nil {
		return 0, err
	}
	w, ok := toFloat(out)
	if !ok {
		return 0, fmt.Errorf("power expression returned %T, want a number", out)
	}
	if math.IsNaN(w) || math.IsInf(w, 0) {
		return 0, fmt.Errorf("power expression returned %v", w)
	}
	return math.Max(0, w), nil
}

// Source returns the original expression text.
func (p *PowerExpr) Source() string { return p.src }

// CheckPower compiles src and evaluates it once against each sample data
// set with the given cfg. It returns the results (W) or the first error,
// which catches missing or non-numeric cfg keys before a profile is saved.
func CheckPower(src string, cfg map[string]any, samples []Data) ([]float64, error) {
	p, err := CompilePower(src)
	if err != nil {
		return nil, err
	}
	out := make([]float64, 0, len(samples))
	for _, d := range samples {
		w, err := p.Eval(NewEnv(cfg, d))
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// PreviewSamples returns the standard sample data used to check and preview
// expressions: 60-minute steps at local noon at −5, 10 and 25 °C.
func PreviewSamples(stateOfChargePct float64) (labels []string, samples []Data) {
	base := Data{Hour: 12, StepHours: 1, StepMinutes: 60, StateOfCharge: stateOfChargePct}
	for _, s := range []struct {
		label string
		temp  float64
	}{{"Cold (−5 °C)", -5}, {"Mild (10 °C)", 10}, {"Warm (25 °C)", 25}} {
		d := base
		d.Weather.Temperature = s.temp
		labels = append(labels, s.label)
		samples = append(samples, d)
	}
	return labels, samples
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}
