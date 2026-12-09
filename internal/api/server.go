// Package api is the HTTP server: JSON API under /api and the embedded SPA.
// See docs/spec/08-api.md.
package api

import (
	"io/fs"
	"log/slog"
	"net/http"
	"sync"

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
	OAuth      *plugin.OAuth
	UI         fs.FS // built UI (embedded, or os.DirFS in dev mode)
	Log        *slog.Logger

	baseURLMu sync.Mutex
	baseURL   string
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

// BaseURL returns the most recent request's scheme and host, or a localhost
// default. Used in alert messages.
func (s *Server) BaseURL() string {
	s.baseURLMu.Lock()
	defer s.baseURLMu.Unlock()
	if s.baseURL == "" {
		return "http://localhost:8080"
	}
	return s.baseURL
}

// requestBaseURL returns the scheme and host of a request.
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (s *Server) recordBaseURL(r *http.Request) {
	if r.Host == "" {
		return
	}
	s.baseURLMu.Lock()
	s.baseURL = requestBaseURL(r)
	s.baseURLMu.Unlock()
}
