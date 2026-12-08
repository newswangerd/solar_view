// Package plugins embeds the bundled plugins into the binary.
// Each subdirectory is one plugin with an index.js entry point.
// See docs/spec/03-plugins.md § Bundled plugins.
package plugins

import "embed"

// FS holds the bundled plugin directories. embed.go itself is also present
// at the root; InstallBundled only considers directories containing index.js.
//
//go:embed all:*
var FS embed.FS
