package model

import "time"

// InverterSnapshot is one reading returned by an inverter plugin.
type InverterSnapshot struct {
	PluginInstanceID string    `json:"plugin_instance_id"`
	Timestamp        time.Time `json:"timestamp"`
	StateOfChargePct float64   `json:"state_of_charge"`
	PVPowerW         float64   `json:"pv_power"`
	LoadPowerW       float64   `json:"load_power"`
	BatteryPowerW    float64   `json:"battery_power"` // positive = discharging
	Curtailed        *bool     `json:"curtailed"`
}

// PlantSnapshot is the combined reading of all inverters of a plant.
type PlantSnapshot struct {
	PowerPlantID     string    `json:"power_plant_id"`
	Timestamp        time.Time `json:"timestamp"`
	StateOfChargePct float64   `json:"state_of_charge_pct"`
	PVPowerW         float64   `json:"pv_power_w"`
	LoadPowerW       float64   `json:"load_power_w"`
	BatteryPowerW    float64   `json:"battery_power_w"` // positive = discharging
	Curtailed        *bool     `json:"curtailed"`
	Backfilled       bool      `json:"backfilled"` // imported by the history backfill
}

// PlantHourly is one row of plant_hourly.
type PlantHourly struct {
	PowerPlantID      string    `json:"power_plant_id"`
	HourStart         time.Time `json:"hour_start"`
	Samples           int       `json:"samples"`
	SOCAvgPct         float64   `json:"soc_avg_pct"`
	SOCMaxPct         float64   `json:"soc_max_pct"`
	PVAvgW            float64   `json:"pv_avg_w"`
	LoadAvgW          float64   `json:"load_avg_w"`
	BatteryAvgW       float64   `json:"battery_avg_w"`
	CurtailedReported bool      `json:"curtailed_reported"`
	PVPredictedRawW   *float64  `json:"pv_predicted_raw_w"` // set by calibration
	Curtailed         *bool     `json:"curtailed"`          // set by calibration
	Backfilled        bool      `json:"backfilled"`         // imported by the history backfill
}

// PluginInverterSnapshot is the raw JSON shape an inverter plugin returns.
type PluginInverterSnapshot struct {
	Timestamp     string  `json:"timestamp"`
	StateOfCharge float64 `json:"state_of_charge"`
	PVPower       float64 `json:"pv_power"`
	LoadPower     float64 `json:"load_power"`
	BatteryPower  float64 `json:"battery_power"`
	Curtailed     *bool   `json:"curtailed"`
}
