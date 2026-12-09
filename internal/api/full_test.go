package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"solarview/internal/alert"
	"solarview/internal/auth"
	"solarview/internal/baseload"
	"solarview/internal/control"
	"solarview/internal/forecast"
	"solarview/internal/ingest"
	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/secrets"
	"solarview/internal/store"
	"solarview/plugins"
)

type testEnv struct {
	srv  *Server
	http *httptest.Server
	jar  *cookiejar.Jar
	t    *testing.T
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box, err := secrets.NewBox(bytes.Repeat([]byte{7}, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	pluginDir := t.TempDir()
	bundled, err := plugin.InstallBundled(plugins.FS, pluginDir, t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	reg := plugin.NewRegistry(pluginDir, bundled, log)
	rt := plugin.NewRuntime(log)
	host := &plugin.Host{Registry: reg, Runtime: rt, Store: st, Box: box, Log: log}
	reg.LoadAll(ctx)
	oauth := plugin.NewOAuth(reg, st, box, log)
	host.OAuth = oauth
	alerts := alert.NewManager(st, host, log)
	host.Alerts = alerts
	ctrl := &control.Controller{Store: st, Host: host, Log: log}
	runner := forecast.NewRunner(st, baseload.NewCache(st), alerts, ctrl, log)
	ctrl.Runner = runner
	scheduler := &ingest.Scheduler{Store: st, Host: host, Runner: runner, Controllers: ctrl, Log: log}
	srv := &Server{
		Version: "test", Store: st, Auth: auth.New(st), Box: box, Registry: reg,
		Host: host, Runner: runner, Scheduler: scheduler, Alerts: alerts, Controller: ctrl,
		OAuth: oauth, UI: fstest.MapFS{}, Log: log,
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(hs.Close)
	jar, _ := cookiejar.New(nil)
	return &testEnv{srv: srv, http: hs, jar: jar, t: t}
}

func (e *testEnv) do(method, path string, body any) (*http.Response, string) {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.http.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "solarview")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range e.jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	res, err := e.http.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.jar.SetCookies(req.URL, res.Cookies())
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func (e *testEnv) setup() {
	e.t.Helper()
	res, body := e.do("POST", "/api/setup", map[string]string{"password": "correct horse battery"})
	if res.StatusCode != 204 {
		e.t.Fatalf("setup = %d %s", res.StatusCode, body)
	}
}

func TestAuthFlow(t *testing.T) {
	e := newEnv(t)
	res, body := e.do("GET", "/api/session", nil)
	if res.StatusCode != 200 || !strings.Contains(body, `"setup_required":true`) {
		t.Fatalf("session = %d %s", res.StatusCode, body)
	}
	res, _ = e.do("GET", "/api/power-plants", nil)
	if res.StatusCode != 401 {
		t.Fatalf("before login = %d, want 401", res.StatusCode)
	}

	e.setup()
	res, body = e.do("GET", "/api/session", nil)
	if res.StatusCode != 200 || !strings.Contains(body, `"authenticated":true`) {
		t.Fatalf("session after setup = %d %s", res.StatusCode, body)
	}
	res, body = e.do("GET", "/api/power-plants", nil)
	if res.StatusCode != 200 {
		t.Fatalf("after setup = %d %s", res.StatusCode, body)
	}
	res, _ = e.do("POST", "/api/logout", nil)
	if res.StatusCode != 204 {
		t.Fatalf("logout = %d", res.StatusCode)
	}
	res, _ = e.do("GET", "/api/power-plants", nil)
	if res.StatusCode != 401 {
		t.Fatalf("after logout = %d, want 401", res.StatusCode)
	}
	res, _ = e.do("POST", "/api/login", map[string]string{"password": "wrong"})
	if res.StatusCode != 401 {
		t.Fatalf("bad login = %d", res.StatusCode)
	}
	res, _ = e.do("POST", "/api/login", map[string]string{"password": "correct horse battery"})
	if res.StatusCode != 204 {
		t.Fatalf("login = %d", res.StatusCode)
	}
	res, _ = e.do("GET", "/api/power-plants", nil)
	if res.StatusCode != 200 {
		t.Fatalf("after login = %d", res.StatusCode)
	}
}

func TestCSRF(t *testing.T) {
	e := newEnv(t)
	req, _ := http.NewRequest("POST", e.http.URL+"/api/login", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatalf("status = %d, want 403", res.StatusCode)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	json.NewDecoder(res.Body).Decode(&body)
	if body.Error.Code != "csrf" {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestPlantValidationFields(t *testing.T) {
	e := newEnv(t)
	e.setup()
	body := map[string]any{
		"name":                "",
		"latitude":            100.0,
		"longitude":           0.0,
		"time_zone":           "Not/AZone",
		"system_losses_pct":   99.0,
		"default_base_load_w": -5.0,
		"battery":             map[string]any{"capacity_wh": 10000, "reserve_pct": 10, "max_charge_w": 3000, "max_discharge_w": 3000, "round_trip_efficiency_pct": 90},
		"inverter":            map[string]any{"max_output_w": 5000, "idle_w": 40},
	}
	res, raw := e.do("POST", "/api/power-plants", body)
	if res.StatusCode != 400 {
		t.Fatalf("status = %d %s", res.StatusCode, raw)
	}
	var errBody struct {
		Error struct {
			Code   string            `json:"code"`
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &errBody); err != nil {
		t.Fatal(err)
	}
	if errBody.Error.Code != "validation_failed" {
		t.Fatalf("code = %q", errBody.Error.Code)
	}
	want := []string{"name", "latitude", "time_zone", "system_losses_pct", "default_base_load_w"}
	if len(errBody.Error.Fields) != len(want) {
		t.Fatalf("fields = %v, want %v", errBody.Error.Fields, want)
	}
	for _, k := range want {
		if _, ok := errBody.Error.Fields[k]; !ok {
			t.Fatalf("missing field error %q in %v", k, errBody.Error.Fields)
		}
	}
}

func TestInstanceSecretsMasking(t *testing.T) {
	e := newEnv(t)
	e.setup()
	res, raw := e.do("POST", "/api/plugin-instances", map[string]any{
		"plugin_name": "webhook-alert",
		"name":        "Hooks",
		"config": map[string]any{
			"url":                 "https://example.com/hook",
			"secret_header_value": "s3cret",
		},
		"enabled": true,
	})
	if res.StatusCode != 201 {
		t.Fatalf("create = %d %s", res.StatusCode, raw)
	}
	var created model.PluginInstance
	json.Unmarshal([]byte(raw), &created)
	if !strings.Contains(raw, secrets.Unchanged) || strings.Contains(raw, "s3cret") {
		t.Fatalf("secret not masked: %s", raw)
	}

	res, raw = e.do("PUT", "/api/plugin-instances/"+created.ID, map[string]any{
		"name": "Hooks",
		"config": map[string]any{
			"url":                 "https://example.com/hook",
			"secret_header_value": secrets.Unchanged,
		},
		"enabled": true,
	})
	if res.StatusCode != 200 {
		t.Fatalf("update = %d %s", res.StatusCode, raw)
	}
	stored, err := e.srv.Store.GetPluginInstance(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	cfg, sec, err := e.srv.Box.SplitConfig(stored.Config, []string{"secret_header_value"})
	if err != nil {
		t.Fatal(err)
	}
	if sec["secret_header_value"] != "s3cret" {
		t.Fatalf("secret value = %q, config=%v", sec["secret_header_value"], cfg)
	}
}

func TestProfileOrder(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	plant := model.PowerPlant{ID: "p1", Name: "Cabin", TimeZone: "UTC"}
	if err := e.srv.Store.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, name := range []string{"A", "B", "C"} {
		p, err := e.srv.Store.CreateProfile(ctx, model.LoadProfile{PowerPlantID: "p1", Name: name, Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}

	res, raw := e.do("PUT", "/api/power-plants/p1/load-profiles/order", map[string]any{"ids": []string{ids[0], ids[1]}})
	if res.StatusCode != 400 {
		t.Fatalf("missing ids = %d %s", res.StatusCode, raw)
	}
	res, raw = e.do("PUT", "/api/power-plants/p1/load-profiles/order", map[string]any{
		"ids": []string{ids[2], ids[1], ids[0], "extra"},
	})
	if res.StatusCode != 400 {
		t.Fatalf("extra id = %d %s", res.StatusCode, raw)
	}

	res, raw = e.do("PUT", "/api/power-plants/p1/load-profiles/order", map[string]any{
		"ids": []string{ids[1], ids[2], ids[0]},
	})
	if res.StatusCode != 200 {
		t.Fatalf("order = %d %s", res.StatusCode, raw)
	}
	var profiles []model.LoadProfile
	json.Unmarshal([]byte(raw), &profiles)
	if len(profiles) != 3 || profiles[0].ID != ids[1] || profiles[0].Priority != 3 {
		t.Fatalf("profiles = %+v", profiles)
	}
}

func TestPluginList(t *testing.T) {
	e := newEnv(t)
	e.setup()
	res, raw := e.do("GET", "/api/plugins", nil)
	if res.StatusCode != 200 {
		t.Fatalf("status = %d %s", res.StatusCode, raw)
	}
	if !strings.Contains(raw, `"demo-inverter"`) || !strings.Contains(raw, `"open-meteo"`) {
		t.Fatalf("plugins = %s", raw)
	}
}

func TestPlantCreationBackfillsAWeekOfHistory(t *testing.T) {
	e := newEnv(t)
	e.setup()

	res, raw := e.do("POST", "/api/plugin-instances", map[string]any{
		"plugin_name": "demo-inverter",
		"name":        "Demo",
		"config":      map[string]any{},
		"enabled":     true,
	})
	if res.StatusCode != 201 {
		t.Fatalf("create inverter = %d %s", res.StatusCode, raw)
	}
	var inst model.PluginInstance
	if err := json.Unmarshal([]byte(raw), &inst); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"name": "Backfill Plant", "latitude": 39.74, "longitude": -105.18, "time_zone": "UTC",
		"inverters": []any{map[string]any{"plugin_instance_id": inst.ID, "battery_capacity_wh": 10000}},
		"arrays":    []any{},
		"battery": map[string]any{
			"capacity_wh": 10000, "reserve_pct": 10, "max_charge_w": 3000,
			"max_discharge_w": 3000, "round_trip_efficiency_pct": 90,
		},
		"inverter": map[string]any{"max_output_w": 5000, "idle_w": 40},
	}
	res, raw = e.do("POST", "/api/power-plants", body)
	if res.StatusCode != 201 {
		t.Fatalf("create plant = %d %s", res.StatusCode, raw)
	}
	var created model.PowerPlant
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	from := now.Add(-7 * 24 * time.Hour)
	res, raw = e.do("GET", "/api/power-plants/"+created.ID+
		"/snapshots?from="+from.Format(time.RFC3339)+"&to="+now.Format(time.RFC3339)+"&resolution=hourly", nil)
	if res.StatusCode != 200 {
		t.Fatalf("snapshots = %d %s", res.StatusCode, raw)
	}
	var hourly []model.PlantHourly
	if err := json.Unmarshal([]byte(raw), &hourly); err != nil {
		t.Fatal(err)
	}
	if len(hourly) < 100 {
		t.Fatalf("historical hourly rows = %d, want a week of history", len(hourly))
	}

	// The manual backfill endpoint forces another history load.
	res, raw = e.do("POST", "/api/power-plants/"+created.ID+"/backfill", nil)
	if res.StatusCode != 200 || !strings.Contains(raw, `"ok":true`) {
		t.Fatalf("manual backfill = %d %s", res.StatusCode, raw)
	}
}

func TestBaseLoadDailyBudget(t *testing.T) {
	e := newEnv(t)
	e.setup()

	res, raw := e.do("POST", "/api/plugin-instances", map[string]any{
		"plugin_name": "demo-inverter",
		"name":        "Demo",
		"config":      map[string]any{},
		"enabled":     true,
	})
	if res.StatusCode != 201 {
		t.Fatalf("create inverter = %d %s", res.StatusCode, raw)
	}
	var inst model.PluginInstance
	if err := json.Unmarshal([]byte(raw), &inst); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"name": "Daily Budget Plant", "latitude": 39.74, "longitude": -105.18, "time_zone": "UTC",
		"inverters": []any{map[string]any{"plugin_instance_id": inst.ID, "battery_capacity_wh": 10000}},
		"arrays":    []any{},
		"battery": map[string]any{
			"capacity_wh": 10000, "reserve_pct": 10, "max_charge_w": 3000,
			"max_discharge_w": 3000, "round_trip_efficiency_pct": 90,
		},
		"inverter":  map[string]any{"max_output_w": 5000, "idle_w": 40},
		"base_load": map[string]any{"daily_kwh": 10, "distribution": "even"},
	}
	res, raw = e.do("POST", "/api/power-plants", body)
	if res.StatusCode != 201 {
		t.Fatalf("create plant = %d %s", res.StatusCode, raw)
	}
	var created model.PowerPlant
	if err := json.Unmarshal([]byte(raw), &created); err != nil {
		t.Fatal(err)
	}
	if created.BaseLoad.DailyKWh != 10 || created.BaseLoad.Distribution != model.BaseLoadDistributionEven {
		t.Fatalf("stored base load = %+v", created.BaseLoad)
	}

	res, raw = e.do("GET", "/api/power-plants/"+created.ID+"/base-load", nil)
	if res.StatusCode != 200 {
		t.Fatalf("base load = %d %s", res.StatusCode, raw)
	}
	var got struct {
		HourW  []float64 `json:"hour_w"`
		Source []string  `json:"source"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	want := 10000.0 / 24
	sum := 0.0
	for h := 0; h < 24; h++ {
		if got.Source[h] != "daily" {
			t.Fatalf("hour %d source = %q, want daily", h, got.Source[h])
		}
		if diff := got.HourW[h] - want; diff > 1e-6 || diff < -1e-6 {
			t.Fatalf("hour %d = %v, want %v", h, got.HourW[h], want)
		}
		sum += got.HourW[h]
	}
	if diff := sum - 10000; diff > 1e-6 || diff < -1e-6 {
		t.Fatalf("daily energy = %v Wh, want 10000", sum)
	}
}
