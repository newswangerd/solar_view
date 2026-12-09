package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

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
