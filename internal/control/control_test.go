package control

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/secrets"
	"solarview/internal/store"
	"solarview/plugins"
)

type recorder struct {
	mu     sync.Mutex
	paths  []string
	method []string
}

func (r *recorder) handler(state string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.paths = append(r.paths, req.URL.Path)
		r.method = append(r.method, req.Method)
		r.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(state))
	}
}

func setup(t *testing.T) (*store.Store, *plugin.Host, model.PowerPlant, model.LoadProfile, *recorder) {
	t.Helper()
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box, _ := secrets.NewBox(make([]byte, secrets.KeySize))
	pluginDir := t.TempDir()
	bundled, err := plugin.InstallBundled(plugins.FS, pluginDir, t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	reg := plugin.NewRegistry(pluginDir, bundled, log)
	rt := plugin.NewRuntime(log)
	host := &plugin.Host{Registry: reg, Runtime: rt, Store: st, Box: box, Log: log}
	reg.LoadAll(ctx)

	rec := &recorder{}
	mux := http.NewServeMux()
	mux.HandleFunc("/on", rec.handler("on"))
	mux.HandleFunc("/off", rec.handler("off"))
	mux.HandleFunc("/state", rec.handler("off"))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	inst := model.PluginInstance{
		ID: "ctrl", PluginName: "http-switch", Type: model.PluginTypeLoadController,
		Name: "Switch", Enabled: true,
		Config: []byte(`{"on_url":"` + srv.URL + `/on","off_url":"` + srv.URL + `/off","state_url":"` + srv.URL + `/state","method":"POST"}`),
	}
	if err := st.CreatePluginInstance(ctx, inst); err != nil {
		t.Fatal(err)
	}
	plant := model.PowerPlant{ID: "p", Name: "Cabin", TimeZone: "UTC"}
	if err := st.CreatePlant(ctx, plant); err != nil {
		t.Fatal(err)
	}
	profile, err := st.CreateProfile(ctx, model.LoadProfile{
		PowerPlantID: "p", Name: "Controlled", Enabled: true,
		LoadControllerInstanceID: "ctrl",
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, host, plant, profile, rec
}

func TestApplyAndManualOverride(t *testing.T) {
	ctx := context.Background()
	st, host, plant, profile, rec := setup(t)
	now := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	ctrl := &Controller{Store: st, Host: host, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}

	stepOn := model.ForecastStep{Profiles: map[string]model.ProfileStep{
		profile.ID: {Running: true, PowerW: 1000},
	}}
	if err := ctrl.Apply(ctx, plant, []model.LoadProfile{profile}, stepOn); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	if len(rec.paths) != 1 || rec.paths[0] != "/on" || rec.method[0] != "POST" {
		t.Fatalf("requests = %v %v", rec.paths, rec.method)
	}
	rec.mu.Unlock()
	cs, ok, err := st.GetControlState(ctx, profile.ID)
	if err != nil || !ok || !cs.AppliedRunning {
		t.Fatalf("control state = %+v ok=%v err=%v", cs, ok, err)
	}
	states, _ := st.ProfileStates(ctx, profile.ID, "controller", now.Add(-time.Minute), now.Add(time.Minute))
	if len(states) != 0 {
		t.Fatalf("controller state should not be logged when read() is supported: %+v", states)
	}

	// Same decision: no second request.
	if err := ctrl.Apply(ctx, plant, []model.LoadProfile{profile}, stepOn); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	if len(rec.paths) != 1 {
		t.Fatalf("duplicate apply: %v", rec.paths)
	}
	rec.mu.Unlock()

	// Manual override: a read that disagrees after the grace period.
	now = now.Add(3 * time.Minute)
	if err := ctrl.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	cs, _, _ = st.GetControlState(ctx, profile.ID)
	if !cs.ManualOverride {
		t.Fatalf("manual override not detected: %+v", cs)
	}
	states, _ = st.ProfileStates(ctx, profile.ID, "controller", now.Add(-time.Minute), now.Add(time.Minute))
	if len(states) != 1 || states[0].Running {
		t.Fatalf("read state = %+v", states)
	}

	// While overridden and the decision still matches the override, Apply skips.
	now = now.Add(time.Minute)
	if err := ctrl.Apply(ctx, plant, []model.LoadProfile{profile}, stepOn); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	if len(rec.paths) != 2 || rec.paths[1] != "/state" {
		t.Fatalf("apply during override: %v", rec.paths)
	}
	rec.mu.Unlock()

	// A changed decision clears the override and applies.
	stepOff := model.ForecastStep{Profiles: map[string]model.ProfileStep{
		profile.ID: {Running: false},
	}}
	if err := ctrl.Apply(ctx, plant, []model.LoadProfile{profile}, stepOff); err != nil {
		t.Fatal(err)
	}
	rec.mu.Lock()
	if len(rec.paths) != 3 || rec.paths[2] != "/off" {
		t.Fatalf("after change: %v", rec.paths)
	}
	rec.mu.Unlock()
	cs, _, _ = st.GetControlState(ctx, profile.ID)
	if cs.ManualOverride || cs.AppliedRunning {
		t.Fatalf("control state after change = %+v", cs)
	}

	// Resume clears the override.
	if err := ctrl.Resume(ctx, profile); err != nil {
		t.Fatal(err)
	}
	cs, _, _ = st.GetControlState(ctx, profile.ID)
	if cs.ManualOverride {
		t.Fatal("resume did not clear the override")
	}
}

func TestSwitchOff(t *testing.T) {
	ctx := context.Background()
	st, host, _, profile, rec := setup(t)
	ctrl := &Controller{Store: st, Host: host, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now}
	if err := st.UpsertControlState(ctx, store.ControlState{
		ProfileID: profile.ID, AppliedRunning: true, AppliedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	ctrl.SwitchOff(ctx, profile)
	rec.mu.Lock()
	if len(rec.paths) != 1 || rec.paths[0] != "/off" {
		t.Fatalf("requests = %v", rec.paths)
	}
	rec.mu.Unlock()
	if _, ok, _ := st.GetControlState(ctx, profile.ID); ok {
		t.Fatal("control state was not deleted")
	}
}
