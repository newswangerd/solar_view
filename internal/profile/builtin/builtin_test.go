package builtin

import (
	"encoding/json"
	"testing"

	"solarview/internal/profile"
)

func TestConstantBaseLoad(t *testing.T) {
	inst, def, err := Instantiate("constant-base-load", map[string]any{"power_w": 250.0})
	if err != nil {
		t.Fatal(err)
	}
	if def.Kind != KindBaseLoad || !def.Mandatory {
		t.Fatalf("definition = %+v", def)
	}
	if got := inst.PowerW(profile.NewEnv(nil, profile.Data{Hour: 3})); got != 250 {
		t.Fatalf("PowerW = %v, want 250", got)
	}

	if _, _, err := Instantiate("constant-base-load", map[string]any{"power_w": -1.0}); err == nil {
		t.Fatal("expected error for negative power")
	}
	if _, _, err := Instantiate("nope", nil); err == nil {
		t.Fatal("expected error for unknown built-in")
	}
}

func TestEveryDefinitionHasValidSchemaJSON(t *testing.T) {
	for _, d := range List() {
		var v map[string]any
		if err := json.Unmarshal(d.ConfigSchema, &v); err != nil || v["type"] != "object" {
			t.Errorf("%s: config_schema must be a JSON object schema (err=%v)", d.Name, err)
		}
	}
}
