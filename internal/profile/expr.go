package profile

import (
	"time"

	"github.com/expr-lang/expr"
	"github.com/expr-lang/expr/vm"
)

// Env is the environment load profile conditions are evaluated against.
// The expr tags are the variable names users write.
// See docs/spec/06-forecast.md § Conditions.
type Env struct {
	Time            time.Time  `expr:"time"`
	LocalTime       time.Time  `expr:"local_time"`
	Hour            int        `expr:"hour"`
	Minute          int        `expr:"minute"`
	Weekday         int        `expr:"weekday"`
	Month           int        `expr:"month"`
	StepHours       float64    `expr:"step_hours"`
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
	Running        bool    `expr:"running"`
	EnergyToday    float64 `expr:"energy_today"`
	RunningMinutes float64 `expr:"running_minutes"`
}

// Condition is a compiled profile condition.
type Condition struct {
	src     string
	program *vm.Program // nil = always true
}

// CompileCondition compiles src. Empty src always evaluates to true.
func CompileCondition(src string) (*Condition, error) {
	if src == "" {
		return &Condition{}, nil
	}
	prog, err := expr.Compile(src, expr.Env(Env{}), expr.AsBool())
	if err != nil {
		return nil, err
	}
	return &Condition{src: src, program: prog}, nil
}

// Eval evaluates the condition.
func (c *Condition) Eval(env Env) (bool, error) {
	if c.program == nil {
		return true, nil
	}
	out, err := expr.Run(c.program, env)
	if err != nil {
		return false, err
	}
	b, _ := out.(bool)
	return b, nil
}

// Source returns the original expression text.
func (c *Condition) Source() string { return c.src }
