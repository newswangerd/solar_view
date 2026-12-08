package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"solarview/internal/model"
	"solarview/internal/secrets"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func writePlugin(t *testing.T, root, name, src string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func pluginSource(name, version, typ, body string) string {
	return fmt.Sprintf(`module.exports = {
  manifest: {
    name: %q,
    version: %q,
    type: %q,
    title: %q,
    config_schema: { type: "object", properties: { token: { type: "string", "x-secret": true } } }
  },
  %s
};`, name, version, typ, name, body)
}

func testBox(t *testing.T) *secrets.Box {
	t.Helper()
	b, err := secrets.NewBox([]byte(strings.Repeat("x", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRegistryLoad(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "demo", pluginSource("demo", "1.0.0", "inverter",
		`fetch(config, args) { return []; }`))
	reg := NewRegistry(dir, map[string]bool{"demo": true}, testLogger())
	reg.LoadAll(context.Background())
	p := reg.Get("demo")
	if !p.Usable() {
		t.Fatalf("load error: %v", p.Err)
	}
	if p.Manifest.Version != "1.0.0" || !p.Bundled || p.Hash == "" {
		t.Fatalf("plugin = %+v", p)
	}
}

func TestRegistryLoadErrors(t *testing.T) {
	cases := []struct {
		name string
		dir  string
		src  string
	}{
		{"name mismatch", "foo", pluginSource("bar", "1.0.0", "inverter", `fetch() { return []; }`)},
		{"missing function", "foo", pluginSource("foo", "1.0.0", "inverter", `other() {}`)},
		{"bad version", "foo", pluginSource("foo", "1.0", "inverter", `fetch() { return []; }`)},
		{"bad type", "foo", pluginSource("foo", "1.0.0", "other", `fetch() { return []; }`)},
		{"syntax", "foo", `module.exports = {`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			writePlugin(t, dir, c.dir, c.src)
			reg := NewRegistry(dir, nil, testLogger())
			reg.LoadAll(context.Background())
			p := reg.Get(c.dir)
			if p == nil || p.Usable() {
				t.Fatalf("expected load error, got %+v", p)
			}
		})
	}
}

func TestRuntimeTimeout(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "slow", pluginSource("slow", "1.0.0", "inverter",
		`fetch() { while (true) {} }`))
	reg := NewRegistry(dir, nil, testLogger())
	reg.LoadAll(context.Background())
	rt := NewRuntime(testLogger())
	rt.Timeout = 100 * time.Millisecond
	host := &Host{Registry: reg, Runtime: rt, Box: testBox(t), Log: testLogger()}
	start := time.Now()
	_, err := host.FetchInverter(context.Background(), model.PluginInstance{
		ID: "i1", PluginName: "slow", Type: "inverter", Enabled: true,
	}, time.Now().Add(-time.Minute), time.Now())
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want timeout", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("timeout took %v", time.Since(start))
	}
}

func TestHTTPFetchAndSecrets(t *testing.T) {
	var gotBody string
	var gotHeader string
	var gotCT string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		gotHeader = r.Header.Get("X-Test")
		gotCT = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	writePlugin(t, dir, "http-inverter", pluginSource("http-inverter", "1.0.0", "inverter", fmt.Sprintf(`
  fetch(config, args) {
    if (config.token !== undefined) throw new Error("secret leaked into config");
    if (secrets.get("token") !== "42") throw new Error("missing secret");
    const res = http.fetch({
      url: %q,
      method: "POST",
      headers: { "X-Test": "yes" },
      body: { hello: "world" }
    });
    if (res.status !== 200) throw new Error("status " + res.status);
    return [{
      timestamp: args.to,
      state_of_charge: Number(secrets.get("token")),
      pv_power: 100, load_power: 50, battery_power: 50
    }];
  }`, srv.URL)))
	reg := NewRegistry(dir, nil, testLogger())
	reg.LoadAll(context.Background())
	p := reg.Get("http-inverter")
	if !p.Usable() {
		t.Fatalf("load: %v", p.Err)
	}
	box := testBox(t)
	stored, err := box.SealConfig(json.RawMessage(`{"token":"42"}`), nil, []string{"token"})
	if err != nil {
		t.Fatal(err)
	}
	rt := NewRuntime(testLogger())
	host := &Host{Registry: reg, Runtime: rt, Box: box, Log: testLogger()}
	to := time.Now().UTC().Truncate(time.Second)
	snaps, err := host.FetchInverter(context.Background(), model.PluginInstance{
		ID: "i1", PluginName: "http-inverter", Type: "inverter", Enabled: true, Config: stored,
	}, to.Add(-time.Minute), to)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 1 || snaps[0].StateOfChargePct != 42 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	if gotBody != `{"hello":"world"}` {
		t.Fatalf("body = %q", gotBody)
	}
	if gotHeader != "yes" || !strings.Contains(gotCT, "application/json") {
		t.Fatalf("headers = %q %q", gotHeader, gotCT)
	}
}

func TestInstallBundled(t *testing.T) {
	bundled := fstest.MapFS{
		"demo/index.js":  {Data: []byte(pluginSource("demo", "1.2.0", "inverter", `fetch() { return []; }`))},
		"demo/extra.txt": {Data: []byte("x")},
	}
	pluginDir := t.TempDir()
	backupDir := t.TempDir()
	log := testLogger()

	names, err := InstallBundled(bundled, pluginDir, backupDir, log)
	if err != nil {
		t.Fatal(err)
	}
	if !names["demo"] {
		t.Fatalf("names = %v", names)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "demo", "index.js")); err != nil {
		t.Fatal(err)
	}

	// Same version leaves the installed copy untouched.
	installed := filepath.Join(pluginDir, "demo", "index.js")
	custom := pluginSource("demo", "1.2.0", "inverter", `fetch() { return []; }`) + "\n// custom"
	if err := os.WriteFile(installed, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallBundled(bundled, pluginDir, backupDir, log); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(installed)
	if string(b) != custom {
		t.Fatalf("equal version should not overwrite, got %q", b)
	}

	// Newer bundled version replaces it and moves the old copy to backup.
	if err := os.WriteFile(installed, []byte(pluginSource("demo", "1.1.0", "inverter", `fetch() { return []; }`)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallBundled(bundled, pluginDir, backupDir, log); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(installed)
	if !strings.Contains(string(b), "1.2.0") {
		t.Fatalf("new version not installed: %q", b)
	}
	entries, _ := os.ReadDir(backupDir)
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "demo-1.1.0-") {
		t.Fatalf("backup entries = %v", entries)
	}
}

func TestWatcherHotReload(t *testing.T) {
	dir := t.TempDir()
	writePlugin(t, dir, "live", pluginSource("live", "1.0.0", "inverter", `fetch() { return []; }`))
	reg := NewRegistry(dir, nil, testLogger())
	reg.LoadAll(context.Background())
	watcher, err := NewWatcher(reg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = watcher.Run(ctx) }()
	time.Sleep(100 * time.Millisecond)

	waitFor := func(what string, cond func() bool) {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", what)
	}

	writePlugin(t, dir, "added", pluginSource("added", "1.0.0", "inverter", `fetch() { return []; }`))
	waitFor("new plugin", func() bool {
		p := reg.Get("added")
		return p != nil && p.Usable()
	})

	writePlugin(t, dir, "live", pluginSource("live", "2.0.0", "inverter", `fetch() { return []; }`))
	waitFor("plugin update", func() bool {
		p := reg.Get("live")
		return p != nil && p.Manifest.Version == "2.0.0"
	})

	path := filepath.Join(dir, "live", "index.js")
	if err := os.WriteFile(path, []byte("module.exports = {"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor("reload error", func() bool {
		p := reg.Get("live")
		return p != nil && p.LastReloadErr != nil
	})
	if p := reg.Get("live"); p.Manifest.Version != "2.0.0" || !p.Usable() {
		t.Fatalf("bad reload should keep old version: %+v", p)
	}

	if err := os.RemoveAll(filepath.Join(dir, "added")); err != nil {
		t.Fatal(err)
	}
	waitFor("plugin removal", func() bool { return reg.Get("added") == nil })
}
