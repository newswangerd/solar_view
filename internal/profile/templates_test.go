package profile

import (
	"encoding/json"
	"testing"
)

// schemaDefaults returns the top-level "default" values of a config schema.
func schemaDefaults(t *testing.T, schema json.RawMessage) map[string]any {
	t.Helper()
	var s struct {
		Properties map[string]struct {
			Default any `json:"default"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &s); err != nil {
		t.Fatalf("schema: %v", err)
	}
	cfg := map[string]any{}
	for k, p := range s.Properties {
		if p.Default != nil {
			cfg[k] = p.Default
		}
	}
	return cfg
}

// TestTemplateExpressionsRunWithDefaults checks that each template's
// expression evaluates against the preview samples using its schema
// defaults as cfg. Expressions are never templated.
func TestTemplateExpressionsRunWithDefaults(t *testing.T) {
	templates, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) == 0 {
		t.Fatal("no templates loaded")
	}
	_, samples := PreviewSamples(50)
	for _, tpl := range templates {
		cfg := schemaDefaults(t, tpl.ConfigSchema)
		if _, err := CheckPower(tpl.Profile.PowerExpression, cfg, samples); err != nil {
			t.Errorf("%s: %q: %v", tpl.Name, tpl.Profile.PowerExpression, err)
		}
	}
}

func TestSpaceHeaterTemplateScalesWithTemperature(t *testing.T) {
	templates, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range templates {
		if tpl.Name != "space-heater" {
			continue
		}
		cfg := schemaDefaults(t, tpl.ConfigSchema) // 2000 W, off ≥ 15 °C, full on ≤ 0 °C
		_, samples := PreviewSamples(50)           // −5, 10, 25 °C
		got, err := CheckPower(tpl.Profile.PowerExpression, cfg, samples)
		if err != nil {
			t.Fatal(err)
		}
		// 10 °C is 1/3 of the way from 15 to 0 → 20 of 60 minutes → 666.67 W.
		want := []float64{2000, 2000.0 / 3, 0}
		for i := range want {
			if d := got[i] - want[i]; d > 1e-6 || d < -1e-6 {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
		return
	}
	t.Fatal("space-heater template not found")
}
