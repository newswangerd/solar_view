package baseload

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

func setup(t *testing.T) (*store.Store, model.PowerPlant) {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := model.PowerPlant{
		ID: "p", Name: "Cabin", TimeZone: "UTC",
		DefaultBaseLoadW: 300,
		Polling:          model.PollingSettings{InverterSeconds: 3600, WeatherSeconds: 3600},
	}
	if err := s.CreatePlant(ctx, p); err != nil {
		t.Fatal(err)
	}
	return s, p
}

func insertHour(t *testing.T, s *store.Store, plantID string, hour time.Time, load float64) {
	t.Helper()
	ctx := context.Background()
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: plantID, Timestamp: hour, StateOfChargePct: 50,
		PVPowerW: 0, LoadPowerW: load,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RollupHour(ctx, plantID, hour); err != nil {
		t.Fatal(err)
	}
}

func TestLearnAndDefault(t *testing.T) {
	ctx := context.Background()
	s, plant := setup(t)
	now := time.Now().UTC().Truncate(time.Hour)
	// Only two days of data: every hour must use the default.
	for i := 0; i < 48; i++ {
		insertHour(t, s, plant.ID, now.Add(-time.Duration(i)*time.Hour), 500)
	}
	r, err := Compute(ctx, s, plant, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	for h := 0; h < 24; h++ {
		if r.Source[h] != SourceDefault || r.HourW[h] != 300 {
			t.Fatalf("hour %d = %v %v", h, r.Source[h], r.HourW[h])
		}
	}

	// Fourteen days: learned 500 for every hour.
	for i := 48; i < 14*24; i++ {
		insertHour(t, s, plant.ID, now.Add(-time.Duration(i)*time.Hour), 500)
	}
	r, err = Compute(ctx, s, plant, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	for h := 0; h < 24; h++ {
		if r.Source[h] != SourceLearned || r.HourW[h] != 500 {
			t.Fatalf("hour %d = %v %v, want learned 500", h, r.Source[h], r.HourW[h])
		}
	}
}

func TestControlledProfileSubtracted(t *testing.T) {
	ctx := context.Background()
	s, plant := setup(t)
	now := time.Now().UTC().Truncate(time.Hour)
	var target time.Time
	for i := 0; i < 14*24; i++ {
		hour := now.Add(-time.Duration(i) * time.Hour)
		load := 500.0
		if i == 5 {
			target = hour
			load = 1000
		}
		insertHour(t, s, plant.ID, hour, load)
	}
	profile, err := s.CreateProfile(ctx, model.LoadProfile{
		PowerPlantID: plant.ID, Name: "Controlled", Enabled: true,
		LoadControllerInstanceID: "ctrl",
	})
	if err != nil {
		t.Fatal(err)
	}
	power := 1000.0
	if err := s.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: profile.ID, Time: target, Source: "controller", Running: true, PowerW: &power,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: profile.ID, Time: target.Add(30 * time.Minute), Source: "controller", Running: false,
	}); err != nil {
		t.Fatal(err)
	}
	profiles, _ := s.ListProfiles(ctx, plant.ID)
	r, err := Compute(ctx, s, plant, profiles, now)
	if err != nil {
		t.Fatal(err)
	}
	h := target.Hour()
	if r.HourW[h] != 500 || r.Source[h] != SourceLearned {
		t.Fatalf("target hour = %v %v, want learned 500", r.HourW[h], r.Source[h])
	}
}

func TestIntegrate(t *testing.T) {
	start := time.Date(2026, 6, 21, 10, 0, 0, 0, time.UTC)
	power := 1000.0
	rows := []store.ProfileStateEntry{
		{ProfileID: "p", Time: start, Source: "controller", Running: true, PowerW: &power},
		{ProfileID: "p", Time: start.Add(15 * time.Minute), Source: "controller", Running: false},
		{ProfileID: "p", Time: start.Add(30 * time.Minute), Source: "controller", Running: true, PowerW: &power},
	}
	wh := Integrate(rows, nil, start, start.Add(time.Hour))
	// on 0-15, off 15-30, on 30-60 = 45 minutes at 1000 W = 750 Wh.
	if wh != 750 {
		t.Fatalf("integrate = %v, want 750", wh)
	}
	// A controller row with nil power falls back to the latest engine power.
	enginePower := 400.0
	engine := []store.ProfileStateEntry{
		{ProfileID: "p", Time: start.Add(-time.Hour), Source: "engine", Running: true, PowerW: &enginePower},
	}
	rows = []store.ProfileStateEntry{
		{ProfileID: "p", Time: start, Source: "controller", Running: true},
	}
	if got := Integrate(rows, engine, start, start.Add(time.Hour)); got != 400 {
		t.Fatalf("fallback integrate = %v, want 400", got)
	}
}

func TestResultFromProfile(t *testing.T) {
	plant := model.PowerPlant{ID: "p", TimeZone: "UTC"}
	profiles := []model.LoadProfile{{
		ID: "b", Enabled: true, Builtin: "constant-base-load",
		Config: map[string]any{"power_w": 250.0},
	}}
	hours, ok, err := ResultFromProfile(plant, profiles)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	for h, w := range hours {
		if w != 250 {
			t.Fatalf("hour %d = %v", h, w)
		}
	}
}
