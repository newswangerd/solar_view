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
	OAuth        *PluginOAuth    `json:"oauth,omitempty"`
}

// PluginOAuth is a plugin's optional oauth manifest block. See
// docs/spec/03-plugins.md § OAuth manifest block.
type PluginOAuth struct {
	AuthorizeURL      string            `json:"authorize_url"`
	TokenURL          string            `json:"token_url"`
	Scopes            []string          `json:"scopes"`
	ScopeSeparator    string            `json:"scope_separator"`
	ClientID          string            `json:"client_id"`
	ClientIDField     string            `json:"client_id_field"`
	ClientSecret      string            `json:"client_secret"`
	ClientSecretField string            `json:"client_secret_field"`
	ClientAuth        string            `json:"client_auth"`
	PKCE              *bool             `json:"pkce"`
	RedirectURI       string            `json:"redirect_uri"`
	AuthorizeParams   map[string]string `json:"authorize_params"`
}

// ApplyDefaults fills the optional fields with their documented defaults. It
// runs before validation.
func (o *PluginOAuth) ApplyDefaults() {
	if o.ScopeSeparator == "" {
		o.ScopeSeparator = " "
	}
	if o.ClientAuth == "" {
		o.ClientAuth = "body"
	}
	if o.PKCE == nil {
		v := true
		o.PKCE = &v
	}
}

// UsePKCE reports whether PKCE (S256) is used. A missing value means yes.
func (o PluginOAuth) UsePKCE() bool { return o.PKCE == nil || *o.PKCE }

// OAuthStatus is the API view of an instance's OAuth connection.
type OAuthStatus struct {
	Connected      bool       `json:"connected"`
	Scope          string     `json:"scope"`
	ExpiresAt      *time.Time `json:"expires_at"`
	ConnectedAt    *time.Time `json:"connected_at"`
	RefreshedAt    *time.Time `json:"refreshed_at"`
	RedirectURI    string     `json:"redirect_uri"`
	ManualRedirect bool       `json:"manual_redirect"`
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
