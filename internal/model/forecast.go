package model

import "time"

// Forecast is the output of the forecast engine for one plant.
// See docs/spec/06-forecast.md.
type Forecast struct {
	PowerPlantID    string           `json:"power_plant_id"`
	GeneratedAt     time.Time        `json:"generated_at"`
	WeatherIssuedAt *time.Time       `json:"weather_issued_at"`
	Stale           bool             `json:"stale"`
	TruncatedReason string           `json:"truncated_reason"` // "" or "weather_missing"
	StartSOCPct     float64          `json:"start_soc_pct"`
	Steps           []ForecastStep   `json:"steps"`
	Events          []Event          `json:"events"`
	Scenarios       []ScenarioStatus `json:"scenarios"`
}

// ForecastStep is the simulated state of one time step.
type ForecastStep struct {
	Time                time.Time              `json:"time"`
	StepHours           float64                `json:"step_hours"`
	Weather             WeatherValues          `json:"weather"`
	PVPotentialW        float64                `json:"pv_potential_w"`
	PVPotentialP10W     *float64               `json:"pv_potential_p10_w"`
	PVPotentialP90W     *float64               `json:"pv_potential_p90_w"`
	PVPowerW            float64                `json:"pv_power_w"`
	CurtailedW          float64                `json:"curtailed_w"`
	BaseLoadW           float64                `json:"base_load_w"`
	IdleW               float64                `json:"idle_w"`
	ProfileLoadW        float64                `json:"profile_load_w"`
	LoadPowerW          float64                `json:"load_power_w"`
	BatteryPowerW       float64                `json:"battery_power_w"` // positive = discharging
	UnmetW              float64                `json:"unmet_w"`
	StateOfChargePct    float64                `json:"state_of_charge_pct"`     // at step start
	StateOfChargeEndPct float64                `json:"state_of_charge_end_pct"` // at step end
	BatteryEnergyWh     float64                `json:"battery_energy_wh"`       // usable above reserve, at start
	SnowCovered         bool                   `json:"snow_covered"`
	Profiles            map[string]ProfileStep `json:"profiles"` // by profile ID
}

// Profile decision reasons.
const (
	ReasonMandatory          = "mandatory" // mandatory built-in profile, always runs
	ReasonRunning            = "running"
	ReasonKeptRunning        = "kept_running"
	ReasonOutsideHours       = "outside_hours"
	ReasonEnergyLimit        = "energy_limit"
	ReasonNoDemand           = "no_demand"        // power expression returned 0
	ReasonExpressionErr      = "expression_error" // power expression failed at runtime
	ReasonBelowMinSOC        = "below_min_soc"
	ReasonBlocked            = "blocked"
	ReasonScenarioNotStarted = "scenario_not_started"
	ReasonScenarioFinished   = "scenario_finished"
)

// ProfileStep is one profile's decision for one step.
type ProfileStep struct {
	Running       bool    `json:"running"`
	PowerW        float64 `json:"power_w"`  // average W drawn this step (0 if not running)
	DemandW       float64 `json:"demand_w"` // would-be W when refused (blocked / below_min_soc)
	EnergyTodayWh float64 `json:"energy_today_wh"`
	Reason        string  `json:"reason"`
}

// Event is a notable event in a forecast.
type Event struct {
	Type      string    `json:"type"`
	Severity  string    `json:"severity"`
	Time      time.Time `json:"time"`
	LocalDay  string    `json:"local_day"` // YYYY-MM-DD in plant time
	ProfileID string    `json:"profile_id"`
	Message   string    `json:"message"`
}

// ScenarioStatus reports a scenario profile's progress in a forecast.
type ScenarioStatus struct {
	ProfileID   string     `json:"profile_id"`
	DeliveredWh float64    `json:"delivered_wh"` // energy used since start_at, up to the end of the forecast
	Finished    bool       `json:"finished"`     // the run ends by the end of the forecast
	FinishedAt  *time.Time `json:"finished_at"`  // when it ends; nil if unknown or not within the forecast
}
