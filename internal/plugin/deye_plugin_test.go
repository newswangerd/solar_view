package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/plugins"
)

func TestDeyeStationPlugin(t *testing.T) {
	src, err := plugins.FS.ReadFile("deye/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "deye"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "deye", "index.js"), src, 0o644); err != nil {
		t.Fatal(err)
	}

	var tokenCalls atomic.Int32
	var listCalls atomic.Int32
	var latestCalls atomic.Int32
	var historyCalls atomic.Int32
	historyBase := time.Now().UTC().Truncate(time.Hour)
	passwordHash := sha256.Sum256([]byte("pässwörd"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/account/token":
			tokenCalls.Add(1)
			if got := r.URL.Query().Get("appId"); got != "app-1" {
				t.Errorf("appId = %q", got)
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("token body: %v", err)
			}
			if body["appSecret"] != "secret-1" || body["email"] != "owner@example.com" {
				t.Errorf("token body = %v", body)
			}
			if body["password"] != hex.EncodeToString(passwordHash[:]) {
				t.Errorf("password = %v, want sha256 hash", body["password"])
			}
			writeTestJSON(w, map[string]any{
				"success": true, "accessToken": "access-token-1", "expiresIn": 3600,
			})
		case "/v1.0/station/list":
			listCalls.Add(1)
			writeTestJSON(w, map[string]any{
				"success": true, "total": 2,
				"stationList": []any{
					map[string]any{"id": 321, "name": "Cabin"},
					map[string]any{"id": 999, "name": "Other"},
				},
			})
		case "/v1.0/station/latest":
			latestCalls.Add(1)
			if got := r.Header.Get("Authorization"); got != "Bearer access-token-1" {
				t.Errorf("Authorization = %q", got)
			}
			var body struct {
				StationID int64 `json:"stationId"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("latest body: %v", err)
			}
			if body.StationID != 321 {
				t.Errorf("stationId = %d, want 321", body.StationID)
			}
			writeTestJSON(w, map[string]any{
				"success":          true,
				"lastUpdateTime":   "2023-11-14T22:13:20Z",
				"generationPower":  2450.0,
				"consumptionPower": 1180.0,
				"batterySOC":       82.5,
				"chargePower":      500.0,
				"dischargePower":   0.0,
				"batteryPower":     999.0, // deliberately contradicted by charge/discharge
			})
		case "/v1.0/station/history/power":
			historyCalls.Add(1)
			var body struct {
				StationID      int64 `json:"stationId"`
				StartTimestamp int64 `json:"startTimestamp"`
				EndTimestamp   int64 `json:"endTimestamp"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("history body: %v", err)
			}
			if body.StationID != 321 || body.EndTimestamp <= body.StartTimestamp {
				t.Errorf("history request = %+v", body)
			}
			writeTestJSON(w, map[string]any{
				"success": true,
				"stationDataItems": []any{
					map[string]any{
						"timeStamp":        historyBase.Add(-2 * time.Hour).Format(time.RFC3339),
						"generationPower":  1000.0,
						"consumptionPower": 500.0,
						"batterySOC":       60.0,
						"chargePower":      0.0,
						"dischargePower":   300.0,
					},
					map[string]any{
						"timeStamp":        historyBase.Add(-time.Hour).Format(time.RFC3339),
						"generationPower":  1200.0,
						"consumptionPower": 600.0,
						"batterySOC":       62.0,
						"chargePower":      200.0,
						"dischargePower":   0.0,
					},
				},
			})
		case "/v1.0/device/latest":
			t.Errorf("device/latest must not be used by the whole-station plugin")
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	reg := NewRegistry(dir, nil, testLogger())
	reg.LoadAll(context.Background())
	p := reg.Get("deye")
	if !p.Usable() {
		t.Fatalf("deye plugin load error: %v", p.Err)
	}
	box := testBox(t)
	rawConfig := fmt.Sprintf(`{
		"region": "eu",
		"api_url": %q,
		"app_id": "app-1",
		"app_secret": "secret-1",
		"email": "owner@example.com",
		"password": "pässwörd",
		"station_id": 321
	}`, server.URL+"/v1.0")
	stored, err := box.SealConfig(json.RawMessage(rawConfig), nil, p.SecretFields)
	if err != nil {
		t.Fatal(err)
	}
	host := &Host{Registry: reg, Runtime: NewRuntime(testLogger()), Box: box, Log: testLogger()}
	inst := model.PluginInstance{
		ID: "deye-1", PluginName: "deye", Type: model.PluginTypeInverter,
		Name: "Deye", Config: stored, Enabled: true,
	}
	to := time.Now().UTC()
	snaps, err := host.FetchInverter(context.Background(), inst, to.Add(-time.Minute), to)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	snap := snaps[0]
	if !snap.Timestamp.Equal(time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)) {
		t.Fatalf("timestamp = %v", snap.Timestamp)
	}
	if snap.StateOfChargePct != 82.5 || snap.PVPowerW != 2450 || snap.LoadPowerW != 1180 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.BatteryPowerW != -500 {
		t.Fatalf("battery power = %v, want -500 from chargePower", snap.BatteryPowerW)
	}
	if tokenCalls.Load() != 1 || latestCalls.Load() != 1 || listCalls.Load() != 0 {
		t.Fatalf("calls token=%d list=%d latest=%d", tokenCalls.Load(), listCalls.Load(), latestCalls.Load())
	}

	// A wide range uses the station history endpoint and returns every sample.
	history, err := host.FetchInverter(context.Background(), inst, to.Add(-7*24*time.Hour), to)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("history snapshots = %+v", history)
	}
	if history[0].PVPowerW != 1000 || history[0].LoadPowerW != 500 ||
		history[0].BatteryPowerW != 300 || history[0].StateOfChargePct != 60 {
		t.Fatalf("history[0] = %+v", history[0])
	}
	if history[1].BatteryPowerW != -200 {
		t.Fatalf("history[1] battery = %v, want -200", history[1].BatteryPowerW)
	}
	if historyCalls.Load() != 1 {
		t.Fatalf("history calls = %d", historyCalls.Load())
	}

	// The access token and station id are cached; a second poll must not log in
	// or list stations again.
	if _, err := host.FetchInverter(context.Background(), inst, to.Add(-time.Minute), to); err != nil {
		t.Fatal(err)
	}
	if tokenCalls.Load() != 1 || latestCalls.Load() != 2 || listCalls.Load() != 0 {
		t.Fatalf("cached calls token=%d list=%d latest=%d", tokenCalls.Load(), listCalls.Load(), latestCalls.Load())
	}

	// Station name resolution calls station/list once, then reuses it.
	rawConfig = strings.Replace(rawConfig, `"station_id": 321`, `"station_name": "Cabin"`, 1)
	stored, err = box.SealConfig(json.RawMessage(rawConfig), nil, p.SecretFields)
	if err != nil {
		t.Fatal(err)
	}
	inst.ID = "deye-2"
	inst.Config = stored
	snaps, err = host.FetchInverter(context.Background(), inst, to.Add(-time.Minute), to)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || snaps[0].BatteryPowerW != -500 {
		t.Fatalf("station-name snapshot = %+v", snaps)
	}
	if listCalls.Load() != 1 {
		t.Fatalf("station/list calls = %d, want 1", listCalls.Load())
	}

	// Host.Test uses the plugin's test function and returns station + snapshot.
	result, err := host.Test(context.Background(), inst, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result == nil {
		t.Fatal("test result is nil")
	}

}

func writeTestJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
