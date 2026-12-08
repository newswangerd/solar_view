package plugin

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// FillConfigDefaults returns a copy of cfg with top-level schema defaults for
// missing properties. Secrets are left as provided.
func FillConfigDefaults(schema json.RawMessage, cfg map[string]any) map[string]any {
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	if len(schema) == 0 {
		return out
	}
	var doc map[string]any
	if err := json.Unmarshal(schema, &doc); err != nil {
		return out
	}
	fillDefaultsObject(doc, out)
	return out
}

func fillDefaultsObject(schema, cfg map[string]any) {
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
				cfg[name] = def
				v = def
				present = true
			}
		}
		if present && prop["type"] == "object" {
			if child, ok := v.(map[string]any); ok {
				fillDefaultsObject(prop, child)
			}
		}
	}
}

// SchemaFieldErrors validates v against schema and returns a map from JSON
// pointer (e.g. "/url") to the first error message at that location.
func SchemaFieldErrors(schema interface{ Validate(any) error }, v any) map[string]string {
	if schema == nil {
		return nil
	}
	err := schema.Validate(v)
	if err == nil {
		return nil
	}
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return map[string]string{"": err.Error()}
	}
	out := map[string]string{}
	printer := message.NewPrinter(language.English)
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		ptr := ""
		if len(e.InstanceLocation) > 0 {
			ptr = "/" + strings.Join(e.InstanceLocation, "/")
		}
		if _, exists := out[ptr]; !exists {
			out[ptr] = e.ErrorKind.LocalizedString(printer)
		}
	}
	walk(ve)
	return out
}
