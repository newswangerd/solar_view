package model

import (
	"encoding/json"
	"time"
)

// Plugin types.
const (
	PluginTypeInverter       = "inverter"
	PluginTypeWeather        = "weather"
	PluginTypeLoadController = "load_controller"
	PluginTypeAlert          = "alert"
)

// System disabled reasons for plugin instances.
const (
	DisabledPluginMissing   = "plugin_missing"
	DisabledPluginLoadError = "plugin_load_error"
	DisabledConfigInvalid   = "config_invalid"
)

// PluginManifest is the manifest exported by a plugin's index.js.
type PluginManifest struct {
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Type         string          `json:"type"`
	Title        string          `json:"title"`
	Description  string          `json:"description"`
	ConfigSchema json.RawMessage `json:"config_schema"`
}

// PluginInstance is a configured use of a plugin.
type PluginInstance struct {
	ID                  string          `json:"id"`
	PluginName          string          `json:"plugin_name"`
	Type                string          `json:"type"`
	Name                string          `json:"name"`
	Config              json.RawMessage `json:"config"` // stored form: secrets as {"$enc": "..."}
	Enabled             bool            `json:"enabled"`
	DisabledReason      string          `json:"disabled_reason"`
	ConsecutiveFailures int             `json:"consecutive_failures"`
	LastError           string          `json:"last_error"`
	LastSuccessAt       *time.Time      `json:"last_success_at"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

// Runnable reports whether the instance may be called.
func (p PluginInstance) Runnable() bool { return p.Enabled && p.DisabledReason == "" }

// ControllerReading is what a load controller's read() returns.
type ControllerReading struct {
	Running bool     `json:"running"`
	PowerW  *float64 `json:"power_w"`
}
