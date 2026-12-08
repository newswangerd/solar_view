package plugin

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"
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
		bundledVersion, err := manifestVersion(bundled, e.Name())
		if err != nil {
			return nil, fmt.Errorf("bundled plugin %s: %w", e.Name(), err)
		}
		installedPath := filepath.Join(pluginDir, e.Name())
		installedIndex := filepath.Join(installedPath, "index.js")
		if _, err := os.Stat(installedIndex); os.IsNotExist(err) {
			if err := copyDir(bundled, e.Name(), installedPath); err != nil {
				return nil, fmt.Errorf("installing bundled plugin %s: %w", e.Name(), err)
			}
			log.Info("bundled plugin installed", "plugin", e.Name(), "version", bundledVersion)
			continue
		} else if err != nil {
			return nil, err
		}

		installedVersion, err := installedManifestVersion(installedIndex)
		if err != nil {
			installedVersion = "0.0.0"
		}
		if CompareVersions(bundledVersion, installedVersion) > 0 {
			if err := os.MkdirAll(backupDir, 0o700); err != nil {
				return nil, fmt.Errorf("creating plugin backup directory: %w", err)
			}
			backup := filepath.Join(backupDir,
				fmt.Sprintf("%s-%s-%d", e.Name(), installedVersion, time.Now().Unix()))
			if err := os.Rename(installedPath, backup); err != nil {
				return nil, fmt.Errorf("backing up plugin %s: %w", e.Name(), err)
			}
			if err := copyDir(bundled, e.Name(), installedPath); err != nil {
				return nil, fmt.Errorf("updating bundled plugin %s: %w", e.Name(), err)
			}
			log.Info("bundled plugin updated", "plugin", e.Name(),
				"old_version", installedVersion, "new_version", bundledVersion)
		}
	}
	return names, nil
}

func manifestVersion(fsys fs.FS, name string) (string, error) {
	src, err := fs.ReadFile(fsys, name+"/index.js")
	if err != nil {
		return "", err
	}
	prog, err := Compile(name, string(src))
	if err != nil {
		return "", err
	}
	m, _, err := LoadManifest(prog, name)
	if err != nil {
		return "", err
	}
	return m.Version, nil
}

func installedManifestVersion(indexPath string) (string, error) {
	src, err := os.ReadFile(indexPath)
	if err != nil {
		return "", err
	}
	name := filepath.Base(filepath.Dir(indexPath))
	prog, err := Compile(name, string(src))
	if err != nil {
		return "", err
	}
	m, _, err := LoadManifest(prog, name)
	if err != nil {
		return "", err
	}
	return m.Version, nil
}

// copyDir copies dir from src into dst (files 0644, dirs 0755).
func copyDir(src fs.FS, dir, dst string) error {
	return fs.WalkDir(src, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(src, path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
