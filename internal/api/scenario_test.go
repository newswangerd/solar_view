package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"solarview/internal/model"
)

func scenarioProfileFields(t *testing.T, raw string) map[string]string {
	t.Helper()
	var body struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("bad error body %q: %v", raw, err)
	}
	return body.Error.Fields
}

func TestScenarioProfileAPI(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	if err := e.srv.Store.CreatePlant(ctx, model.PowerPlant{ID: "p1", Name: "Cabin", TimeZone: "UTC"}); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 12, 9, 17, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 10, 10, 30, 0, 0, time.UTC)
	validScenario := map[string]any{
		"start_at":  start.Format(time.RFC3339),
		"end_at":    end.Format(time.RFC3339),
		"energy_wh": nil,
	}
	body := map[string]any{
		"name":             "EV",
		"enabled":          true,
		"power_expression": "2000",
		"scenario":         validScenario,
	}
	res, raw := e.do("POST", "/api/power-plants/p1/load-profiles", body)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", res.StatusCode, raw)
	}
	var created model.LoadProfile
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}

	res, raw = e.do("GET", "/api/load-profiles/"+created.ID, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get = %d %s", res.StatusCode, raw)
	}
	var got model.LoadProfile
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scenario == nil || !got.Scenario.StartAt.Equal(start) {
		t.Fatalf("scenario = %+v", got.Scenario)
	}
	if got.Scenario.EndAt == nil || !got.Scenario.EndAt.Equal(end) || got.Scenario.EnergyWh != nil {
		t.Fatalf("scenario = %+v", got.Scenario)
	}

	invalid := map[string]any{
		"name":             "Invalid",
		"enabled":          true,
		"power_expression": "2000",
		"scenario": map[string]any{
			"start_at":  start.Format(time.RFC3339),
			"end_at":    nil,
			"energy_wh": nil,
		},
	}
	res, raw = e.do("POST", "/api/power-plants/p1/load-profiles", invalid)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid scenario = %d %s", res.StatusCode, raw)
	}
	if fields := scenarioProfileFields(t, raw); fields["scenario"] == "" {
		t.Fatalf("invalid scenario fields = %v", fields)
	}

	builtin := map[string]any{
		"name":     "Base",
		"enabled":  true,
		"builtin":  "constant-base-load",
		"config":   map[string]any{"power_w": 300},
		"scenario": validScenario,
	}
	res, raw = e.do("POST", "/api/power-plants/p1/load-profiles", builtin)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("built-in scenario = %d %s", res.StatusCode, raw)
	}
	if fields := scenarioProfileFields(t, raw); fields["scenario"] != "built-in profiles can't be scenarios" {
		t.Fatalf("built-in scenario fields = %v", fields)
	}

	update := map[string]any{
		"name":             "EV",
		"enabled":          true,
		"power_expression": "2000",
		"scenario":         nil,
	}
	res, raw = e.do("PUT", "/api/load-profiles/"+created.ID, update)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("update = %d %s", res.StatusCode, raw)
	}
	res, raw = e.do("GET", "/api/load-profiles/"+created.ID, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("get after update = %d %s", res.StatusCode, raw)
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scenario != nil {
		t.Fatalf("scenario after update = %+v", got.Scenario)
	}
}
