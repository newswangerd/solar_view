package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"solarview/internal/model"
)

func f64p(v float64) *float64 { return &v }

func scenarioTestEnv(t *testing.T) (*testEnv, model.PowerPlant, model.LoadProfile, model.LoadProfile) {
	t.Helper()
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	plant := model.PowerPlant{
		ID: "plant-1", Name: "Cabin", TimeZone: "UTC",
		Arrays:            []model.Array{{ID: "a1", Name: "Roof", CapacityW: 1000, TiltDeg: 30, AzimuthDeg: 180}},
		Battery:           model.Battery{CapacityWh: 10000, ReservePct: 10, MaxChargeW: 3000, MaxDischargeW: 3000, RoundTripEfficiencyPct: 100},
		Inverter:          model.Inverter{MaxOutputW: 5000},
		CalibrationFactor: 1,
		Forecast:          model.ForecastSettings{HorizonHours: 24, StepMinutes: 60, StaleAfterMinutes: 15},
		Polling:           model.PollingSettings{InverterSeconds: 60, WeatherSeconds: 3600},
	}
	if err := e.srv.Store.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	ev, err := e.srv.Store.CreateProfile(ctx, model.LoadProfile{
		PowerPlantID: plant.ID, Name: "EV", Enabled: false, Flexible: true,
		PowerExpression: "2000", Config: map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	base, err := e.srv.Store.CreateProfile(ctx, model.LoadProfile{
		PowerPlantID: plant.ID, Name: "Base", Builtin: "constant-base-load",
		Config: map[string]any{"power_w": 300},
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, plant, ev, base
}

func hotTubScenario() model.Scenario {
	return model.Scenario{
		Name: "Hot tub night",
		Loads: []model.ScenarioLoad{
			{Kind: model.ScenarioLoadFixed, Name: "Hot tub heat", Day: 0, Start: "17:00", End: "23:00", PowerW: f64p(800)},
			{Kind: model.ScenarioLoadFixed, Name: "Hot tub refill", Day: 1, Start: "09:00", End: "10:30", PowerW: f64p(3000)},
		},
	}
}

func errorFields(t *testing.T, raw string) (string, map[string]string) {
	t.Helper()
	var body struct {
		Error struct {
			Code   string            `json:"code"`
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("bad error body %q: %v", raw, err)
	}
	return body.Error.Code, body.Error.Fields
}

func TestScenarioCRUD(t *testing.T) {
	e, _, ev, base := scenarioTestEnv(t)

	res, raw := e.do("POST", "/api/power-plants/plant-1/scenarios", hotTubScenario())
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", res.StatusCode, raw)
	}
	var created model.Scenario
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Activation != nil || created.FinishedAt != nil {
		t.Fatalf("created = %+v", created)
	}
	res, raw = e.do("GET", "/api/power-plants/plant-1/scenarios", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list = %d %s", res.StatusCode, raw)
	}
	var list []model.Scenario
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != created.ID || list[0].Activation != nil {
		t.Fatalf("list = %+v", list)
	}

	dup := hotTubScenario()
	dup.Name = "HOT TUB NIGHT"
	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", dup)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("duplicate name = %d %s", res.StatusCode, raw)
	}
	if _, fields := errorFields(t, raw); fields["name"] == "" {
		t.Fatalf("duplicate name fields = %v", fields)
	}

	both := hotTubScenario()
	both.Loads[0].EnergyWh = f64p(1000)
	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", both)
	if _, fields := errorFields(t, raw); res.StatusCode != http.StatusBadRequest || fields["loads[0].power_w"] == "" {
		t.Fatalf("both set = %d %s", res.StatusCode, raw)
	}

	unknown := model.Scenario{Name: "Unknown", Loads: []model.ScenarioLoad{
		{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", ProfileID: "nope", EnergyWh: f64p(5000)},
	}}
	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", unknown)
	if _, fields := errorFields(t, raw); res.StatusCode != http.StatusBadRequest || fields["loads[0].profile_id"] != "does not exist" {
		t.Fatalf("unknown profile = %d %s", res.StatusCode, raw)
	}

	builtin := model.Scenario{Name: "Builtin", Loads: []model.ScenarioLoad{
		{Kind: model.ScenarioLoadProfile, Name: "Base", Day: 0, Start: "14:00", ProfileID: base.ID, EnergyWh: f64p(5000)},
	}}
	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", builtin)
	if _, fields := errorFields(t, raw); res.StatusCode != http.StatusBadRequest || fields["loads[0].profile_id"] != "must be a regular load profile" {
		t.Fatalf("built-in profile = %d %s", res.StatusCode, raw)
	}

	evScenario := model.Scenario{Name: "EV full", Loads: []model.ScenarioLoad{
		{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", ProfileID: ev.ID, EnergyWh: f64p(5000)},
	}}
	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", &evScenario)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("EV scenario = %d %s", res.StatusCode, raw)
	}

	// Editing an inactive scenario works, and the stored values change.
	res, raw = e.do("GET", "/api/scenarios/"+created.ID, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get = %d %s", res.StatusCode, raw)
	}
	edit := hotTubScenario()
	edit.Name = "Dryer"
	edit.Loads = []model.ScenarioLoad{
		{Kind: model.ScenarioLoadFixed, Name: "Dryer", Day: 0, Start: "14:00", End: "16:00", EnergyWh: f64p(5000)},
	}
	res, raw = e.do("PUT", "/api/scenarios/"+created.ID, edit)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update = %d %s", res.StatusCode, raw)
	}
	var updated model.Scenario
	_ = json.Unmarshal([]byte(raw), &updated)
	if updated.Name != "Dryer" || len(updated.Loads) != 1 || updated.Loads[0].EnergyWh == nil {
		t.Fatalf("updated = %+v", updated)
	}
	res, _ = e.do("GET", "/api/scenarios/unknown", nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown get = %d", res.StatusCode)
	}
}

func TestProfileDeleteInUseByScenario(t *testing.T) {
	e, _, ev, _ := scenarioTestEnv(t)
	scenario := model.Scenario{Name: "EV full", Loads: []model.ScenarioLoad{
		{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", ProfileID: ev.ID, EnergyWh: f64p(5000)},
	}}
	res, raw := e.do("POST", "/api/power-plants/plant-1/scenarios", scenario)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", res.StatusCode, raw)
	}

	res, raw = e.do("DELETE", "/api/load-profiles/"+ev.ID, nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("delete profile = %d %s", res.StatusCode, raw)
	}
	code, fields := errorFields(t, raw)
	if code != "in_use" || fields["references"] != "scenario:EV full" {
		t.Fatalf("code = %q, fields = %v", code, fields)
	}
	if _, err := e.srv.Store.GetProfile(context.Background(), ev.ID); err != nil {
		t.Fatalf("profile was deleted: %v", err)
	}
}

func seedSnapshotAndWeather(t *testing.T, e *testEnv, plantID string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	t0 := now.Truncate(time.Hour)
	if err := e.srv.Store.UpsertPlantSnapshot(ctx, model.PlantSnapshot{
		PowerPlantID: plantID, Timestamp: now.Add(-time.Minute), StateOfChargePct: 80,
	}); err != nil {
		t.Fatal(err)
	}
	weather := make([]model.WeatherSnapshot, 0, 48)
	for i := 0; i < 48; i++ {
		start := t0.Add(time.Duration(i-1) * time.Hour)
		weather = append(weather, model.WeatherSnapshot{
			PowerPlantID: plantID, Kind: model.WeatherKindForecast, Source: "test",
			IssuedAt: t0.Add(-2 * time.Hour), PeriodStart: start, PeriodEnd: start.Add(time.Hour),
			Values: model.WeatherValues{},
		})
	}
	if err := e.srv.Store.UpsertWeatherSnapshots(ctx, weather); err != nil {
		t.Fatal(err)
	}
}

func TestScenarioSimulateAndActivate(t *testing.T) {
	e, _, ev, _ := scenarioTestEnv(t)
	evScenario := func(name string) model.Scenario {
		return model.Scenario{Name: name, Loads: []model.ScenarioLoad{
			{Kind: model.ScenarioLoadProfile, Name: "EV", Day: 0, Start: "14:00", ProfileID: ev.ID, EnergyWh: f64p(5000)},
		}}
	}
	res, raw := e.do("POST", "/api/power-plants/plant-1/scenarios", evScenario("EV full"))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", res.StatusCode, raw)
	}
	var sc model.Scenario
	if err := json.Unmarshal([]byte(raw), &sc); err != nil {
		t.Fatal(err)
	}
	path := "/api/scenarios/" + sc.ID

	res, raw = e.do("POST", path+"/simulate", nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("simulate without snapshot = %d %s", res.StatusCode, raw)
	}
	if code, _ := errorFields(t, raw); code != "no_data" {
		t.Fatalf("simulate without snapshot code = %q", code)
	}

	seedSnapshotAndWeather(t, e, "plant-1")

	res, raw = e.do("POST", path+"/simulate", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("simulate = %d %s", res.StatusCode, raw)
	}
	var sim model.ScenarioSimulation
	if err := json.Unmarshal([]byte(raw), &sim); err != nil {
		t.Fatal(err)
	}
	if len(sim.Scenario.Scenarios) != 1 {
		t.Fatalf("scenario results = %+v", sim.Scenario.Scenarios)
	}
	if sim.Baseline.Scenarios == nil || len(sim.Baseline.Scenarios) != 0 {
		t.Fatalf("baseline results = %#v", sim.Baseline.Scenarios)
	}
	if sim.Comparison.NewEvents == nil {
		t.Fatal("new_events is null")
	}

	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")
	for _, day := range []string{yesterday, "2026-02-30"} {
		res, raw = e.do("POST", path+"/simulate", map[string]string{"start_day": day})
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("start_day %q = %d %s", day, res.StatusCode, raw)
		}
		if _, fields := errorFields(t, raw); fields["start_day"] == "" {
			t.Fatalf("start_day %q fields = %v", day, fields)
		}
	}

	res, raw = e.do("POST", path+"/activate", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("activate = %d %s", res.StatusCode, raw)
	}
	var activated model.Scenario
	if err := json.Unmarshal([]byte(raw), &activated); err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	if activated.Activation == nil || activated.Activation.StartDay != today {
		t.Fatalf("activation = %+v, want start day %s", activated.Activation, today)
	}

	res, _ = e.do("POST", path+"/activate", nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("second activate = %d", res.StatusCode)
	}
	res, _ = e.do("PUT", path, evScenario("EV full"))
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("update while active = %d", res.StatusCode)
	}
	res, _ = e.do("POST", path+"/simulate", nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("simulate while active = %d", res.StatusCode)
	}

	res, raw = e.do("POST", "/api/power-plants/plant-1/scenarios", evScenario("EV backup"))
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create second = %d %s", res.StatusCode, raw)
	}
	var second model.Scenario
	if err := json.Unmarshal([]byte(raw), &second); err != nil {
		t.Fatal(err)
	}
	res, raw = e.do("POST", "/api/scenarios/"+second.ID+"/activate", nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("conflicting activate = %d %s", res.StatusCode, raw)
	}
	if code, _ := errorFields(t, raw); code != "conflict" {
		t.Fatalf("conflict code = %q", code)
	}
	var errBody struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(raw), &errBody)
	if !strings.Contains(errBody.Error.Message, "EV") || !strings.Contains(errBody.Error.Message, "EV full") {
		t.Fatalf("conflict message = %q", errBody.Error.Message)
	}

	res, raw = e.do("POST", path+"/deactivate", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("deactivate = %d %s", res.StatusCode, raw)
	}
	var deactivated model.Scenario
	_ = json.Unmarshal([]byte(raw), &deactivated)
	if deactivated.Activation != nil {
		t.Fatalf("deactivate returned activation = %+v", deactivated.Activation)
	}
	res, _ = e.do("POST", path+"/deactivate", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("second deactivate = %d", res.StatusCode)
	}

	res, _ = e.do("DELETE", "/api/scenarios/"+second.ID, nil)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d", res.StatusCode)
	}
	res, _ = e.do("GET", "/api/scenarios/"+second.ID, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("get deleted = %d", res.StatusCode)
	}
}
