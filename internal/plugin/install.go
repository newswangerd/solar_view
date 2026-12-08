package plugin

import (
	"fmt"
	"io/fs"
	"log/slog"
)

// InstallBundled copies bundled plugins into pluginDir on first run and
// replaces installed copies when the bundled version is newer, moving the
// old copy to backupDir. It returns the set of bundled plugin names.
// See docs/spec/03-plugins.md § Bundled plugins: install and update.
func InstallBundled(bundled fs.FS, pluginDir, backupDir string, log *slog.Logger) (map[string]bool, error) {
	names := map[string]bool{}
	entries, err := fs.ReadDir(bundled, ".")
	if err != nil {
		return nil, fmt.Errorf("reading bundled plugins: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := fs.Stat(bundled, e.Name()+"/index.js"); err != nil {
			continue
		}
		names[e.Name()] = true
		// TODO(M3): for each bundled plugin:
		//   - read bundled version (Compile + LoadManifest on the embedded source)
		//   - not installed → copyDir
		//   - installed version (load failure = "0.0.0") < bundled →
		//       os.Rename to <backupDir>/<name>-<oldVersion>-<unixSeconds>, then copyDir
		//   - otherwise leave it
	}
	return names, nil
}

// copyDir copies dir from src into dst (files 0644, dirs 0755).
func copyDir(src fs.FS, dir, dst string) error {
	// TODO(M3)
	return fmt.Errorf("plugin: copyDir not implemented")
}
