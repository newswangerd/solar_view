package builtin

import (
	"encoding/json"
	"fmt"

	"solarview/internal/profile"
)

func init() {
	Register(Definition{
		Name:        "constant-base-load",
		Title:       "Constant base load",
		Description: "Always-on loads (fridge, router, pumps) drawing a fixed amount of power. Replaces the learned base load.",
		Kind:        KindBaseLoad,
		Mandatory:   true,
		ConfigSchema: json.RawMessage(`{
			"type": "object",
			"properties": {
				"power_w": { "type": "number", "title": "Power (W)", "minimum": 0, "default": 300 }
			},
			"required": ["power_w"],
			"additionalProperties": false
		}`),
		New: newConstantBaseLoad,
	})
}

type constantBaseLoad struct {
	powerW float64
}

func newConstantBaseLoad(config json.RawMessage) (Instance, error) {
	var c struct {
		PowerW *float64 `json:"power_w"`
	}
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	if c.PowerW == nil || *c.PowerW < 0 {
		return nil, fmt.Errorf("power_w must be >= 0")
	}
	return constantBaseLoad{powerW: *c.PowerW}, nil
}

func (c constantBaseLoad) PowerW(profile.Env) float64 { return c.powerW }
