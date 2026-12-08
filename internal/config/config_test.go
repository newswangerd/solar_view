package config

import (
	"path/filepath"
	"testing"
)

func TestLoadPrecedence(t *testing.T) {
	env := map[string]string{"SOLARVIEW_LISTEN": ":9000", "SOLARVIEW_DATA_DIR": "/env/data"}
	getenv := func(k string) string { return env[k] }

	c, err := Load(nil, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":9000" || c.DataDir != "/env/data" {
		t.Fatalf("env not applied: %+v", c)
	}
	if c.PluginDir != filepath.Join("/env/data", "plugins") {
		t.Fatalf("plugin dir default = %q", c.PluginDir)
	}

	c, err = Load([]string{"--listen", ":7000"}, getenv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":7000" {
		t.Fatalf("flag should win over env, got %q", c.Listen)
	}

	if _, err := Load([]string{"--log-level", "loud"}, getenv); err == nil {
		t.Fatal("expected error for invalid log level")
	}
}
