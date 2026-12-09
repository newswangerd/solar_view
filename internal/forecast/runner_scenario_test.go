package forecast

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/baseload"
	"solarview/internal/model"
	"solarview/internal/store"
)

type runnerScenarioEnv struct {
	store *store.Store
	run   *Runner
	plant model.PowerPlant
	now   time.Time
}

func newRunnerScenarioEnv(t *testing.T) runnerScenarioEnv {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	plant := testPlant()
	plant.DefaultBaseLoadW = 0
	if err := s.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}

	now := utc("2026-06-21T12:30:00Z")
	t0 := now.Truncate(time.Hour)
	if err := s.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: plant.ID, Timestamp: now.Add(-time.Minute), StateOfChargePct: 80,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertWeatherSnapshots(ctx, hourlyWeather(t0.Add(-time.Hour), 48, nil, nil)); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	r := NewRunner(s, baseload.NewCache(s), nil, nil, log)
	r.Now = func() time.Time { return now }
	return runnerScenarioEnv{store: s, run: r, plant: plant, now: now}
}

func (e runnerScenarioEnv) createEV(t *testing.T, startAt time.Time) model.LoadProfile {
	t.Helper()
	p, err := e.store.CreateProfile(context.Background(), model.LoadProfile{
		PowerPlantID: e.plant.ID, Name: "EV", Enabled: true, Flexible: true,
		PowerExpression: "2000", Config: map[string]any{},
		Scenario: &model.ScenarioSettings{StartAt: startAt, EnergyWh: ptr(5000)},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunnerScenarioProgressCarriesOver(t *testing.T) {
	ctx := context.Background()
	e := newRunnerScenarioEnv(t)
	ev := e.createEV(t, utc("2026-06-21T10:00:00Z"))
	power := 2000.0
	if err := e.store.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: ev.ID, Time: utc("2026-06-21T10:00:00Z"), Source: "engine", Running: true, PowerW: &power,
	}); err != nil {
		t.Fatal(err)
	}

	f, err := e.run.RunNow(ctx, e.plant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := f.Steps[0].Profiles[ev.ID]; d.PowerW != 1000 || !d.Running {
		t.Fatalf("step 0 = %+v, want running 1000", d)
	}
	if len(f.Scenarios) != 1 {
		t.Fatalf("scenarios = %+v", f.Scenarios)
	}
	st := f.Scenarios[0]
	if st.DeliveredWh != 5000 {
		t.Fatalf("delivered = %v, want 5000", st.DeliveredWh)
	}
	if st.FinishedAt == nil || !st.FinishedAt.Equal(utc("2026-06-21T13:00:00Z")) {
		t.Fatalf("finished at = %v, want 13:00", st.FinishedAt)
	}
}

func TestRunnerScenarioFinishedBeforeT0(t *testing.T) {
	ctx := context.Background()
	e := newRunnerScenarioEnv(t)
	ev := e.createEV(t, utc("2026-06-21T09:00:00Z"))
	power := 2000.0
	if err := e.store.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: ev.ID, Time: utc("2026-06-21T09:00:00Z"), Source: "engine", Running: true, PowerW: &power,
	}); err != nil {
		t.Fatal(err)
	}

	f, err := e.run.RunNow(ctx, e.plant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := f.Steps[0].Profiles[ev.ID]; d.Running || d.Reason != model.ReasonScenarioFinished {
		t.Fatalf("step 0 = %+v, want scenario_finished", d)
	}
	if len(f.Scenarios) != 1 || !f.Scenarios[0].Finished || f.Scenarios[0].FinishedAt != nil {
		t.Fatalf("scenarios = %+v", f.Scenarios)
	}

	rows, err := e.store.ProfileStates(ctx, ev.ID, "engine", e.now.Add(-24*time.Hour), e.now.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[len(rows)-1].Running {
		t.Fatalf("latest engine rows = %+v, want the last one off", rows)
	}
}
