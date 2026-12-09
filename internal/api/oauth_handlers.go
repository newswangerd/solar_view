package api

import (
	"errors"
	"net/http"
	"net/url"

	"solarview/internal/model"
	"solarview/internal/plugin"
	"solarview/internal/store"
)

// loadOAuthInstance loads the instance in the path, writing a 404 when it does
// not exist.
func (s *Server) loadOAuthInstance(w http.ResponseWriter, r *http.Request) (model.PluginInstance, bool) {
	inst, err := s.Store.GetPluginInstance(r.Context(), r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "plugin instance not found", nil)
		return model.PluginInstance{}, false
	}
	if err != nil {
		s.writeInternal(w, r, err)
		return model.PluginInstance{}, false
	}
	return inst, true
}

// writeOAuthError maps an OAuth error to the API response. It reports whether
// a response was written (false only for a nil error).
func (s *Server) writeOAuthError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, plugin.ErrOAuthNotSupported) {
		writeError(w, http.StatusBadRequest, "bad_request", "plugin does not use oauth", nil)
		return true
	}
	s.writeInternal(w, r, err)
	return true
}

func (s *Server) getInstanceOAuth(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.loadOAuthInstance(w, r)
	if !ok {
		return
	}
	status, err := s.OAuth.Status(r.Context(), inst, requestBaseURL(r))
	if s.writeOAuthError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) startInstanceOAuth(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.loadOAuthInstance(w, r)
	if !ok {
		return
	}
	authorizeURL, err := s.OAuth.Begin(r.Context(), inst, requestBaseURL(r))
	if err != nil {
		var cfgErr *plugin.OAuthConfigError
		if errors.As(err, &cfgErr) {
			writeValidation(w, "OAuth client is not configured", map[string]string{
				cfgErr.Field: cfgErr.Message,
			})
			return
		}
		if s.writeOAuthError(w, r, err) {
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"authorize_url": authorizeURL})
}

// DECISION: 08-api.md fixes fields.redirect_url for complete failures but not
// the top-level message; use one consistent message for all of them.
func (s *Server) completeInstanceOAuth(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.loadOAuthInstance(w, r)
	if !ok {
		return
	}
	var body struct {
		RedirectURL string `json:"redirect_url"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	u, err := url.Parse(body.RedirectURL)
	if err != nil || body.RedirectURL == "" {
		writeValidation(w, "invalid redirect URL", map[string]string{"redirect_url": "must be a URL"})
		return
	}
	q := u.Query()
	if providerErr := q.Get("error"); providerErr != "" {
		s.OAuth.Cancel(q.Get("state"))
		msg := "the provider returned an error: " + providerErr
		if desc := q.Get("error_description"); desc != "" {
			msg += ": " + desc
		}
		writeValidation(w, "invalid redirect URL", map[string]string{"redirect_url": msg})
		return
	}
	code := q.Get("code")
	state := q.Get("state")
	if code == "" || state == "" {
		writeValidation(w, "invalid redirect URL", map[string]string{
			"redirect_url": "must contain the code and state parameters",
		})
		return
	}
	if _, err := s.OAuth.Complete(r.Context(), inst.ID, state, code); err != nil {
		switch {
		// DECISION: the general instance-endpoint rule maps a missing/unsupported
		// plugin to 400, so do that here too and fall through to the complete list.
		case errors.Is(err, plugin.ErrOAuthNotSupported):
			writeError(w, http.StatusBadRequest, "bad_request", "plugin does not use oauth", nil)
		case errors.Is(err, plugin.ErrOAuthStateInvalid):
			writeValidation(w, "invalid redirect URL", map[string]string{
				"redirect_url": "this authorization expired or belongs to another instance; click Connect again",
			})
		case errors.Is(err, plugin.ErrOAuthExchange):
			writeValidation(w, "invalid redirect URL", map[string]string{"redirect_url": err.Error()})
		default:
			s.writeInternal(w, r, err)
		}
		return
	}
	status, err := s.OAuth.Status(r.Context(), inst, requestBaseURL(r))
	if s.writeOAuthError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) disconnectInstanceOAuth(w http.ResponseWriter, r *http.Request) {
	inst, ok := s.loadOAuthInstance(w, r)
	if !ok {
		return
	}
	if err := s.OAuth.Disconnect(r.Context(), inst.ID); err != nil {
		s.writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	code := q.Get("code")
	var id, msg string
	switch {
	case q.Get("error") != "":
		id = s.OAuth.Cancel(state)
		msg = "authorization failed: " + q.Get("error")
		if desc := q.Get("error_description"); desc != "" {
			msg += ": " + desc
		}
		s.Log.Warn("oauth callback error", "instance_id", id, "error", q.Get("error"))
	case state == "" || code == "":
		msg = "the provider did not return an authorization code"
		s.Log.Warn("oauth callback missing code", "instance_id", "")
	default:
		var err error
		id, err = s.OAuth.Complete(r.Context(), "", state, code)
		if err != nil {
			msg = err.Error()
			s.Log.Warn("oauth callback failed", "instance_id", id, "err", err)
		}
	}

	if msg == "" {
		http.Redirect(w, r, "/plugins/instances/"+url.PathEscape(id)+"?oauth=connected", http.StatusSeeOther)
		return
	}
	message := url.QueryEscape(truncateRunes(msg, 300))
	if id != "" {
		http.Redirect(w, r, "/plugins/instances/"+url.PathEscape(id)+"?oauth=error&message="+message, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/plugins/instances?oauth=error&message="+message, http.StatusSeeOther)
}

// truncateRunes limits s to at most n characters.
func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
