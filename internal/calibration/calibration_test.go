package calibration

import (
	"context"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

func setupPlant(t *testing.T) (*store.Store, model.PowerPlant) {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := model.PowerPlant{
		ID: "p", Name: "Cabin", TimeZone: "UTC", Latitude: 0, Longitude: 0,
		Arrays: []model.Array{{
			ID: "a", Name: "Array", CapacityW: 1000, TiltDeg: 0, AzimuthDeg: 0,
			TemperatureCoefficientPctPC: -0.4,
		}},
		Battery:           model.Battery{CapacityWh: 10000, ReservePct: 10, MaxChargeW: 3000, MaxDischargeW: 3000, RoundTripEfficiencyPct: 100},
		Inverter:          model.Inverter{MaxOutputW: 5000},
		Polling:           model.PollingSettings{InverterSeconds: 3600, WeatherSeconds: 3600},
		CalibrationFactor: 1,
	}
	if err := s.CreatePlant(ctx, p); err != nil {
		t.Fatal(err)
	}
	return s, p
}

// insertHour inserts one hour of constant 1000 W/m² POA irradiance and the
// measured PV power for that hour.
func insertHour(t *testing.T, s *store.Store, plant model.PowerPlant, hour time.Time, actualPV, ghi float64, curtailed bool) {
	t.Helper()
	ctx := context.Background()
	poa := 1000.0
	if ghi <= 0 {
		poa = 0
	}
	temp := 25 - poa/25
	if err := s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{{
		PowerPlantID: plant.ID,
		Kind:         model.WeatherKindObservation,
		IssuedAt:     hour.Add(time.Hour),
		PeriodStart:  hour,
		PeriodEnd:    hour.Add(time.Hour),
		Source:       "test",
		Values: model.WeatherValues{
			GHI:         ghi,
			Temperature: temp,
			WindSpeed:   0,
			SnowDepth:   0,
			POAIrradiance: map[string]float64{
				"a": poa,
			},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	curt := curtailed
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: plant.ID, Timestamp: hour, StateOfChargePct: 50,
		PVPowerW: actualPV, Curtailed: &curt,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, plant.ID, hour); err != nil {
		t.Fatal(err)
	}
}

// insertBackfilledHour is insertHour with the snapshot marked as imported by
// the history backfill.
func insertBackfilledHour(t *testing.T, s *store.Store, plant model.PowerPlant, hour time.Time, actualPV, ghi float64) {
	t.Helper()
	ctx := context.Background()
	poa := 1000.0
	if ghi <= 0 {
		poa = 0
	}
	temp := 25 - poa/25
	if err := s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{{
		PowerPlantID: plant.ID,
		Kind:         model.WeatherKindObservation,
		IssuedAt:     hour.Add(time.Hour),
		PeriodStart:  hour,
		PeriodEnd:    hour.Add(time.Hour),
		Source:       "test",
		Values: model.WeatherValues{
			GHI:         ghi,
			Temperature: temp,
			WindSpeed:   0,
			SnowDepth:   0,
			POAIrradiance: map[string]float64{
				"a": poa,
			},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: plant.ID, Timestamp: hour, StateOfChargePct: 50,
		PVPowerW: actualPV, Backfilled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, plant.ID, hour); err != nil {
		t.Fatal(err)
	}
}

func TestCalibrationFactor(t *testing.T) {
	ctx := context.Background()
	s, plant := setupPlant(t)
	now := time.Now().UTC().Truncate(time.Hour)
	for i := 0; i < 24; i++ {
		insertHour(t, s, plant, now.Add(time.Duration(i-24)*time.Hour), 800, 1000, false)
	}
	cal := &Calibrator{Store: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	if err := cal.Run(ctx, plant.ID); err != nil {
		t.Fatal(err)
	}
	updated, _ := s.GetPlant(ctx, plant.ID)
	if math.Abs(updated.CalibrationFactor-0.8) > 1e-9 {
		t.Fatalf("factor = %v, want 0.8", updated.CalibrationFactor)
	}

	rows, _ := s.PlantHourly(ctx, plant.ID, now.Add(-48*time.Hour), now.Add(time.Hour))
	if len(rows) == 0 || rows[0].PVPredictedRawW == nil || math.Abs(*rows[0].PVPredictedRawW-1000) > 0.01 {
		t.Fatalf("hourly prediction = %+v", rows)
	}
	if rows[0].Curtailed == nil || *rows[0].Curtailed {
		t.Fatalf("curtailed flag = %+v", rows[0].Curtailed)
	}

	// Actual 3x predicted clamps to 1.5.
	for i := 0; i < 24; i++ {
		insertHour(t, s, plant, now.Add(time.Duration(i-48)*time.Hour), 3000, 1000, false)
	}
	if err := cal.Run(ctx, plant.ID); err != nil {
		t.Fatal(err)
	}
	updated, _ = s.GetPlant(ctx, plant.ID)
	if math.Abs(updated.CalibrationFactor-1.5) > 1e-9 {
		t.Fatalf("clamped factor = %v, want 1.5", updated.CalibrationFactor)
	}
}

func TestCalibrationUsesBackfilledHours(t *testing.T) {
	ctx := context.Background()
	s, plant := setupPlant(t)
	plant.ID = "p2"
	plant.Polling.InverterSeconds = 60 // a live hour would need 30 samples
	if err := s.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Hour)
	for i := 0; i < 24; i++ {
		insertBackfilledHour(t, s, plant, now.Add(time.Duration(i-24)*time.Hour), 800, 1000)
	}
	cal := &Calibrator{Store: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	if err := cal.Run(ctx, plant.ID); err != nil {
		t.Fatal(err)
	}
	updated, _ := s.GetPlant(ctx, plant.ID)
	if math.Abs(updated.CalibrationFactor-0.8) > 1e-9 {
		t.Fatalf("factor = %v, want 0.8 from backfilled hours", updated.CalibrationFactor)
	}
}

func TestCalibrationExcludesCurtailedAndNeedsEnoughHours(t *testing.T) {
	ctx := context.Background()
	s, plant := setupPlant(t)
	now := time.Now().UTC().Truncate(time.Hour)
	// Ten qualifying hours only: factor must stay unchanged.
	for i := 0; i < 10; i++ {
		insertHour(t, s, plant, now.Add(time.Duration(i-40)*time.Hour), 500, 1000, false)
	}
	cal := &Calibrator{Store: s, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
	if err := cal.Run(ctx, plant.ID); err != nil {
		t.Fatal(err)
	}
	updated, _ := s.GetPlant(ctx, plant.ID)
	if updated.CalibrationFactor != 1 {
		t.Fatalf("factor with few hours = %v, want 1", updated.CalibrationFactor)
	}

	// Add 24 non-curtailed hours at 0.5x and 24 curtailed hours. Curtailed
	// hours must be excluded, so the factor becomes 0.5.
	for i := 0; i < 24; i++ {
		insertHour(t, s, plant, now.Add(time.Duration(i-24)*time.Hour), 500, 1000, false)
	}
	for i := 0; i < 24; i++ {
		insertHour(t, s, plant, now.Add(time.Duration(i-72)*time.Hour), 100, 1000, true)
	}
	if err := cal.Run(ctx, plant.ID); err != nil {
		t.Fatal(err)
	}
	updated, _ = s.GetPlant(ctx, plant.ID)
	if math.Abs(updated.CalibrationFactor-0.5) > 1e-9 {
		t.Fatalf("factor = %v, want 0.5", updated.CalibrationFactor)
	}
}
