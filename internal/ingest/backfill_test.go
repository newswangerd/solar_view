package ingest

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

type recordingCalibrator struct {
	plantID string
}

func (c *recordingCalibrator) Run(ctx context.Context, plantID string) error {
	c.plantID = plantID
	return nil
}

func TestBackfillPlantHistory(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	pluginDir := t.TempDir()
	src := `module.exports = {
  manifest: {
    name: "history-inverter",
    version: "1.0.0",
    type: "inverter",
    title: "History inverter",
    config_schema: { type: "object", properties: {} }
  },
  fetch(config, args) {
    const from = Date.parse(args.from);
    const to = Date.parse(args.to);
    const out = [];
    for (let at = from; at <= to; at += 3600000) {
      out.push({
        timestamp: new Date(at).toISOString(),
        state_of_charge: 55,
        pv_power: 1200,
        load_power: 500,
        battery_power: 700
      });
    }
    return out;
  }
};`
	if err := os.MkdirAll(filepath.Join(pluginDir, "history-inverter"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "history-inverter", "index.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := plugin.NewRegistry(pluginDir, nil, log)
	reg.LoadAll(ctx)
	if p := reg.Get("history-inverter"); !p.Usable() {
		t.Fatalf("plugin load: %v", p.Err)
	}
	box, err := secrets.NewBox(make([]byte, secrets.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	host := &plugin.Host{Registry: reg, Runtime: plugin.NewRuntime(log), Store: st, Box: box, Log: log}
	if err := st.CreatePluginInstance(ctx, model.PluginInstance{
		ID: "inv", PluginName: "history-inverter", Type: model.PluginTypeInverter,
		Name: "History", Config: []byte(`{}`), Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	plant := model.PowerPlant{
		ID: "p", Name: "Cabin", TimeZone: "UTC",
		Inverters: []model.InverterLink{{PluginInstanceID: "inv", BatteryCapacityWh: 10000}},
		Battery:   model.Battery{CapacityWh: 10000, ReservePct: 10, MaxChargeW: 3000, MaxDischargeW: 3000, RoundTripEfficiencyPct: 100},
		Polling:   model.PollingSettings{InverterSeconds: 60, WeatherSeconds: 3600},
	}
	if err := st.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	cal := &recordingCalibrator{}
	scheduler := &Scheduler{Store: st, Host: host, Log: log, Calibrator: cal, Now: func() time.Time { return now }}
	if err := scheduler.BackfillPlant(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if cal.plantID != "p" {
		t.Fatalf("calibrator plant = %q, want p", cal.plantID)
	}
	snaps, err := st.PlantSnapshots(ctx, "p", now.Add(-8*24*time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 7*24+1 {
		t.Fatalf("plant snapshots = %d, want %d", len(snaps), 7*24+1)
	}
	first := snaps[0]
	if first.PVPowerW != 1200 || first.LoadPowerW != 500 || first.BatteryPowerW != 700 || first.StateOfChargePct != 55 {
		t.Fatalf("first snapshot = %+v", first)
	}
	if !first.Backfilled {
		t.Fatal("historical plant snapshot is not marked as backfilled")
	}
	hourly, err := st.PlantHourly(ctx, "p", now.Add(-8*24*time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(hourly) == 0 {
		t.Fatal("no hourly rollups created")
	}
	if hourly[0].Samples != 1 || hourly[0].PVAvgW != 1200 || !hourly[0].Backfilled {
		t.Fatalf("hourly = %+v", hourly[0])
	}

	// A plant that already has history is not backfilled again.
	if err := scheduler.BackfillPlant(ctx, "p"); err != nil {
		t.Fatal(err)
	}
}

func TestHistoricalSnapshotsForMultipleInverters(t *testing.T) {
	start := time.Date(2026, 6, 21, 10, 0, 0, 0, time.UTC)
	series := [][]model.InverterSnapshot{
		{
			{Timestamp: start, StateOfChargePct: 20, PVPowerW: 100, LoadPowerW: 50},
			{Timestamp: start.Add(30 * time.Minute), StateOfChargePct: 40, PVPowerW: 200, LoadPowerW: 70},
		},
		{
			{Timestamp: start.Add(5 * time.Minute), StateOfChargePct: 80, PVPowerW: 300, LoadPowerW: 60},
			{Timestamp: start.Add(35 * time.Minute), StateOfChargePct: 60, PVPowerW: 400, LoadPowerW: 80},
		},
	}
	got := buildHistoricalPlantSnapshots("p", series, []float64{1000, 3000})
	if len(got) != 1 {
		t.Fatalf("snapshots = %d, want 1 hourly combination", len(got))
	}
	// Latest snapshot in the hour for each inverter: 40%/200W and 60%/400W.
	if got[0].PVPowerW != 600 || got[0].LoadPowerW != 150 {
		t.Fatalf("combined powers = %+v", got[0])
	}
	if got[0].StateOfChargePct != 55 {
		t.Fatalf("combined SOC = %v, want 55", got[0].StateOfChargePct)
	}
}
