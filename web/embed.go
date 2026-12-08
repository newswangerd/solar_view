// Package web embeds the built Vue.js UI (web/dist) into the binary.
// The Vue project lives in this directory; `make ui` builds it into dist/.
// See docs/spec/09-ui.md and docs/spec/08-api.md § SPA serving.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built UI rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a constant path embedded above
	}
	return sub
}
