package plugin

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/dop251/goja"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"solarview/internal/model"
	"solarview/internal/secrets"
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	versionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

// requiredFunctions lists the functions each plugin type must export.
var requiredFunctions = map[string][]string{
	model.PluginTypeInverter:       {"fetch"},
	model.PluginTypeWeather:        {"fetch"},
	model.PluginTypeLoadController: {"apply"},
	model.PluginTypeAlert:          {"send"},
}

// Compile compiles index.js source.
func Compile(name, src string) (*goja.Program, error) {
	return goja.Compile(name+"/index.js", src, false)
}

// loadManifestAndFunctions runs the program in a loading-mode runtime (host
// functions throw) and extracts the manifest and the set of exported
// functions.
func loadManifestAndFunctions(prog *goja.Program, dirName string) (model.PluginManifest, *jsonschema.Schema, map[string]bool, error) {
	vm := goja.New()
	vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))
	if err := installHostAPI(vm, hostEnv{loading: true, pluginName: dirName}); err != nil {
		return model.PluginManifest{}, nil, nil, err
	}
	if _, err := vm.RunProgram(prog); err != nil {
		return model.PluginManifest{}, nil, nil, fmt.Errorf("running plugin: %w", err)
	}
	exportsVal := vm.Get("module").ToObject(vm).Get("exports")
	if exportsVal == nil || goja.IsUndefined(exportsVal) || goja.IsNull(exportsVal) {
		return model.PluginManifest{}, nil, nil, fmt.Errorf("plugin did not assign module.exports")
	}
	exports := exportsVal.ToObject(vm)

	funcs := map[string]bool{}
	for _, key := range exports.Keys() {
		if _, ok := goja.AssertFunction(exports.Get(key)); ok {
			funcs[key] = true
		}
	}

	manifestVal := exports.Get("manifest")
	if manifestVal == nil || goja.IsUndefined(manifestVal) || goja.IsNull(manifestVal) {
		return model.PluginManifest{}, nil, nil, fmt.Errorf("plugin did not export a manifest")
	}
	raw, err := json.Marshal(manifestVal.Export())
	if err != nil {
		return model.PluginManifest{}, nil, nil, fmt.Errorf("encoding manifest: %w", err)
	}
	var manifest model.PluginManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return model.PluginManifest{}, nil, nil, fmt.Errorf("decoding manifest: %w", err)
	}
	if err := ValidateManifest(manifest, dirName); err != nil {
		return model.PluginManifest{}, nil, nil, err
	}
	for _, fn := range requiredFunctions[manifest.Type] {
		if !funcs[fn] {
			return model.PluginManifest{}, nil, nil, fmt.Errorf("plugin type %q must export a %s function", manifest.Type, fn)
		}
	}
	schema, err := CompileSchema(manifest.Name, manifest.ConfigSchema)
	if err != nil {
		return model.PluginManifest{}, nil, nil, err
	}
	if manifest.OAuth != nil {
		manifest.OAuth.ApplyDefaults()
		secretFields, err := secrets.SecretFields(manifest.ConfigSchema)
		if err != nil {
			return model.PluginManifest{}, nil, nil, err
		}
		if err := ValidateOAuth(manifest.OAuth, manifest.ConfigSchema, secretFields); err != nil {
			return model.PluginManifest{}, nil, nil, err
		}
	}
	return manifest, schema, funcs, nil
}

// LoadManifest runs the program in a loading-mode runtime (host functions
// throw), validates module.exports.manifest and required functions, and
// compiles the config schema. dirName is the plugin's directory name.
func LoadManifest(prog *goja.Program, dirName string) (model.PluginManifest, *jsonschema.Schema, error) {
	m, s, _, err := loadManifestAndFunctions(prog, dirName)
	return m, s, err
}

// ValidateManifest checks the manifest rules in docs/spec/03-plugins.md.
func ValidateManifest(m model.PluginManifest, dirName string) error {
	switch {
	case !nameRe.MatchString(m.Name):
		return fmt.Errorf("manifest name %q is invalid", m.Name)
	case m.Name != dirName:
		return fmt.Errorf("manifest name %q does not match directory %q", m.Name, dirName)
	case !versionRe.MatchString(m.Version):
		return fmt.Errorf("manifest version %q must be MAJOR.MINOR.PATCH", m.Version)
	case requiredFunctions[m.Type] == nil:
		return fmt.Errorf("manifest type %q is invalid", m.Type)
	case utf8.RuneCountInString(m.Title) == 0 || utf8.RuneCountInString(m.Title) > 100:
		return fmt.Errorf("manifest title must be 1-100 characters")
	case utf8.RuneCountInString(m.Description) > 500:
		return fmt.Errorf("manifest description must be at most 500 characters")
	}
	return nil
}

// CompileSchema compiles a config_schema (must be {"type":"object",...}).
func CompileSchema(name string, raw []byte) (*jsonschema.Schema, error) {
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("config_schema: %w", err)
	}
	obj, ok := doc.(map[string]any)
	if !ok || obj["type"] != "object" {
		return nil, fmt.Errorf("config_schema must be an object schema")
	}
	c := jsonschema.NewCompiler()
	url := "mem://plugins/" + name + "/config_schema.json"
	if err := c.AddResource(url, doc); err != nil {
		return nil, fmt.Errorf("config_schema: %w", err)
	}
	return c.Compile(url)
}

// CompareVersions compares MAJOR.MINOR.PATCH strings: -1, 0 or 1.
// Invalid versions compare as 0.0.0.
func CompareVersions(a, b string) int {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseVersion(v string) [3]int {
	var out [3]int
	if !versionRe.MatchString(v) {
		return out
	}
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = parseSmallInt(p)
	}
	return out
}

func parseSmallInt(s string) (int, error) {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, fmt.Errorf("not a digit")
		}
		n = n*10 + int(c-'0')
	}
	return n, nil
}
