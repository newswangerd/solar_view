// Package api is the HTTP server: JSON API under /api and the embedded SPA.
// See docs/spec/08-api.md.
package api

import (
	"io/fs"
	"log/slog"
	"net/http"

	"solarview/internal/alert"
	"solarview/internal/auth"
	"solarview/internal/control"
	"solarview/internal/forecast"
	"solarview/internal/ingest"
	"solarview/internal/plugin"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

// Server holds the API's dependencies.
type Server struct {
	Version    string
	Store      *store.Store
	Auth       *auth.Service
	Box        *secrets.Box
	Registry   *plugin.Registry
	Host       *plugin.Host
	Runner     *forecast.Runner
	Scheduler  *ingest.Scheduler
	Alerts     *alert.Manager
	Controller *control.Controller
	UI         fs.FS // built UI (embedded, or os.DirFS in dev mode)
	Log        *slog.Logger
}

// Handler returns the complete HTTP handler with middleware applied.
func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	s.routes(api)

	root := http.NewServeMux()
	root.Handle("/api/", s.csrf(s.requireAuth(api)))
	root.Handle("/", s.spa())

	return s.recoverer(s.logRequests(securityHeaders(root)))
}
