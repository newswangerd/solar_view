package profile

import (
	"testing"
	"time"

	"solarview/internal/model"
)

func at(hour, minute int) time.Time {
	return time.Date(2026, 6, 21, hour, minute, 0, 0, time.UTC)
}

func TestInWindows(t *testing.T) {
	day := []model.TimeWindow{{Start: "10:00", End: "16:00"}}
	for _, c := range []struct {
		hour, minute int
		want         bool
	}{{9, 59, false}, {10, 0, true}, {15, 59, true}, {16, 0, false}} {
		if got := InWindows(day, at(c.hour, c.minute)); got != c.want {
			t.Errorf("10-16 at %02d:%02d = %v, want %v", c.hour, c.minute, got, c.want)
		}
	}
	cross := []model.TimeWindow{{Start: "22:00", End: "06:00"}}
	for _, c := range []struct {
		hour, minute int
		want         bool
	}{{23, 0, true}, {5, 59, true}, {6, 0, false}, {12, 0, false}} {
		if got := InWindows(cross, at(c.hour, c.minute)); got != c.want {
			t.Errorf("22-06 at %02d:%02d = %v, want %v", c.hour, c.minute, got, c.want)
		}
	}
	if !InWindows(nil, at(3, 0)) {
		t.Error("empty window list should always match")
	}
	if !InWindows([]model.TimeWindow{{Start: "00:00", End: "24:00"}}, at(12, 0)) {
		t.Error("00:00-24:00 should always match")
	}
	if InWindows([]model.TimeWindow{{Start: "24:00", End: "24:00"}}, at(12, 0)) {
		t.Error("start == end should never match")
	}
}

func TestInstantiateTemplates(t *testing.T) {
	templates, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	for _, tpl := range templates {
		t.Run(tpl.Name, func(t *testing.T) {
			cfg := schemaDefaults(t, tpl.ConfigSchema)
			p, err := Instantiate(tpl, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if p.PowerExpression != tpl.Profile.PowerExpression {
				t.Fatalf("power expression changed: %q", p.PowerExpression)
			}
			if p.Template != tpl.Name {
				t.Fatalf("template = %q", p.Template)
			}
			for k, v := range cfg {
				if p.Config[k] != v {
					t.Fatalf("config %s = %v, want %v", k, p.Config[k], v)
				}
			}
			if errs := p.Validate(); len(errs) > 0 {
				t.Fatalf("validation: %v", errs)
			}
			if len(tpl.Bindings) > 0 && p.MaxEnergy == nil && tpl.Bindings["max_energy.amount_wh"] != "" {
				t.Fatal("max_energy binding was not applied")
			}
		})
	}
}
