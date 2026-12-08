package model

import "time"

// Weather snapshot kinds.
const (
	WeatherKindObservation = "observation"
	WeatherKindForecast    = "forecast"
)

// WeatherSnapshot is the weather for a plant over [PeriodStart, PeriodEnd).
// Irradiance values are averages over the period.
type WeatherSnapshot struct {
	PowerPlantID string        `json:"power_plant_id"`
	Source       string        `json:"source"`
	Kind         string        `json:"kind"`
	IssuedAt     time.Time     `json:"issued_at"`
	PeriodStart  time.Time     `json:"period_start"`
	PeriodEnd    time.Time     `json:"period_end"`
	Values       WeatherValues `json:"values"`
}

// PeriodHours returns the length of the period in hours.
func (w WeatherSnapshot) PeriodHours() float64 {
	return w.PeriodEnd.Sub(w.PeriodStart).Hours()
}

// WeatherValues holds the weather values. Optional values are pointers.
type WeatherValues struct {
	GHI           float64            `json:"ghi"`         // W/m², required
	DNI           *float64           `json:"dni"`         // W/m²
	DHI           *float64           `json:"dhi"`         // W/m²
	Temperature   float64            `json:"temperature"` // °C, required
	WindSpeed     float64            `json:"wind_speed"`  // m/s, required
	SnowDepth     float64            `json:"snow_depth"`  // cm, required
	CloudCover    *float64           `json:"cloud_cover"`
	Precipitation *float64           `json:"precipitation"`
	Snowfall      *float64           `json:"snowfall"`
	Albedo        *float64           `json:"albedo"`
	POAIrradiance map[string]float64 `json:"poa_irradiance,omitempty"` // array id → W/m²
	GHIP10        *float64           `json:"ghi_p10"`
	GHIP90        *float64           `json:"ghi_p90"`
}

// PluginWeatherSnapshot is the raw JSON shape a weather plugin returns.
// Required values are pointers here so missing values can be detected.
type PluginWeatherSnapshot struct {
	PeriodStart   string             `json:"period_start"`
	PeriodEnd     string             `json:"period_end"`
	Kind          string             `json:"kind"`
	IssuedAt      string             `json:"issued_at"`
	GHI           *float64           `json:"ghi"`
	DNI           *float64           `json:"dni"`
	DHI           *float64           `json:"dhi"`
	Temperature   *float64           `json:"temperature"`
	WindSpeed     *float64           `json:"wind_speed"`
	SnowDepth     *float64           `json:"snow_depth"`
	CloudCover    *float64           `json:"cloud_cover"`
	Precipitation *float64           `json:"precipitation"`
	Snowfall      *float64           `json:"snowfall"`
	Albedo        *float64           `json:"albedo"`
	POAIrradiance map[string]float64 `json:"poa_irradiance"`
	GHIP10        *float64           `json:"ghi_p10"`
	GHIP90        *float64           `json:"ghi_p90"`
}
