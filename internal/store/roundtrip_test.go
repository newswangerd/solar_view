package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/model"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func testPlant() model.PowerPlant {
	return model.PowerPlant{
		ID: "plant-1", Name: "Cabin", TimeZone: "America/Denver",
		Latitude: 39.74, Longitude: -105.18,
		Arrays:            []model.Array{{ID: "a1", Name: "Roof", CapacityW: 1000, TiltDeg: 30, AzimuthDeg: 0}},
		Battery:           model.Battery{CapacityWh: 10000, ReservePct: 10, MaxChargeW: 3000, MaxDischargeW: 3000, RoundTripEfficiencyPct: 90},
		Inverter:          model.Inverter{MaxOutputW: 5000, IdleW: 40},
		CalibrationFactor: 1,
		Forecast:          model.ForecastSettings{HorizonHours: 24, StepMinutes: 60, StaleAfterMinutes: 15},
		Polling:           model.PollingSettings{InverterSeconds: 60, WeatherSeconds: 3600},
	}
}

func TestPluginInstanceRoundTripAndZeroUpdate(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	inst := model.PluginInstance{
		ID: "i1", PluginName: "demo", Type: "inverter", Name: "Demo",
		Config: []byte(`{"x":1}`), Enabled: true,
	}
	if err := s.CreatePluginInstance(ctx, inst); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPluginInstance(ctx, "i1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Demo" || !got.Enabled || string(got.Config) != `{"x":1}` {
		t.Fatalf("got %+v", got)
	}
	got.Name = "Renamed"
	got.Enabled = false // zero value must persist
	got.Config = []byte(`{}`)
	if err := s.UpdatePluginInstance(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, _ := s.GetPluginInstance(ctx, "i1")
	if got2.Name != "Renamed" || got2.Enabled {
		t.Fatalf("after update: %+v", got2)
	}
	if err := s.RecordInstanceSuccess(ctx, "i1", now); err != nil {
		t.Fatal(err)
	}
	n, err := s.RecordInstanceFailure(ctx, "i1", "boom")
	if err != nil || n != 1 {
		t.Fatalf("failure count = %d, %v", n, err)
	}
	got3, _ := s.GetPluginInstance(ctx, "i1")
	if got3.ConsecutiveFailures != 1 || got3.LastError != "boom" || got3.LastSuccessAt == nil {
		t.Fatalf("health = %+v", got3)
	}
	if err := s.SetInstanceDisabledReason(ctx, "i1", "plugin_missing"); err != nil {
		t.Fatal(err)
	}
	got4, _ := s.GetPluginInstance(ctx, "i1")
	if got4.DisabledReason != "plugin_missing" {
		t.Fatalf("disabled reason = %q", got4.DisabledReason)
	}
	if err := s.DeletePluginInstance(ctx, "i1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPluginInstance(ctx, "i1"); err != ErrNotFound {
		t.Fatalf("after delete err = %v, want ErrNotFound", err)
	}
}

func TestPlantRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	p := testPlant()
	if err := s.CreatePlant(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPlant(ctx, "plant-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Cabin" || got.TimeZone != "America/Denver" || len(got.Arrays) != 1 || got.Arrays[0].CapacityW != 1000 {
		t.Fatalf("got %+v", got)
	}
	if got.CalibrationFactor != 1 {
		t.Fatalf("calibration = %v", got.CalibrationFactor)
	}
	got.Name = "Cabin 2"
	got.Arrays = append(got.Arrays, model.Array{ID: "a2", Name: "South", CapacityW: 2000, TiltDeg: 20})
	if err := s.UpdatePlant(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, _ := s.GetPlant(ctx, "plant-1")
	if got2.Name != "Cabin 2" || len(got2.Arrays) != 2 {
		t.Fatalf("after update: %+v", got2)
	}
	if err := s.SetCalibrationFactor(ctx, "plant-1", 0.85); err != nil {
		t.Fatal(err)
	}
	got3, _ := s.GetPlant(ctx, "plant-1")
	if got3.CalibrationFactor != 0.85 {
		t.Fatalf("calibration = %v", got3.CalibrationFactor)
	}
}

func TestProfilePriorityAndZeroUpdate(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	base := model.LoadProfile{PowerPlantID: "plant-1", Name: "Base", Enabled: true}
	var ids []string
	for i := 0; i < 3; i++ {
		p := base
		p.Name = []string{"A", "B", "C"}[i]
		created, err := s.CreateProfile(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if created.Priority != i+1 {
			t.Fatalf("priority = %d, want %d", created.Priority, i+1)
		}
		ids = append(ids, created.ID)
	}
	list, err := s.ListProfiles(ctx, "plant-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 || list[0].Name != "C" {
		t.Fatalf("list order = %+v", list)
	}
	if err := s.ReorderProfiles(ctx, "plant-1", []string{ids[1], ids[2], ids[0]}); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListProfiles(ctx, "plant-1")
	for i, want := range []string{"B", "C", "A"} {
		if list[i].Name != want || list[i].Priority != 3-i {
			t.Fatalf("reordered[%d] = %s priority %d", i, list[i].Name, list[i].Priority)
		}
	}
	p := list[0]
	p.Enabled = false
	if err := s.UpdateProfile(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetProfile(ctx, p.ID)
	if got.Enabled {
		t.Fatal("enabled=false did not persist")
	}
	if err := s.DeleteProfile(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	list, _ = s.ListProfiles(ctx, "plant-1")
	if len(list) != 2 {
		t.Fatalf("after delete: %d profiles", len(list))
	}
}

func TestSnapshotsAndRollup(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 6, 21, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		ts := base.Add(time.Duration(i) * 15 * time.Minute)
		curt := i == 2
		snaps := []model.InverterSnapshot{{
			PluginInstanceID: "inv", Timestamp: ts, StateOfChargePct: 50, PVPowerW: 1000,
			LoadPowerW: 200, BatteryPowerW: 800, Curtailed: &curt,
		}}
		if err := s.InsertInverterSnapshots(ctx, snaps); err != nil {
			t.Fatal(err)
		}
	}
	// Duplicate insert is ignored.
	if err := s.InsertInverterSnapshots(ctx, []model.InverterSnapshot{{
		PluginInstanceID: "inv", Timestamp: base, StateOfChargePct: 99,
	}}); err != nil {
		t.Fatal(err)
	}
	latest, ok, err := s.LatestInverterSnapshot(ctx, "inv", base)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if latest.StateOfChargePct != 50 {
		t.Fatalf("duplicate was not ignored: %+v", latest)
	}
	if latest.Timestamp != base.Add(30*time.Minute) {
		t.Fatalf("latest = %v", latest.Timestamp)
	}

	plantSnap := model.PlantSnapshot{
		PowerPlantID: "plant-1", Timestamp: base, StateOfChargePct: 50,
		PVPowerW: 1000, LoadPowerW: 200, BatteryPowerW: 800,
	}
	if err := s.UpsertPlantSnapshot(ctx, plantSnap); err != nil {
		t.Fatal(err)
	}
	plantSnap.StateOfChargePct = 51
	if err := s.UpsertPlantSnapshot(ctx, plantSnap); err != nil {
		t.Fatal(err)
	}
	got, ok, _ := s.LatestPlantSnapshot(ctx, "plant-1")
	if !ok || got.StateOfChargePct != 51 {
		t.Fatalf("plant snapshot = %+v", got)
	}
	if err := s.RollupHour(ctx, "plant-1", base); err != nil {
		t.Fatal(err)
	}
	rows, err := s.PlantHourly(ctx, "plant-1", base.Add(-time.Hour), base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Samples != 1 || rows[0].PVAvgW != 1000 || rows[0].SOCAvgPct != 51 {
		t.Fatalf("hourly = %+v", rows)
	}
	if err := s.SetHourlyCalibration(ctx, "plant-1", base, 900, true); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.PlantHourly(ctx, "plant-1", base.Add(-time.Hour), base.Add(time.Hour))
	if rows[0].PVPredictedRawW == nil || *rows[0].PVPredictedRawW != 900 || rows[0].Curtailed == nil || !*rows[0].Curtailed {
		t.Fatalf("calibration row = %+v", rows[0])
	}
}

func TestWeatherForRangePrefersObservation(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 6, 21, 10, 0, 0, 0, time.UTC)
	mk := func(kind string, issued time.Time, ghi float64) model.WeatherSnapshot {
		return model.WeatherSnapshot{
			PowerPlantID: "plant-1", Kind: kind, IssuedAt: issued,
			PeriodStart: start, PeriodEnd: start.Add(time.Hour),
			Source: "test", Values: model.WeatherValues{GHI: ghi, Temperature: 20, WindSpeed: 1},
		}
	}
	if err := s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{
		mk("forecast", start.Add(-2*time.Hour), 100),
		mk("forecast", start.Add(-time.Hour), 200),
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.WeatherForRange(ctx, "plant-1", start, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Values.GHI != 200 {
		t.Fatalf("newest forecast = %+v", rows)
	}
	if err := s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{mk("observation", start.Add(time.Hour), 300)}); err != nil {
		t.Fatal(err)
	}
	rows, _ = s.WeatherForRange(ctx, "plant-1", start, start.Add(time.Hour))
	if len(rows) != 1 || rows[0].Kind != "observation" || rows[0].Values.GHI != 300 {
		t.Fatalf("observation preference = %+v", rows)
	}
	latest, ok, _ := s.LatestWeatherIssuedAt(ctx, "plant-1")
	if !ok || !latest.Equal(start.Add(time.Hour)) {
		t.Fatalf("latest issued = %v", latest)
	}
}

func TestForecastPredictionsAccuracy(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	f := model.Forecast{
		PowerPlantID: "plant-1", GeneratedAt: now,
		Steps:  []model.ForecastStep{{Time: now, StepHours: 1, PVPotentialW: 1000}},
		Events: []model.Event{{Type: "battery_empty", Time: now, LocalDay: "2026-06-21"}},
	}
	if err := s.SaveForecast(ctx, f); err != nil {
		t.Fatal(err)
	}
	f.Steps[0].PVPotentialW = 1100
	if err := s.SaveForecast(ctx, f); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetForecast(ctx, "plant-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Steps[0].PVPotentialW != 1100 || len(got.Events) != 1 {
		t.Fatalf("forecast = %+v", got)
	}

	hour := now.Truncate(time.Hour)
	if err := s.UpsertPVPredictions(ctx, "plant-1", now, map[time.Time]float64{hour: 900}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, "plant-1", hour); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: "plant-1", Timestamp: hour, StateOfChargePct: 50, PVPowerW: 800,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, "plant-1", hour); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Accuracy(ctx, "plant-1", hour.Add(-time.Hour), hour.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].PredictedW != 900 || rows[0].ActualW != 800 {
		t.Fatalf("accuracy = %+v", rows)
	}
}

// Backfilled hours have no day-ahead forecast. The accuracy view uses the PV
// model's retrospective estimate from measured weather and applies the learned
// calibration factor.
func TestAccuracyIncludesBackfilledHindcast(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	backfilledHour := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	liveHour := backfilledHour.Add(time.Hour)
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: "plant-1", Timestamp: backfilledHour, StateOfChargePct: 50,
		PVPowerW: 800, Backfilled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: "plant-1", Timestamp: liveHour, StateOfChargePct: 50,
		PVPowerW: 700,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, "plant-1", backfilledHour); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, "plant-1", liveHour); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHourlyCalibration(ctx, "plant-1", backfilledHour, 640, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetHourlyCalibration(ctx, "plant-1", liveHour, 700, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCalibrationFactor(ctx, "plant-1", 1.25); err != nil {
		t.Fatal(err)
	}
	from, to := backfilledHour, liveHour.Add(time.Hour)
	rows, err := s.Accuracy(ctx, "plant-1", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("accuracy rows = %+v, want only the backfilled hour", rows)
	}
	if rows[0].PredictedW != 800 || rows[0].ActualW != 800 || !rows[0].Backfilled {
		t.Fatalf("backfilled accuracy = %+v, want predicted 800", rows[0])
	}

	// A real forecast prediction still takes precedence for live hours.
	if err := s.UpsertPVPredictions(ctx, "plant-1", liveHour, map[time.Time]float64{liveHour: 900}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.Accuracy(ctx, "plant-1", from, to)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("accuracy rows = %+v, want both hours", rows)
	}
	if rows[1].PredictedW != 900 || rows[1].ActualW != 700 || rows[1].Backfilled {
		t.Fatalf("live accuracy = %+v, want predicted 900", rows[1])
	}
}

func TestProfileStateAndControlState(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateProfile(ctx, model.LoadProfile{PowerPlantID: "plant-1", Name: "A", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	power := 1000.0
	for i, running := range []bool{true, false, true} {
		at := t0.Add(time.Duration(i) * time.Hour)
		if err := s.InsertProfileState(ctx, ProfileStateEntry{
			ProfileID: created.ID, Time: at, Source: "engine", Running: running, PowerW: &power,
		}); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := s.ProfileStates(ctx, created.ID, "", t0.Add(90*time.Minute), t0.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Running || !entries[1].Running {
		t.Fatalf("entries = %+v", entries)
	}
	// The last row before the range is included.
	entries, _ = s.ProfileStates(ctx, created.ID, "engine", t0.Add(150*time.Minute), t0.Add(3*time.Hour))
	if len(entries) != 1 || entries[0].Time != t0.Add(2*time.Hour) {
		t.Fatalf("last-before range = %+v", entries)
	}

	cs := ControlState{ProfileID: created.ID, AppliedRunning: true, AppliedAt: t0, LastError: "x"}
	if err := s.UpsertControlState(ctx, cs); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetControlState(ctx, created.ID)
	if err != nil || !ok || !got.AppliedRunning || got.LastError != "x" {
		t.Fatalf("control state = %+v ok=%v err=%v", got, ok, err)
	}
	got.AppliedRunning = false
	got.ManualOverride = true
	override := true
	got.AppliedRunningAtOverride = &override
	got.LastError = ""
	if err := s.UpsertControlState(ctx, got); err != nil {
		t.Fatal(err)
	}
	got2, _, _ := s.GetControlState(ctx, created.ID)
	if got2.AppliedRunning || !got2.ManualOverride || got2.AppliedRunningAtOverride == nil || !*got2.AppliedRunningAtOverride {
		t.Fatalf("control state after update = %+v", got2)
	}
	if err := s.DeleteControlState(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.GetControlState(ctx, created.ID); ok {
		t.Fatal("control state not deleted")
	}
}

func TestAlertsAndDeliveries(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	a := model.Alert{
		ID: "al1", Key: "p|battery_empty||2026-06-21", PowerPlantID: "p",
		Type: "battery_empty", Severity: "critical", State: "active",
		Title: "Battery", Message: "empty", FirstSeenAt: now, LastSeenAt: now, ActivatedAt: now,
	}
	if err := s.UpsertAlert(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetAlertByKey(ctx, a.Key)
	if err != nil || !ok || got.ID != "al1" {
		t.Fatalf("alert = %+v ok=%v err=%v", got, ok, err)
	}
	a.State = "resolved"
	a.ResolvedAt = &now
	if err := s.UpsertAlert(ctx, a); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListAlerts(ctx, "p", "resolved", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}

	d := model.AlertDelivery{
		AlertID: "al1", PluginInstanceID: "i1", State: "active", Status: "pending",
		ActivatedAt: now, NextAttemptAt: now.Add(-time.Second),
	}
	if err := s.InsertDeliveryIfMissing(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertDeliveryIfMissing(ctx, d); err != nil {
		t.Fatal(err)
	}
	due, err := s.DueDeliveries(ctx, now)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %+v err=%v", due, err)
	}
	d.Status = "sent"
	sent := now
	d.SentAt = &sent
	if err := s.UpdateDelivery(ctx, d); err != nil {
		t.Fatal(err)
	}
	due, _ = s.DueDeliveries(ctx, now)
	if len(due) != 0 {
		t.Fatalf("still due: %+v", due)
	}
	deliveries, _ := s.ListDeliveries(ctx, "al1")
	if len(deliveries) != 1 || deliveries[0].Status != "sent" || deliveries[0].SentAt == nil {
		t.Fatalf("deliveries = %+v", deliveries)
	}
}

func TestDeletePlantCascades(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProfile(ctx, model.LoadProfile{PowerPlantID: "plant-1", Name: "A"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	_ = s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{PowerPlantID: "plant-1", Timestamp: now})
	_ = s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{{
		PowerPlantID: "plant-1", Kind: "forecast", IssuedAt: now,
		PeriodStart: now, PeriodEnd: now.Add(time.Hour), Values: model.WeatherValues{},
	}})
	_ = s.SaveForecast(ctx, model.Forecast{PowerPlantID: "plant-1", GeneratedAt: now})
	if _, err := s.CreateScenario(ctx, model.Scenario{PowerPlantID: "plant-1", Name: "Sc"}); err != nil {
		t.Fatal(err)
	}
	_ = s.UpsertAlert(ctx, model.Alert{
		ID: "al1", Key: "k", PowerPlantID: "plant-1", Type: "battery_empty",
		Severity: "critical", State: "active", FirstSeenAt: now, LastSeenAt: now, ActivatedAt: now,
	})
	_ = s.InsertDeliveryIfMissing(ctx, model.AlertDelivery{
		AlertID: "al1", PluginInstanceID: "i", State: "active", Status: "sent",
		ActivatedAt: now, NextAttemptAt: now,
	})
	if err := s.DeletePlant(ctx, "plant-1"); err != nil {
		t.Fatal(err)
	}
	var n int64
	s.DB().Model(&loadProfileRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("profiles not cascaded")
	}
	s.DB().Model(&plantSnapshotRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("snapshots not cascaded")
	}
	s.DB().Model(&weatherRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("weather not cascaded")
	}
	s.DB().Model(&forecastRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("forecast not cascaded")
	}
	s.DB().Model(&scenarioRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("scenarios not cascaded")
	}
	s.DB().Model(&alertRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("alerts not cascaded")
	}
	s.DB().Model(&alertDeliveryRecord{}).Count(&n)
	if n != 0 {
		t.Fatal("alert deliveries not cascaded")
	}
}

func TestRetention(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	old := now.AddDate(0, 0, -100)
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{PowerPlantID: "plant-1", Timestamp: old}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{PowerPlantID: "plant-1", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertWeatherSnapshots(ctx, []model.WeatherSnapshot{{
		PowerPlantID: "plant-1", Kind: "forecast", IssuedAt: old,
		PeriodStart: old, PeriodEnd: old.Add(time.Hour), Values: model.WeatherValues{},
	}}); err != nil {
		t.Fatal(err)
	}
	profile, err := s.CreateProfile(ctx, model.LoadProfile{PowerPlantID: "plant-1", Name: "P"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertProfileState(ctx, ProfileStateEntry{
		ProfileID: profile.ID, Time: old, Source: "engine", Running: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertAlert(ctx, model.Alert{
		ID: "old", Key: "old", PowerPlantID: "plant-1", Type: "battery_empty", Severity: "critical",
		State: "resolved", ResolvedAt: &old, FirstSeenAt: old, LastSeenAt: old, ActivatedAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertDeliveryIfMissing(ctx, model.AlertDelivery{
		AlertID: "old", PluginInstanceID: "i", State: "active", Status: "sent",
		ActivatedAt: old, NextAttemptAt: old,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ApplyRetention(ctx, now); err != nil {
		t.Fatal(err)
	}
	var n int64
	s.DB().Model(&plantSnapshotRecord{}).Count(&n)
	if n != 1 {
		t.Fatalf("plant snapshots = %d, want 1", n)
	}
	s.DB().Model(&weatherRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("weather forecasts = %d, want 0", n)
	}
	s.DB().Model(&profileStateRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("profile state = %d, want 0", n)
	}
	s.DB().Model(&alertRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("alerts = %d, want 0", n)
	}
	s.DB().Model(&alertDeliveryRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("deliveries = %d, want 0", n)
	}
}

func TestOAuthTokenRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePluginInstance(ctx, model.PluginInstance{
		ID: "i1", PluginName: "p", Type: "inverter", Name: "I", Config: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	expires := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
	connected := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	refreshed := connected.Add(30 * time.Minute)
	if err := s.SaveOAuthToken(ctx, OAuthToken{
		PluginInstanceID: "i1", TokenEnc: "enc1", Scope: "a b",
		ExpiresAt: &expires, ConnectedAt: connected, RefreshedAt: refreshed,
	}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetOAuthToken(ctx, "i1")
	if err != nil || !ok {
		t.Fatalf("get = %v, %v", ok, err)
	}
	if got.TokenEnc != "enc1" || got.Scope != "a b" {
		t.Fatalf("got %+v", got)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Fatalf("expires = %v", got.ExpiresAt)
	}
	if !got.ConnectedAt.Equal(connected) || !got.RefreshedAt.Equal(refreshed) {
		t.Fatalf("times = %v %v", got.ConnectedAt, got.RefreshedAt)
	}

	// A second save overwrites the row, and a nil ExpiresAt is stored as nil.
	connected2 := connected.Add(time.Hour)
	if err := s.SaveOAuthToken(ctx, OAuthToken{
		PluginInstanceID: "i1", TokenEnc: "enc2", Scope: "",
		ConnectedAt: connected2, RefreshedAt: connected2,
	}); err != nil {
		t.Fatal(err)
	}
	got2, ok, err := s.GetOAuthToken(ctx, "i1")
	if err != nil || !ok {
		t.Fatalf("get after overwrite = %v, %v", ok, err)
	}
	if got2.TokenEnc != "enc2" || got2.Scope != "" || got2.ExpiresAt != nil {
		t.Fatalf("after overwrite = %+v", got2)
	}
	var n int64
	if err := s.DB().Model(&pluginOAuthTokenRecord{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}

	if err := s.DeleteOAuthToken(ctx, "i1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetOAuthToken(ctx, "i1"); err != nil || ok {
		t.Fatalf("after delete = %v, %v", ok, err)
	}
	if err := s.DeleteOAuthToken(ctx, "i1"); err != nil {
		t.Fatalf("second delete = %v", err)
	}
}

func TestOAuthTokenCascade(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePluginInstance(ctx, model.PluginInstance{
		ID: "i1", PluginName: "p", Type: "inverter", Name: "I", Config: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SaveOAuthToken(ctx, OAuthToken{
		PluginInstanceID: "i1", TokenEnc: "enc", ConnectedAt: now, RefreshedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePluginInstance(ctx, "i1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetOAuthToken(ctx, "i1"); err != nil || ok {
		t.Fatalf("after cascade = %v, %v; want no row (foreign keys / cascade not working)", ok, err)
	}
}

func floatPointer(v float64) *float64 { return &v }

func TestScenarioRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}

	sc := model.Scenario{
		PowerPlantID: "plant-1",
		Name:         "Hot tub night",
		Loads: []model.ScenarioLoad{
			{Kind: model.ScenarioLoadFixed, Name: "Hot tub heat", Day: 0, Start: "17:00", End: "23:00", PowerW: floatPointer(800)},
			{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", EnergyWh: floatPointer(50000), ProfileID: "p1"},
		},
	}
	created, err := s.CreateScenario(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Activation != nil || created.FinishedAt != nil {
		t.Fatalf("created scenario = %+v", created)
	}
	got, err := s.GetScenario(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != sc.Name || len(got.Loads) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got.Loads[0].PowerW == nil || *got.Loads[0].PowerW != 800 || got.Loads[0].EnergyWh != nil {
		t.Fatalf("fixed load = %+v", got.Loads[0])
	}
	if got.Loads[1].EnergyWh == nil || *got.Loads[1].EnergyWh != 50000 || got.Loads[1].PowerW != nil {
		t.Fatalf("profile load = %+v", got.Loads[1])
	}
	if got.Activation != nil || got.FinishedAt != nil {
		t.Fatalf("activation/finished = %+v / %v", got.Activation, got.FinishedAt)
	}

	createdAt := got.CreatedAt
	got.Name = "Renamed"
	got.Loads = []model.ScenarioLoad{
		{Kind: model.ScenarioLoadFixed, Name: "Dryer", Day: 0, Start: "14:00", End: "16:00", EnergyWh: floatPointer(5000)},
	}
	if err := s.UpdateScenario(ctx, got); err != nil {
		t.Fatal(err)
	}
	updated, err := s.GetScenario(ctx, got.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "Renamed" || len(updated.Loads) != 1 || !updated.CreatedAt.Equal(createdAt) {
		t.Fatalf("updated = %+v", updated)
	}

	// Case-insensitive name order, then ID.
	var ids []string
	for _, name := range []string{"b", "A", "c"} {
		sc, err := s.CreateScenario(ctx, model.Scenario{PowerPlantID: "plant-1", Name: name})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sc.ID)
	}
	list, err := s.ListScenarios(ctx, "plant-1")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, sc := range list {
		names = append(names, sc.Name)
	}
	if len(names) != 4 || names[0] != "A" || names[1] != "b" || names[2] != "c" || names[3] != "Renamed" {
		t.Fatalf("list order = %v", names)
	}

	// A stored forecast without a scenarios key reads back as an empty slice.
	if err := s.SaveForecast(ctx, model.Forecast{PowerPlantID: "plant-1", GeneratedAt: time.Now().UTC(), Scenarios: nil}); err != nil {
		t.Fatal(err)
	}
	f, err := s.GetForecast(ctx, "plant-1")
	if err != nil {
		t.Fatal(err)
	}
	if f.Scenarios == nil || len(f.Scenarios) != 0 {
		t.Fatalf("scenarios = %#v", f.Scenarios)
	}

	// ScenariosUsingProfile finds only profile loads for the given profile.
	using, err := s.ScenariosUsingProfile(ctx, "plant-1", "p1")
	if err != nil || len(using) != 0 {
		t.Fatalf("using before update = %+v, %v", using, err)
	}
	got, _ = s.GetScenario(ctx, updated.ID)
	got.Loads = []model.ScenarioLoad{
		{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", EnergyWh: floatPointer(1000), ProfileID: "p1"},
	}
	if err := s.UpdateScenario(ctx, got); err != nil {
		t.Fatal(err)
	}
	using, err = s.ScenariosUsingProfile(ctx, "plant-1", "p1")
	if err != nil || len(using) != 1 || using[0].ID != got.ID {
		t.Fatalf("using = %+v, %v", using, err)
	}

	if err := s.DeleteScenario(ctx, got.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetScenario(ctx, got.ID); err != ErrNotFound {
		t.Fatalf("after delete = %v, want ErrNotFound", err)
	}
	if err := s.DeleteScenario(ctx, got.ID); err != ErrNotFound {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestScenarioActivation(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	if err := s.CreatePlant(ctx, testPlant()); err != nil {
		t.Fatal(err)
	}
	a, err := s.CreateScenario(ctx, model.Scenario{PowerPlantID: "plant-1", Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateScenario(ctx, model.Scenario{PowerPlantID: "plant-1", Name: "B"}); err != nil {
		t.Fatal(err)
	}

	t1 := time.Now().UTC().Truncate(time.Millisecond)
	if err := s.SetScenarioActivation(ctx, a.ID, &model.ScenarioActivation{StartDay: "2026-12-09", ActivatedAt: t1}, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetScenario(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Activation == nil || got.Activation.StartDay != "2026-12-09" || !got.Activation.ActivatedAt.Equal(t1) {
		t.Fatalf("activation = %+v", got.Activation)
	}
	active, err := s.ActiveScenarios(ctx, "plant-1")
	if err != nil || len(active) != 1 || active[0].ID != a.ID {
		t.Fatalf("active = %+v, %v", active, err)
	}

	t2 := t1.Add(time.Hour)
	if err := s.SetScenarioActivation(ctx, a.ID, nil, &t2); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetScenario(ctx, a.ID)
	if got.Activation != nil || got.FinishedAt == nil || !got.FinishedAt.Equal(t2) {
		t.Fatalf("after deactivate = %+v / %v", got.Activation, got.FinishedAt)
	}
	active, err = s.ActiveScenarios(ctx, "plant-1")
	if err != nil || len(active) != 0 {
		t.Fatalf("active after deactivate = %+v, %v", active, err)
	}

	if err := s.SetScenarioActivation(ctx, a.ID, &model.ScenarioActivation{StartDay: "2026-12-10", ActivatedAt: t2}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetScenario(ctx, a.ID)
	if got.Activation == nil || got.FinishedAt != nil {
		t.Fatalf("after reactivate = %+v / %v", got.Activation, got.FinishedAt)
	}
}
