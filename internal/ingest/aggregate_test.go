package ingest

import (
	"math"
	"testing"
	"time"

	"solarview/internal/model"
)

func ptrBool(v bool) *bool { return &v }

func TestCombine(t *testing.T) {
	t0 := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	snaps := []model.InverterSnapshot{
		{Timestamp: t0, StateOfChargePct: 20, PVPowerW: 100, LoadPowerW: 50, BatteryPowerW: 50, Curtailed: ptrBool(false)},
		{Timestamp: t0.Add(time.Minute), StateOfChargePct: 80, PVPowerW: 200, LoadPowerW: 60, BatteryPowerW: 140, Curtailed: ptrBool(true)},
	}
	got := Combine("p", snaps, []float64{1000, 3000})
	if !got.Timestamp.Equal(t0.Add(time.Minute)) {
		t.Fatalf("ts = %v", got.Timestamp)
	}
	if got.PVPowerW != 300 || got.LoadPowerW != 110 || got.BatteryPowerW != 190 {
		t.Fatalf("powers = %+v", got)
	}
	// weighted SOC = (20*1000 + 80*3000)/4000 = 65
	if got.StateOfChargePct != 65 {
		t.Fatalf("soc = %v, want 65", got.StateOfChargePct)
	}
	if got.Curtailed == nil || !*got.Curtailed {
		t.Fatalf("curtailed = %v, want true", got.Curtailed)
	}

	// All weights zero: plain average.
	got = Combine("p", snaps, []float64{0, 0})
	if got.StateOfChargePct != 50 {
		t.Fatalf("plain SOC = %v, want 50", got.StateOfChargePct)
	}

	// All false: false.
	allFalse := []model.InverterSnapshot{
		{Timestamp: t0, StateOfChargePct: 50, Curtailed: ptrBool(false)},
		{Timestamp: t0, StateOfChargePct: 50, Curtailed: ptrBool(false)},
	}
	got = Combine("p", allFalse, nil)
	if got.Curtailed == nil || *got.Curtailed {
		t.Fatalf("curtailed = %v, want false", got.Curtailed)
	}

	// Unknown wins.
	unknown := []model.InverterSnapshot{
		{Timestamp: t0, StateOfChargePct: 50, Curtailed: ptrBool(false)},
		{Timestamp: t0, StateOfChargePct: 50},
	}
	got = Combine("p", unknown, nil)
	if got.Curtailed != nil {
		t.Fatalf("curtailed = %v, want nil", got.Curtailed)
	}
}

func TestInvalidSnapshots(t *testing.T) {
	now := time.Now().UTC()
	good := model.InverterSnapshot{Timestamp: now, StateOfChargePct: 50, PVPowerW: 100}
	if reason := invalidInverterSnapshot(good, now); reason != "" {
		t.Fatalf("good snapshot rejected: %s", reason)
	}
	bad := []model.InverterSnapshot{
		{Timestamp: now.Add(3 * time.Minute), StateOfChargePct: 50},
		{Timestamp: now.Add(-25 * time.Hour), StateOfChargePct: 50},
		{Timestamp: now, StateOfChargePct: -1},
		{Timestamp: now, StateOfChargePct: 50, PVPowerW: math.Inf(1)},
	}
	for i, s := range bad {
		if invalidInverterSnapshot(s, now) == "" {
			t.Errorf("snapshot %d should be rejected", i)
		}
	}
}

func TestWeatherValidation(t *testing.T) {
	now := time.Now().UTC()
	good := model.WeatherSnapshot{
		Kind: model.WeatherKindForecast, PeriodStart: now, PeriodEnd: now.Add(time.Hour),
	}
	if reason := invalidWeatherSnapshot(good); reason != "" {
		t.Fatalf("good weather rejected: %s", reason)
	}
	bad := []model.WeatherSnapshot{
		{Kind: model.WeatherKindForecast, PeriodStart: now, PeriodEnd: now},
		{Kind: model.WeatherKindForecast, PeriodStart: now, PeriodEnd: now.Add(4 * time.Hour)},
		{Kind: model.WeatherKindForecast, PeriodStart: now, PeriodEnd: now.Add(time.Hour), Values: model.WeatherValues{GHI: -1}},
		{Kind: "nope", PeriodStart: now, PeriodEnd: now.Add(time.Hour)},
	}
	for i, s := range bad {
		if invalidWeatherSnapshot(s) == "" {
			t.Errorf("weather %d should be rejected", i)
		}
	}
}
