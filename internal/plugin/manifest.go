package plugin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/dop251/goja"
	"github.com/santhosh-tekuri/jsonschema/v6"

	"solarview/internal/model"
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

// LoadManifest runs the program in a loading-mode runtime (host functions
// throw), validates module.exports.manifest and required functions, and
// compiles the config schema. dirName is the plugin's directory name.
func LoadManifest(prog *goja.Program, dirName string) (model.PluginManifest, *jsonschema.Schema, error) {
	// TODO(M3): newRuntime(loadingMode) → RunProgram → read module.exports;
	// export manifest via JSON round-trip; ValidateManifest; check required
	// functions are callable (goja.AssertFunction); compile schema with
	// CompileSchema.
	return model.PluginManifest{}, nil, fmt.Errorf("plugin: LoadManifest not implemented")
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
	case len(m.Title) == 0 || len(m.Title) > 100:
		return fmt.Errorf("manifest title must be 1-100 characters")
	case len(m.Description) > 500:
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
		out[i], _ = strconv.Atoi(p)
	}
	return out
}
