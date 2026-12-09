package api

import "net/http"

// routes registers every endpoint from docs/spec/08-api.md.
func (s *Server) routes(mux *http.ServeMux) {
	// System and auth (M1, M2)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/session", s.getSession)
	mux.HandleFunc("POST /api/setup", s.postSetup)
	mux.HandleFunc("POST /api/login", s.postLogin)
	mux.HandleFunc("POST /api/logout", s.postLogout)
	mux.HandleFunc("PUT /api/password", s.putPassword)
	mux.HandleFunc("GET /api/timezone", s.getTimezone)

	// Plugins and instances (M3, M4)
	mux.HandleFunc("GET /api/plugins", s.listPlugins)
	mux.HandleFunc("GET /api/plugin-instances", s.listInstances)
	mux.HandleFunc("POST /api/plugin-instances", s.createInstance)
	mux.HandleFunc("GET /api/plugin-instances/{id}", s.getInstance)
	mux.HandleFunc("PUT /api/plugin-instances/{id}", s.updateInstance)
	mux.HandleFunc("DELETE /api/plugin-instances/{id}", s.deleteInstance)
	mux.HandleFunc("POST /api/plugin-instances/{id}/test", s.testInstance)

	// OAuth (plugin instances)
	mux.HandleFunc("GET /api/plugin-instances/{id}/oauth", s.getInstanceOAuth)
	mux.HandleFunc("POST /api/plugin-instances/{id}/oauth/start", s.startInstanceOAuth)
	mux.HandleFunc("POST /api/plugin-instances/{id}/oauth/complete", s.completeInstanceOAuth)
	mux.HandleFunc("DELETE /api/plugin-instances/{id}/oauth", s.disconnectInstanceOAuth)
	mux.HandleFunc("GET /api/oauth/callback", s.oauthCallback)

	// Power plants (M4, M5, M7, M10)
	mux.HandleFunc("GET /api/power-plants", s.listPlants)
	mux.HandleFunc("POST /api/power-plants", s.createPlant)
	mux.HandleFunc("GET /api/power-plants/{id}", s.getPlant)
	mux.HandleFunc("PUT /api/power-plants/{id}", s.updatePlant)
	mux.HandleFunc("DELETE /api/power-plants/{id}", s.deletePlant)
	mux.HandleFunc("GET /api/power-plants/{id}/snapshots", s.getSnapshots)
	mux.HandleFunc("GET /api/power-plants/{id}/weather", s.getWeather)
	mux.HandleFunc("GET /api/power-plants/{id}/forecast", s.getForecast)
	mux.HandleFunc("POST /api/power-plants/{id}/forecast/run", s.runForecast)
	mux.HandleFunc("POST /api/power-plants/{id}/backfill", s.backfillPlantHistory)
	mux.HandleFunc("GET /api/power-plants/{id}/accuracy", s.getAccuracy)
	mux.HandleFunc("GET /api/power-plants/{id}/base-load", s.getBaseLoad)
	mux.HandleFunc("GET /api/power-plants/{id}/alerts", s.getPlantAlerts)

	// Load profiles (M4, M7, M9)
	mux.HandleFunc("GET /api/power-plants/{id}/load-profiles", s.listProfiles)
	mux.HandleFunc("POST /api/power-plants/{id}/load-profiles", s.createProfile)
	mux.HandleFunc("PUT /api/power-plants/{id}/load-profiles/order", s.orderProfiles)
	mux.HandleFunc("PUT /api/load-profiles/{id}", s.updateProfile)
	mux.HandleFunc("GET /api/load-profiles/{id}", s.getProfile)
	mux.HandleFunc("DELETE /api/load-profiles/{id}", s.deleteProfile)
	mux.HandleFunc("POST /api/load-profiles/{id}/resume", s.resumeProfile)
	mux.HandleFunc("POST /api/load-profiles/validate-power-expression", s.validatePowerExpression)
	mux.HandleFunc("GET /api/builtin-profiles", s.listBuiltinProfiles)
	mux.HandleFunc("GET /api/load-profile-templates", s.listTemplates)
	mux.HandleFunc("POST /api/load-profile-templates/{name}/instantiate", s.instantiateTemplate)

	// Alerts (M8)
	mux.HandleFunc("GET /api/alerts", s.listAlerts)
	mux.HandleFunc("GET /api/alerts/{id}", s.getAlert)

	// Scenarios
	mux.HandleFunc("GET /api/power-plants/{id}/scenarios", s.listScenarios)
	mux.HandleFunc("POST /api/power-plants/{id}/scenarios", s.createScenario)
	mux.HandleFunc("GET /api/scenarios/{id}", s.getScenario)
	mux.HandleFunc("PUT /api/scenarios/{id}", s.updateScenario)
	mux.HandleFunc("DELETE /api/scenarios/{id}", s.deleteScenario)
	mux.HandleFunc("POST /api/scenarios/{id}/simulate", s.simulateScenario)
	mux.HandleFunc("POST /api/scenarios/{id}/activate", s.activateScenario)
	mux.HandleFunc("POST /api/scenarios/{id}/deactivate", s.deactivateScenario)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": s.Version})
}
