// Package config parses command-line flags and environment variables.
// See docs/spec/01-runtime.md § Server configuration.
package config

import (
	"flag"
	"fmt"
	"path/filepath"
	"strconv"
)

// Config is the server configuration.
type Config struct {
	Listen    string
	DataDir   string
	PluginDir string
	LogLevel  string
	Dev       bool
}

// DBPath returns the SQLite database path.
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "solarview.db") }

// KeyPath returns the secret key path.
func (c Config) KeyPath() string { return filepath.Join(c.DataDir, "secret.key") }

// BackupDir returns the directory for replaced bundled plugins.
func (c Config) BackupDir() string { return filepath.Join(c.DataDir, "plugins.backup") }

// Load parses args (without the program name) and environment variables
// read through getenv. Flags win over env vars, which win over defaults.
func Load(args []string, getenv func(string) string) (Config, error) {
	envOr := func(key, def string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return def
	}
	devDefault := false
	if v := getenv("SOLARVIEW_DEV"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("SOLARVIEW_DEV: %w", err)
		}
		devDefault = b
	}

	var c Config
	fs := flag.NewFlagSet("solarview", flag.ContinueOnError)
	fs.StringVar(&c.Listen, "listen", envOr("SOLARVIEW_LISTEN", ":8080"), "HTTP listen address")
	fs.StringVar(&c.DataDir, "data-dir", envOr("SOLARVIEW_DATA_DIR", "./data"), "data directory")
	fs.StringVar(&c.PluginDir, "plugin-dir", getenv("SOLARVIEW_PLUGIN_DIR"), "plugin directory (default <data-dir>/plugins)")
	fs.StringVar(&c.LogLevel, "log-level", envOr("SOLARVIEW_LOG_LEVEL", "info"), "debug|info|warn|error")
	fs.BoolVar(&c.Dev, "dev", devDefault, "development mode")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if c.PluginDir == "" {
		c.PluginDir = filepath.Join(c.DataDir, "plugins")
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("invalid log level %q", c.LogLevel)
	}
	return c, nil
}
