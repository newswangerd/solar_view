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
// draft profile. The power expression is copied UNCHANGED — it reads its
// values from `cfg` at evaluation time; never substitute into it.
//  1. fill schema defaults into config, validate against config_schema;
//  2. copy profile; set Config = config and ConfigSchema = t.ConfigSchema;
//  3. CheckPower(PowerExpression, Config, PreviewSamples(50)) must succeed;
//  4. apply bindings. Supported targets: "max_energy.amount_wh" (also sets
//     period "day"), "min_state_of_charge_pct".
//
// See docs/spec/06-forecast.md § Templates.
func Instantiate(t Template, config map[string]any) (model.LoadProfile, error) {
	cfg := FillDefaults(t.ConfigSchema, config)
	if err := ValidateConfig(t.ConfigSchema, cfg); err != nil {
		return model.LoadProfile{}, &TemplateInstantiationError{Message: JoinFieldError(err)}
	}

	p := t.Profile
	p.Hours = append([]model.TimeWindow(nil), t.Profile.Hours...)
	p.Config = cloneMap(cfg)
	p.ConfigSchema = t.ConfigSchema
	p.ID = ""
	p.PowerPlantID = ""
	p.Priority = 0
	if p.MaxEnergy != nil {
		me := *p.MaxEnergy
		p.MaxEnergy = &me
	}

	if _, err := CheckPower(p.PowerExpression, p.Config, previewSamples50()); err != nil {
		return model.LoadProfile{}, &TemplateInstantiationError{Message: "power expression: " + err.Error()}
	}

	for target, key := range t.Bindings {
		v, ok := p.Config[key]
		if !ok {
			return model.LoadProfile{}, &TemplateInstantiationError{Message: fmt.Sprintf("binding %s: config key %q is missing", target, key)}
		}
		f, ok := toFloat(v)
		if !ok {
			return model.LoadProfile{}, &TemplateInstantiationError{Message: fmt.Sprintf("binding %s: config key %q is not a number", target, key)}
		}
		switch target {
		case "max_energy.amount_wh":
			p.MaxEnergy = &model.EnergyLimit{AmountWh: f, Period: model.EnergyPeriodDay}
		case "min_state_of_charge_pct":
			p.MinStateOfChargePct = f
		default:
			return model.LoadProfile{}, &TemplateInstantiationError{Message: "unknown binding target " + target}
		}
	}

	p.Template = t.Name
	return p, nil
}

func previewSamples50() []Data {
	_, samples := PreviewSamples(50)
	return samples
}
