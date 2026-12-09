package forecast

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/baseload"
	"solarview/internal/model"
	"solarview/internal/store"
)

type scenarioEnv struct {
	store *store.Store
	run   *Runner
	plant model.PowerPlant
	ev    model.LoadProfile
	now   time.Time
}

func newScenarioEnv(t *testing.T) scenarioEnv {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	plant := testPlant()
	if err := s.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	ev, err := s.CreateProfile(ctx, model.LoadProfile{
		PowerPlantID: plant.ID, Name: "EV", Enabled: false, Flexible: true,
		PowerExpression: "2000", Config: map[string]any{},
	})
	if err != nil {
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
	return scenarioEnv{store: s, run: r, plant: plant, ev: ev, now: now}
}

func (e scenarioEnv) createScenario(t *testing.T, name string, loads []model.ScenarioLoad) model.Scenario {
	t.Helper()
	sc, err := e.store.CreateScenario(context.Background(), model.Scenario{
		PowerPlantID: e.plant.ID, Name: name, Loads: loads,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func (e scenarioEnv) activate(t *testing.T, id, startDay string) {
	t.Helper()
	a := &model.ScenarioActivation{StartDay: startDay, ActivatedAt: e.now}
	if err := e.store.SetScenarioActivation(context.Background(), id, a, nil); err != nil {
		t.Fatal(err)
	}
}

func fixedScenarioLoad(day int, start, end string, powerW float64) model.ScenarioLoad {
	return model.ScenarioLoad{
		Kind: model.ScenarioLoadFixed, Name: "fixed", Day: day, Start: start, End: end, PowerW: ptr(powerW),
	}
}

func profileScenarioLoad(day int, start, profileID string, energyWh float64) model.ScenarioLoad {
	return model.ScenarioLoad{
		Kind: model.ScenarioLoadProfile, Name: "run", Day: day, Start: start,
		EnergyWh: ptr(energyWh), ProfileID: profileID,
	}
}

func TestRunnerScenarioProgressCarriesOver(t *testing.T) {
	ctx := context.Background()
	e := newScenarioEnv(t)
	sc := e.createScenario(t, "EV full", []model.ScenarioLoad{
		profileScenarioLoad(0, "10:00", e.ev.ID, 5000),
	})
	e.activate(t, sc.ID, "2026-06-21")
	power := 2000.0
	if err := e.store.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: e.ev.ID, Time: utc("2026-06-21T10:00:00Z"), Source: "engine", Running: true, PowerW: &power,
	}); err != nil {
		t.Fatal(err)
	}

	f, err := e.run.RunNow(ctx, e.plant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Steps) == 0 {
		t.Fatal("no steps")
	}
	if d := f.Steps[0].Profiles[e.ev.ID]; d.PowerW != 1000 || !d.Running {
		t.Fatalf("step 0 = %+v, want running 1000", d)
	}
	if len(f.Scenarios) != 1 || f.Scenarios[0].DeliveredWh != 5000 || !f.Scenarios[0].Completed {
		t.Fatalf("scenarios = %+v", f.Scenarios)
	}
	got, err := e.store.GetScenario(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Activation == nil {
		t.Fatal("scenario was not still active")
	}
}

func TestRunnerScenarioFinishedRunDeactivates(t *testing.T) {
	ctx := context.Background()
	e := newScenarioEnv(t)
	sc := e.createScenario(t, "EV full", []model.ScenarioLoad{
		profileScenarioLoad(0, "09:00", e.ev.ID, 5000),
	})
	e.activate(t, sc.ID, "2026-06-21")
	power := 2000.0
	if err := e.store.InsertProfileState(ctx, store.ProfileStateEntry{
		ProfileID: e.ev.ID, Time: utc("2026-06-21T09:00:00Z"), Source: "engine", Running: true, PowerW: &power,
	}); err != nil {
		t.Fatal(err)
	}

	f, err := e.run.RunNow(ctx, e.plant.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Scenarios) != 0 {
		t.Fatalf("scenarios = %+v", f.Scenarios)
	}
	if _, ok := f.Steps[0].Profiles[e.ev.ID]; ok {
		t.Fatal("finished scenario's profile should not be in the forecast")
	}
	got, err := e.store.GetScenario(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Activation != nil || got.FinishedAt == nil || !got.FinishedAt.Equal(e.now) {
		t.Fatalf("activation/finished = %+v / %v", got.Activation, got.FinishedAt)
	}
	rows, err := e.store.ProfileStates(ctx, e.ev.ID, "engine", e.now.Add(-24*time.Hour), e.now.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[len(rows)-1].Running {
		t.Fatalf("latest engine rows = %+v", rows)
	}
}

func TestRunnerScenarioFixedBlockInPastFinishes(t *testing.T) {
	ctx := context.Background()
	e := newScenarioEnv(t)
	sc := e.createScenario(t, "Dryer", []model.ScenarioLoad{
		fixedScenarioLoad(0, "08:00", "09:00", 1000),
	})
	e.activate(t, sc.ID, "2026-06-21")

	if _, err := e.run.RunNow(ctx, e.plant.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.store.GetScenario(ctx, sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Activation != nil || got.FinishedAt == nil {
		t.Fatalf("activation/finished = %+v / %v", got.Activation, got.FinishedAt)
	}
}

func TestRunnerScenarioSimulateWritesNothing(t *testing.T) {
	ctx := context.Background()
	e := newScenarioEnv(t)
	sc := e.createScenario(t, "Hot tub", []model.ScenarioLoad{
		fixedScenarioLoad(0, "13:00", "15:00", 2000),
	})

	sim, err := e.run.Simulate(ctx, e.plant.ID, sc, "2026-06-21")
	if err != nil {
		t.Fatal(err)
	}
	if sim.Baseline.Steps[1].ScenarioLoadW != 0 {
		t.Fatalf("baseline step 1 scenario load = %v", sim.Baseline.Steps[1].ScenarioLoadW)
	}
	if sim.Scenario.Steps[1].ScenarioLoadW != 2000 {
		t.Fatalf("scenario step 1 scenario load = %v", sim.Scenario.Steps[1].ScenarioLoadW)
	}
	if !(sim.Comparison.Scenario.MinSOCPct < sim.Comparison.Baseline.MinSOCPct) {
		t.Fatalf("min SOC: scenario %v, baseline %v",
			sim.Comparison.Scenario.MinSOCPct, sim.Comparison.Baseline.MinSOCPct)
	}
	if _, err := e.store.GetForecast(ctx, e.plant.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("GetForecast = %v, want ErrNotFound", err)
	}
	rows, err := e.store.ProfileStates(ctx, e.ev.ID, "", e.now.Add(-24*time.Hour), e.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("profile state log = %+v, want empty", rows)
	}
}
