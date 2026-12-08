// Package solar implements the PV production model. It is pure: no I/O.
// Every formula is in docs/spec/05-pv-model.md.
package solar

import (
	"math"
	"time"

	"solarview/internal/model"
)

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// mod returns a non-negative remainder.
func mod(a, b float64) float64 {
	r := math.Mod(a, b)
	if r < 0 {
		r += b
	}
	return r
}

func clamp(x, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, x)) }

// ArrayAzimuthToNorth converts array azimuth (0 = south, -90 = east) to
// north-based clockwise degrees (0 = north, 90 = east).
func ArrayAzimuthToNorth(arrayAzDeg float64) float64 { return mod(arrayAzDeg+180, 360) }

// Position is the sun's position. AzimuthDeg is north-based, clockwise.
type Position struct {
	ZenithDeg  float64
	AzimuthDeg float64
}

// SunPosition implements the NOAA algorithm. See spec §1.
func SunPosition(t time.Time, latDeg, lonDeg float64) Position {
	// TODO(M6)
	return Position{ZenithDeg: 90}
}

// ExtraterrestrialDNI returns 1367 × (1 + 0.033 cos(2π doy/365)) W/m².
func ExtraterrestrialDNI(t time.Time) float64 {
	doy := float64(t.UTC().YearDay())
	return 1367 * (1 + 0.033*math.Cos(2*math.Pi*doy/365))
}

// Erbs decomposes GHI into DNI and DHI. See spec §2.
func Erbs(ghi, zenithDeg, e0 float64) (dni, dhi float64) {
	// TODO(M6)
	return 0, ghi
}

// POAInput is the input to POA.
type POAInput struct {
	GHI, DNI, DHI float64
	Albedo        float64
	ZenithDeg     float64
	SunAzimuthDeg float64 // north-based
	TiltDeg       float64
	ArrayAzNDeg   float64 // north-based
	E0            float64
	Shaded        bool
}

// POAResult is plane-of-array irradiance in W/m².
type POAResult struct {
	Beam, SkyDiffuse, Ground, Total float64
}

// POA computes plane-of-array irradiance with Hay-Davies. See spec §3.
func POA(in POAInput) POAResult {
	// TODO(M6)
	return POAResult{}
}

// Albedo returns the albedo to use for a weather snapshot. See spec §3.
func Albedo(w model.WeatherValues) float64 {
	if w.Albedo != nil {
		return *w.Albedo
	}
	if w.SnowDepth > 0 {
		return 0.6
	}
	return 0.2
}

// HorizonElevation interpolates the horizon elevation at a north-based sun
// azimuth. Points use the array azimuth convention. See spec §4.
func HorizonElevation(points []model.HorizonPoint, sunAzNDeg float64) float64 {
	// TODO(M6)
	return 0
}

// CellTemp is the Faiman model: tAir + poa / (25 + 6.84 × wind).
func CellTemp(poa, tAir, wind float64) float64 {
	return tAir + poa/(25.0+6.84*math.Max(wind, 0))
}

// ArrayInput is the input to ArrayPower.
type ArrayInput struct {
	Array       model.Array
	Weather     model.WeatherValues
	Time        time.Time // midpoint of the step
	Lat, Lon    float64
	SnowCovered bool
}

// ArrayOutput is the result of ArrayPower.
type ArrayOutput struct {
	PowerW      float64
	POA         float64 // total POA, W/m²
	POAUnshaded float64 // POA total ignoring snow (used by snow melt)
	CellTempC   float64
	ZenithDeg   float64
	Clipped     bool
}

// ArrayPower computes AC power for one array. See spec §6.
func ArrayPower(in ArrayInput, systemLossesPct, calibration float64) ArrayOutput {
	// TODO(M6)
	return ArrayOutput{}
}

// PlantInput is the input to PlantPower.
type PlantInput struct {
	Plant       model.PowerPlant
	Weather     model.WeatherValues
	Time        time.Time
	SnowCovered map[string]bool // by array ID
	Calibration float64
}

// PlantOutput is the summed plant power plus per-array details and P10/P90 bands.
type PlantOutput struct {
	PowerW float64
	P10W   *float64
	P90W   *float64
	Arrays map[string]ArrayOutput
}

// PlantPower sums ArrayPower over the plant's arrays and computes the
// P10/P90 bands when ghi_p10/ghi_p90 are present. See spec §6.
func PlantPower(in PlantInput) PlantOutput {
	// TODO(M6)
	return PlantOutput{Arrays: map[string]ArrayOutput{}}
}
