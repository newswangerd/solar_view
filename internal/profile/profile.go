// Package profile implements load profile rules: hours windows, expr
// conditions and templates. It is pure: no I/O.
// See docs/spec/06-forecast.md § Load profile rules.
package profile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"solarview/internal/model"
)

// InWindows reports whether local falls within any window. Empty = always.
func InWindows(windows []model.TimeWindow, local time.Time) bool {
	if len(windows) == 0 {
		return true
	}
	m := local.Hour()*60 + local.Minute()
	for _, w := range windows {
		s, err1 := ParseHHMM(w.Start)
		e, err2 := ParseHHMM(w.End)
		if err1 != nil || err2 != nil {
			continue
		}
		if s < e {
			if m >= s && m < e {
				return true
			}
		} else if s > e {
			if m >= s || m < e {
				return true
			}
		}
	}
	return false
}

// ParseHHMM parses "HH:MM" (or "24:00") into minutes since midnight.
func ParseHHMM(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	hh := int(s[0]-'0')*10 + int(s[1]-'0')
	mm := int(s[3]-'0')*10 + int(s[4]-'0')
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' ||
		s[3] < '0' || s[3] > '9' || s[4] < '0' || s[4] > '9' {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	if mm > 59 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	if hh == 24 {
		if mm != 0 {
			return 0, fmt.Errorf("invalid time %q", s)
		}
		return 1440, nil
	}
	if hh > 23 {
		return 0, fmt.Errorf("invalid time %q", s)
	}
	return hh*60 + mm, nil
}

// FillDefaults returns a copy of cfg with the schema's default values filled
// in for missing properties (recursively for object properties).
func FillDefaults(schema json.RawMessage, cfg map[string]any) map[string]any {
	out := cloneMap(cfg)
	if out == nil {
		out = map[string]any{}
	}
	if len(schema) == 0 {
		return out
	}
	var doc map[string]any
	if err := json.Unmarshal(schema, &doc); err != nil {
		return out
	}
	fillObjectDefaults(doc, out)
	return out
}

func fillObjectDefaults(schema, cfg map[string]any) {
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	for name, raw := range props {
		prop, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		v, present := cfg[name]
		if !present || v == nil {
			if def, ok := prop["default"]; ok {
				cfg[name] = deepCopyJSON(def)
				v = cfg[name]
				present = true
			}
		}
		if present && prop["type"] == "object" {
			if child, ok := v.(map[string]any); ok {
				fillObjectDefaults(prop, child)
			}
		}
	}
}

// ValidateConfig validates cfg against a JSON Schema.
func ValidateConfig(schema json.RawMessage, cfg map[string]any) error {
	if len(schema) == 0 {
		return nil
	}
	compiled, err := compileConfigSchema(schema)
	if err != nil {
		return err
	}
	return compiled.Validate(jsonValue(cfg))
}

func cloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCopyJSON(v)
	}
	return out
}

func deepCopyJSON(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = deepCopyJSON(e)
		}
		return out
	default:
		return v
	}
}

func jsonValue(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return map[string]any{}
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func compileConfigSchema(raw json.RawMessage) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("config schema: %w", err)
	}
	c := jsonschema.NewCompiler()
	const url = "mem://profiles/config_schema.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("config schema: %w", err)
	}
	return c.Compile(url)
}

// TemplateInstantiationError carries a human-readable config validation error.
type TemplateInstantiationError struct{ Message string }

func (e *TemplateInstantiationError) Error() string { return e.Message }

// HasTemplate reports whether name is a shipped template.
func HasTemplate(name string) bool {
	templates, err := Templates()
	if err != nil {
		return false
	}
	for _, t := range templates {
		if t.Name == name {
			return true
		}
	}
	return false
}

// JoinFieldError makes a stable message from schema error text.
func JoinFieldError(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimSpace(err.Error())
}
