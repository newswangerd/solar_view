package api

import "net/http"

// routes registers every endpoint from docs/spec/08-api.md. Handlers that
// are not implemented yet point at notImplemented; replace them milestone
// by milestone (add new handler files: auth_handlers.go, plugin_handlers.go,
// plant_handlers.go, profile_handlers.go, alert_handlers.go).
func (s *Server) routes(mux *http.ServeMux) {
	// System and auth (M1, M2)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/session", notImplemented)
	mux.HandleFunc("POST /api/setup", notImplemented)
	mux.HandleFunc("POST /api/login", notImplemented)
	mux.HandleFunc("POST /api/logout", notImplemented)
	mux.HandleFunc("PUT /api/password", notImplemented)
	mux.HandleFunc("GET /api/timezone", notImplemented)

	// Plugins and instances (M3, M4)
	mux.HandleFunc("GET /api/plugins", notImplemented)
	mux.HandleFunc("GET /api/plugin-instances", notImplemented)
	mux.HandleFunc("POST /api/plugin-instances", notImplemented)
	mux.HandleFunc("GET /api/plugin-instances/{id}", notImplemented)
	mux.HandleFunc("PUT /api/plugin-instances/{id}", notImplemented)
	mux.HandleFunc("DELETE /api/plugin-instances/{id}", notImplemented)
	mux.HandleFunc("POST /api/plugin-instances/{id}/test", notImplemented)

	// Power plants (M4, M5, M7, M10)
	mux.HandleFunc("GET /api/power-plants", notImplemented)
	mux.HandleFunc("POST /api/power-plants", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}", notImplemented)
	mux.HandleFunc("PUT /api/power-plants/{id}", notImplemented)
	mux.HandleFunc("DELETE /api/power-plants/{id}", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/snapshots", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/weather", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/forecast", notImplemented)
	mux.HandleFunc("POST /api/power-plants/{id}/forecast/run", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/accuracy", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/base-load", notImplemented)
	mux.HandleFunc("GET /api/power-plants/{id}/alerts", notImplemented)

	// Load profiles (M4, M7, M9)
	mux.HandleFunc("GET /api/power-plants/{id}/load-profiles", notImplemented)
	mux.HandleFunc("POST /api/power-plants/{id}/load-profiles", notImplemented)
	mux.HandleFunc("PUT /api/power-plants/{id}/load-profiles/order", notImplemented)
	mux.HandleFunc("PUT /api/load-profiles/{id}", notImplemented)
	mux.HandleFunc("DELETE /api/load-profiles/{id}", notImplemented)
	mux.HandleFunc("POST /api/load-profiles/{id}/resume", notImplemented)
	mux.HandleFunc("POST /api/load-profiles/validate-power-expression", notImplemented)
	mux.HandleFunc("GET /api/builtin-profiles", notImplemented)
	mux.HandleFunc("GET /api/load-profile-templates", notImplemented)
	mux.HandleFunc("POST /api/load-profile-templates/{name}/instantiate", notImplemented)

	// Alerts (M8)
	mux.HandleFunc("GET /api/alerts", notImplemented)
	mux.HandleFunc("GET /api/alerts/{id}", notImplemented)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version})
}
