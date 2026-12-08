package profile

import (
	"embed"
	"encoding/json"
	"fmt"

	"solarview/internal/model"
)

//go:embed templates/*.json
var templatesFS embed.FS

// Template is a load profile template. See docs/spec/06-forecast.md § Templates.
type Template struct {
	Name         string            `json:"name"`
	Title        string            `json:"title"`
	Description  string            `json:"description"`
	ConfigSchema json.RawMessage   `json:"config_schema"`
	Profile      model.LoadProfile `json:"profile"`
	Bindings     map[string]string `json:"bindings"` // target field → config key
}

// Templates loads all embedded templates, sorted by file name.
func Templates() ([]Template, error) {
	entries, err := templatesFS.ReadDir("templates")
	if err != nil {
		return nil, err
	}
	out := make([]Template, 0, len(entries))
	for _, e := range entries {
		b, err := templatesFS.ReadFile("templates/" + e.Name())
		if err != nil {
			return nil, err
		}
		var t Template
		if err := json.Unmarshal(b, &t); err != nil {
			return nil, fmt.Errorf("template %s: %w", e.Name(), err)
		}
		out = append(out, t)
	}
	return out, nil
}

// Instantiate validates config against the template schema and returns a
// draft profile with bindings applied. Supported binding targets:
// "power_w", "max_energy.amount_wh", "min_state_of_charge_pct".
func Instantiate(t Template, config map[string]any) (model.LoadProfile, error) {
	// TODO(M7)
	return model.LoadProfile{}, fmt.Errorf("profile: Instantiate not implemented")
}
