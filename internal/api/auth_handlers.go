package api

import (
	"errors"
	"net/http"
	"strconv"

	"solarview/internal/auth"
	"solarview/internal/tz"
)

func (s *Server) sessionToken(r *http.Request) string {
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	setupRequired, err := s.Store.HasUser(r.Context())
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	setupRequired = !setupRequired
	authenticated := false
	if !setupRequired && s.Auth != nil {
		ok, err := s.Auth.Check(r.Context(), s.sessionToken(r))
		if err != nil {
			s.writeInternal(w, r, err)
			return
		}
		authenticated = ok
	}
	writeJSON(w, http.StatusOK, map[string]bool{
		"authenticated":  authenticated,
		"setup_required": setupRequired,
	})
}

func (s *Server) postSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	token, err := s.Auth.Setup(r.Context(), body.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrAlreadySetUp):
			writeError(w, http.StatusConflict, "already_set_up", "the app is already set up", nil)
		case errors.Is(err, auth.ErrPasswordTooShort):
			writeValidation(w, "invalid password", map[string]string{"password": err.Error()})
		default:
			s.writeInternal(w, r, err)
		}
		return
	}
	auth.SetCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) postLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	token, err := s.Auth.Login(r.Context(), body.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrTooManyAttempts):
			writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed login attempts; try again later", nil)
		case errors.Is(err, auth.ErrBadPassword):
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid password", nil)
		default:
			s.writeInternal(w, r, err)
		}
		return
	}
	auth.SetCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) postLogout(w http.ResponseWriter, r *http.Request) {
	if token := s.sessionToken(r); token != "" {
		if err := s.Auth.Logout(r.Context(), token); err != nil {
			s.writeInternal(w, r, err)
			return
		}
	}
	auth.ClearCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	err := s.Auth.ChangePassword(r.Context(), s.sessionToken(r), body.CurrentPassword, body.NewPassword)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrBadPassword):
			writeValidation(w, "invalid password", map[string]string{"current_password": "is incorrect"})
		case errors.Is(err, auth.ErrPasswordTooShort):
			writeValidation(w, "invalid password", map[string]string{"new_password": err.Error()})
		default:
			s.writeInternal(w, r, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getTimezone(w http.ResponseWriter, r *http.Request) {
	latStr := r.URL.Query().Get("latitude")
	lonStr := r.URL.Query().Get("longitude")
	lat, err1 := strconv.ParseFloat(latStr, 64)
	lon, err2 := strconv.ParseFloat(lonStr, 64)
	if latStr == "" || lonStr == "" || err1 != nil || err2 != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "latitude and longitude are required numbers", nil)
		return
	}
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		writeValidation(w, "invalid coordinates", map[string]string{
			"latitude":  "must be between -90 and 90",
			"longitude": "must be between -180 and 180",
		})
		return
	}
	name, err := tz.Lookup(lat, lon)
	if err != nil {
		s.writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"time_zone": name})
}
