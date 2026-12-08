package solar

import (
	"math"
	"testing"
	"time"

	"solarview/internal/model"
)

func ts(iso string) time.Time {
	v, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		panic(err)
	}
	return v
}

func TestSunPosition(t *testing.T) {
	t.Run("equinox noon equator", func(t *testing.T) {
		p := SunPosition(ts("2026-03-20T12:07:00Z"), 0, 0)
		if p.ZenithDeg >= 1.0 {
			t.Fatalf("zenith = %v, want < 1", p.ZenithDeg)
		}
	})

	scanMinZenith := func(date string) float64 {
		min := math.Inf(1)
		start := ts(date + "T17:00:00Z")
		for i := 0; i < 240; i++ {
			p := SunPosition(start.Add(time.Duration(i)*time.Minute), 39.74, -105.18)
			if p.ZenithDeg < min {
				min = p.ZenithDeg
			}
		}
		return min
	}
	t.Run("summer solstice denver", func(t *testing.T) {
		got := scanMinZenith("2026-06-21")
		want := 16.30
		if math.Abs(got-want) > 0.3 {
			t.Fatalf("min zenith = %v, want %v ± 0.3", got, want)
		}
	})
	t.Run("winter solstice denver", func(t *testing.T) {
		got := scanMinZenith("2026-12-21")
		want := 63.18
		if math.Abs(got-want) > 0.3 {
			t.Fatalf("min zenith = %v, want %v ± 0.3", got, want)
		}
	})
	t.Run("morning azimuth", func(t *testing.T) {
		p := SunPosition(ts("2026-06-21T14:00:00Z"), 39.74, -105.18)
		if p.AzimuthDeg < 60 || p.AzimuthDeg > 100 {
			t.Fatalf("azimuth = %v, want 60-100", p.AzimuthDeg)
		}
	})
	t.Run("afternoon azimuth", func(t *testing.T) {
		p := SunPosition(ts("2026-06-21T23:00:00Z"), 39.74, -105.18)
		if p.AzimuthDeg < 260 || p.AzimuthDeg > 300 {
			t.Fatalf("azimuth = %v, want 260-300", p.AzimuthDeg)
		}
	})
	t.Run("night", func(t *testing.T) {
		p := SunPosition(ts("2026-06-21T08:00:00Z"), 39.74, -105.18)
		if p.ZenithDeg <= 90 {
			t.Fatalf("zenith = %v, want > 90", p.ZenithDeg)
		}
	})
}

func TestErbs(t *testing.T) {
	t.Run("clear sky", func(t *testing.T) {
		dni, dhi := Erbs(800, 30, 1367)
		if ratio := dhi / 800; ratio < 0.20 || ratio > 0.35 {
			t.Fatalf("dhi/ghi = %v, want 0.20-0.35", ratio)
		}
		cosZ := math.Cos(rad(30))
		if got := dni*cosZ + dhi; math.Abs(got-800) > 1 {
			t.Fatalf("dni*cosZ+dhi = %v, want 800 ± 1", got)
		}
	})
	t.Run("overcast", func(t *testing.T) {
		_, dhi := Erbs(100, 60, 1367)
		if ratio := dhi / 100; ratio < 0.9 {
			t.Fatalf("dhi/ghi = %v, want >= 0.9", ratio)
		}
	})
	t.Run("sun down", func(t *testing.T) {
		dni, dhi := Erbs(5, 95, 1367)
		if dni != 0 || dhi != 5 {
			t.Fatalf("got dni=%v dhi=%v, want 0, 5", dni, dhi)
		}
	})
}

func TestPOA(t *testing.T) {
	base := POAInput{
		GHI: 800, DNI: 700, DHI: 100, Albedo: 0.2,
		ZenithDeg: 30, SunAzimuthDeg: 180, TiltDeg: 0, ArrayAzNDeg: 180, E0: 1367,
	}
	t.Run("flat panel", func(t *testing.T) {
		// Choose DNI/DHI so that dni*cosZ + dhi == ghi.
		in := base
		in.DNI = (800 - 100) / math.Cos(rad(30))
		res := POA(in)
		if math.Abs(res.Total-800) > 1 {
			t.Fatalf("total = %v, want 800 ± 1", res.Total)
		}
	})
	t.Run("facing sun", func(t *testing.T) {
		in := base
		in.TiltDeg = 30
		in.ArrayAzNDeg = 180
		res := POA(in)
		if math.Abs(res.Beam-700) > 3.5 {
			t.Fatalf("beam = %v, want 700 ± 0.5%%", res.Beam)
		}
	})
	t.Run("facing away", func(t *testing.T) {
		in := base
		in.TiltDeg = 90
		in.ArrayAzNDeg = 0
		res := POA(in)
		if res.Beam != 0 {
			t.Fatalf("beam = %v, want 0", res.Beam)
		}
	})
	t.Run("shaded", func(t *testing.T) {
		in := base
		in.TiltDeg = 30
		in.Shaded = true
		res := POA(in)
		if res.Beam != 0 {
			t.Fatalf("beam = %v, want 0", res.Beam)
		}
	})
}

func TestHorizonElevation(t *testing.T) {
	if got := HorizonElevation([]model.HorizonPoint{
		{AzimuthDeg: -90, ElevationDeg: 10},
		{AzimuthDeg: 0, ElevationDeg: 20},
	}, 135); math.Abs(got-15) > 1e-9 {
		t.Fatalf("got %v, want 15", got)
	}
	if got := HorizonElevation([]model.HorizonPoint{
		{AzimuthDeg: 170, ElevationDeg: 10},
		{AzimuthDeg: -170, ElevationDeg: 30},
	}, 0); math.Abs(got-20) > 1e-9 {
		t.Fatalf("got %v, want 20", got)
	}
}

func TestCellTemp(t *testing.T) {
	want := 25 + 1000/31.84
	if got := CellTemp(1000, 25, 1); math.Abs(got-want) > 0.01 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestArrayPower(t *testing.T) {
	one := 1.0
	poa := 1000.0
	arr := model.Array{
		ID: "a", CapacityW: 1000, TiltDeg: 30, AzimuthDeg: 0,
		TemperatureCoefficientPctPC: -0.4,
	}
	weather := model.WeatherValues{
		GHI: 1000, Temperature: -6.41, WindSpeed: 1,
		POAIrradiance: map[string]float64{"a": poa},
	}
	in := ArrayInput{Array: arr, Weather: weather, Time: ts("2026-06-21T19:00:00Z"), Lat: 39.74, Lon: -105.18}
	out := ArrayPower(in, 14, 1)
	if math.Abs(out.PowerW-860) > 0.5 {
		t.Fatalf("power = %v, want 860", out.PowerW)
	}
	if out.Clipped {
		t.Fatal("should not be clipped")
	}

	arr.ChargeControllerLimitW = ptr(500.0)
	out = ArrayPower(ArrayInput{Array: arr, Weather: weather, Time: in.Time, Lat: in.Lat, Lon: in.Lon}, 14, 1)
	if out.PowerW != 500 || !out.Clipped {
		t.Fatalf("limited power = %v clipped=%v, want 500 true", out.PowerW, out.Clipped)
	}

	out = ArrayPower(ArrayInput{Array: arr, Weather: weather, Time: in.Time, Lat: in.Lat, Lon: in.Lon, SnowCovered: true}, 14, 1)
	if out.PowerW != 0 {
		t.Fatalf("snow covered power = %v, want 0", out.PowerW)
	}
	_ = one
}

func ptr(v float64) *float64 { return &v }

func TestSnow(t *testing.T) {
	var s SnowState
	weather := model.WeatherValues{SnowDepth: 10, Temperature: 5, Snowfall: ptr(0)}
	s.Covered = true
	for i := 0; i < 5; i++ {
		s.Step(weather, 30, 0, 1, 1)
		if i < 4 && !s.Covered {
			t.Fatalf("uncovered after %d steps, want 5", i+1)
		}
	}
	if s.Covered {
		t.Fatal("should be uncovered after exactly 5 steps")
	}

	var fresh SnowState
	fresh.Step(model.WeatherValues{SnowDepth: 5, Snowfall: ptr(1), Temperature: -2}, 30, 0, 1, 1)
	if !fresh.Covered {
		t.Fatal("new snow should cover the array")
	}

	var clear SnowState
	clear.Step(model.WeatherValues{SnowDepth: 0, Temperature: 5}, 30, 0, 1, 1)
	if clear.Covered {
		t.Fatal("snow_depth 0 should clear cover")
	}
}
