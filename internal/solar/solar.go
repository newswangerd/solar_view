// Package solar implements the PV production model. It is pure: no I/O.
// Every formula is in docs/spec/05-pv-model.md.
package solar

import (
	"math"
	"sort"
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
	utc := t.UTC()
	jd := float64(utc.UnixMilli())/86400000 + 2440587.5
	jc := (jd - 2451545) / 36525

	L0 := mod(280.46646+jc*(36000.76983+jc*0.0003032), 360)
	M := 357.52911 + jc*(35999.05029-0.0001537*jc)
	e := 0.016708634 - jc*(0.000042037+0.0000001267*jc)
	C := math.Sin(rad(M))*(1.914602-jc*(0.004817+0.000014*jc)) +
		math.Sin(rad(2*M))*(0.019993-0.000101*jc) +
		math.Sin(rad(3*M))*0.000289
	trueLong := L0 + C
	omega := 125.04 - 1934.136*jc
	appLong := trueLong - 0.00569 - 0.00478*math.Sin(rad(omega))
	meanObliq := 23 + (26+(21.448-jc*(46.815+jc*(0.00059-jc*0.001813)))/60)/60
	obliq := meanObliq + 0.00256*math.Cos(rad(omega))
	decl := deg(math.Asin(clamp(math.Sin(rad(obliq))*math.Sin(rad(appLong)), -1, 1)))

	y := math.Pow(math.Tan(rad(obliq/2)), 2)
	eqTime := 4 * deg(
		y*math.Sin(2*rad(L0))-
			2*e*math.Sin(rad(M))+
			4*e*y*math.Sin(rad(M))*math.Cos(2*rad(L0))-
			0.5*y*y*math.Sin(4*rad(L0))-
			1.25*e*e*math.Sin(2*rad(M)))
	minutesUTC := float64(utc.Hour()*60+utc.Minute()) +
		float64(utc.Second())/60 + float64(utc.Nanosecond())/6e10
	tst := mod(minutesUTC+eqTime+4*lonDeg, 1440)
	ha := tst / 4
	if ha < 0 {
		ha += 180
	} else {
		ha -= 180
	}

	cosZ := math.Sin(rad(latDeg))*math.Sin(rad(decl)) +
		math.Cos(rad(latDeg))*math.Cos(rad(decl))*math.Cos(rad(ha))
	cosZ = clamp(cosZ, -1, 1)
	zenith := deg(math.Acos(cosZ))

	var azimuth float64
	den := math.Cos(rad(latDeg)) * math.Sin(rad(zenith))
	if math.Abs(den) < 1e-9 {
		if latDeg > decl {
			azimuth = 180
		} else {
			azimuth = 0
		}
	} else {
		a := deg(math.Acos(clamp(
			(math.Sin(rad(latDeg))*math.Cos(rad(zenith))-math.Sin(rad(decl)))/den,
			-1, 1)))
		if ha > 0 {
			azimuth = mod(a+180, 360)
		} else {
			azimuth = mod(540-a, 360)
		}
	}
	return Position{ZenithDeg: zenith, AzimuthDeg: azimuth}
}

// ExtraterrestrialDNI returns 1367 × (1 + 0.033 cos(2π doy/365)) W/m².
func ExtraterrestrialDNI(t time.Time) float64 {
	doy := float64(t.UTC().YearDay())
	return 1367 * (1 + 0.033*math.Cos(2*math.Pi*doy/365))
}

// Erbs decomposes GHI into DNI and DHI. See spec §2.
func Erbs(ghi, zenithDeg, e0 float64) (dni, dhi float64) {
	cosZ := math.Cos(rad(zenithDeg))
	if cosZ <= 0.0174 {
		return 0, math.Max(0, ghi)
	}
	if e0 <= 0 {
		return 0, math.Max(0, ghi)
	}
	kt := clamp(ghi/(e0*cosZ), 0, 1)
	var kd float64
	switch {
	case kt <= 0.22:
		kd = 1 - 0.09*kt
	case kt <= 0.80:
		kd = 0.9511 - 0.1604*kt + 4.388*kt*kt - 16.638*kt*kt*kt + 12.336*math.Pow(kt, 4)
	default:
		kd = 0.165
	}
	dhi = kd * ghi
	dni = clamp((ghi-dhi)/cosZ, 0, e0)
	return dni, dhi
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
	dni := in.DNI
	if in.ZenithDeg >= 90 {
		dni = 0
	}
	cosAOI := math.Cos(rad(in.ZenithDeg))*math.Cos(rad(in.TiltDeg)) +
		math.Sin(rad(in.ZenithDeg))*math.Sin(rad(in.TiltDeg))*
			math.Cos(rad(in.SunAzimuthDeg-in.ArrayAzNDeg))
	cosZ := math.Max(math.Cos(rad(in.ZenithDeg)), 0.01745)
	rb := math.Max(cosAOI, 0) / cosZ
	var ai float64
	if in.E0 > 0 {
		ai = clamp(dni/in.E0, 0, 1)
	}
	var beam float64
	if in.Shaded {
		ai = 0
		beam = 0
	} else {
		beam = dni * math.Max(cosAOI, 0)
	}
	sky := in.DHI * (ai*rb + (1-ai)*(1+math.Cos(rad(in.TiltDeg)))/2)
	ground := in.GHI * in.Albedo * (1 - math.Cos(rad(in.TiltDeg))) / 2
	total := math.Max(0, beam+sky+ground)
	return POAResult{Beam: beam, SkyDiffuse: sky, Ground: ground, Total: total}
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
	if len(points) == 0 {
		return 0
	}
	type pt struct{ az, elev float64 }
	pts := make([]pt, 0, len(points))
	for _, p := range points {
		pts = append(pts, pt{az: mod(p.AzimuthDeg+180, 360), elev: p.ElevationDeg})
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].az < pts[j].az })
	if len(pts) == 1 {
		return pts[0].elev
	}
	sun := mod(sunAzNDeg, 360)
	i := sort.Search(len(pts), func(i int) bool { return pts[i].az > sun })
	next := i % len(pts)
	prev := (i - 1 + len(pts)) % len(pts)
	span := mod(pts[next].az-pts[prev].az, 360)
	if span == 0 {
		return pts[prev].elev
	}
	offset := mod(sun-pts[prev].az, 360)
	frac := offset / span
	return pts[prev].elev + frac*(pts[next].elev-pts[prev].elev)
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
	w := in.Weather
	pos := SunPosition(in.Time, in.Lat, in.Lon)
	e0 := ExtraterrestrialDNI(in.Time)

	dni, dhi := 0.0, 0.0
	if w.DNI != nil && w.DHI != nil {
		dni, dhi = *w.DNI, *w.DHI
	} else {
		dni, dhi = Erbs(w.GHI, pos.ZenithDeg, e0)
	}

	var poa float64
	if supplied, ok := w.POAIrradiance[in.Array.ID]; ok {
		// Provider-calculated POA overrides our transposition and shading.
		poa = supplied
	} else {
		shaded := (90 - pos.ZenithDeg) < HorizonElevation(in.Array.Horizon, pos.AzimuthDeg)
		res := POA(POAInput{
			GHI:           w.GHI,
			DNI:           dni,
			DHI:           dhi,
			Albedo:        Albedo(w),
			ZenithDeg:     pos.ZenithDeg,
			SunAzimuthDeg: pos.AzimuthDeg,
			TiltDeg:       in.Array.TiltDeg,
			ArrayAzNDeg:   ArrayAzimuthToNorth(in.Array.AzimuthDeg),
			E0:            e0,
			Shaded:        shaded,
		})
		poa = res.Total
	}
	poa = math.Max(0, poa)

	tCell := CellTemp(poa, w.Temperature, w.WindSpeed)
	dc := in.Array.CapacityW * poa / 1000 *
		(1 + in.Array.TemperatureCoefficientPctPC/100*(tCell-25))
	ac := dc * (1 - systemLossesPct/100) * calibration
	clipped := false
	if in.SnowCovered {
		ac = 0
	}
	if in.Array.ChargeControllerLimitW != nil && ac > *in.Array.ChargeControllerLimitW {
		ac = *in.Array.ChargeControllerLimitW
		clipped = true
	}
	ac = math.Max(0, ac)
	if in.SnowCovered {
		clipped = false
	}
	return ArrayOutput{
		PowerW:      ac,
		POA:         poa,
		POAUnshaded: poa,
		CellTempC:   tCell,
		ZenithDeg:   pos.ZenithDeg,
		Clipped:     clipped,
	}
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
	out := PlantOutput{Arrays: map[string]ArrayOutput{}}
	for _, a := range in.Plant.Arrays {
		ao := ArrayPower(ArrayInput{
			Array:       a,
			Weather:     in.Weather,
			Time:        in.Time,
			Lat:         in.Plant.Latitude,
			Lon:         in.Plant.Longitude,
			SnowCovered: in.SnowCovered[a.ID],
		}, in.Plant.SystemLossesPct, in.Calibration)
		out.Arrays[a.ID] = ao
		out.PowerW += ao.PowerW
	}
	out.P10W = bandPower(in, in.Weather.GHIP10, out.PowerW)
	out.P90W = bandPower(in, in.Weather.GHIP90, out.PowerW)
	return out
}

func bandPower(in PlantInput, ghiBand *float64, p50 float64) *float64 {
	if ghiBand == nil {
		return nil
	}
	if in.Weather.GHI <= 0 {
		v := p50
		return &v
	}
	ratio := *ghiBand / in.Weather.GHI
	w := in.Weather
	w.GHI *= ratio
	if w.DNI != nil {
		v := *w.DNI * ratio
		w.DNI = &v
	}
	if w.DHI != nil {
		v := *w.DHI * ratio
		w.DHI = &v
	}
	total := 0.0
	for _, a := range in.Plant.Arrays {
		ao := ArrayPower(ArrayInput{
			Array:       a,
			Weather:     w,
			Time:        in.Time,
			Lat:         in.Plant.Latitude,
			Lon:         in.Plant.Longitude,
			SnowCovered: in.SnowCovered[a.ID],
		}, in.Plant.SystemLossesPct, in.Calibration)
		total += ao.PowerW
	}
	return &total
}
