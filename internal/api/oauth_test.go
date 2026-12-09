package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"solarview/internal/model"
)

// oauthAPIPluginSource is an inverter plugin whose OAuth client credentials
// come from the instance config.
func oauthAPIPluginSource(name, tokenURL, extra string) string {
	return fmt.Sprintf(`module.exports = {
  manifest: {
    name: %q,
    version: "1.0.0",
    type: "inverter",
    title: "OAuth Test",
    config_schema: { type: "object", properties: {
      client_id: { type: "string" },
      client_secret: { type: "string", "x-secret": true }
    } },
    oauth: {
      authorize_url: "https://auth.test/authorize",
      token_url: %q,
      client_id_field: "client_id",
      client_secret_field: "client_secret",
      %s
    }
  },
  fetch() { return []; }
};`, name, tokenURL, extra)
}

func writeTestPluginFile(t *testing.T, root, name, src string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.js"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newAPITokenServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("code") == "good" {
			_, _ = w.Write([]byte(`{"access_token":"at1","refresh_token":"rt1","expires_in":3600}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// newOAuthAPIEnv sets up the test server with the oauth-test and oauth-fixed
// plugins, then completes setup.
func newOAuthAPIEnv(t *testing.T) *testEnv {
	t.Helper()
	e := newEnv(t)
	token := newAPITokenServer(t)
	writeTestPluginFile(t, e.srv.Registry.Dir, "oauth-test",
		oauthAPIPluginSource("oauth-test", token.URL+"/token", ""))
	writeTestPluginFile(t, e.srv.Registry.Dir, "oauth-fixed",
		oauthAPIPluginSource("oauth-fixed", token.URL+"/token", `redirect_uri: "https://example.com/cb",`))
	ctx := context.Background()
	e.srv.Registry.Load(ctx, "oauth-test")
	e.srv.Registry.Load(ctx, "oauth-fixed")
	for _, name := range []string{"oauth-test", "oauth-fixed"} {
		if p := e.srv.Registry.Get(name); !p.Usable() {
			t.Fatalf("loading %s: %v", name, p.Err)
		}
	}
	e.setup()
	return e
}

func (e *testEnv) createOAuthInstance(t *testing.T, pluginName string, cfg map[string]any) string {
	t.Helper()
	res, raw := e.do("POST", "/api/plugin-instances", map[string]any{
		"plugin_name": pluginName,
		"name":        "OAuth " + pluginName,
		"config":      cfg,
		"enabled":     true,
	})
	if res.StatusCode != 201 {
		t.Fatalf("create instance = %d %s", res.StatusCode, raw)
	}
	var inst model.PluginInstance
	if err := json.Unmarshal([]byte(raw), &inst); err != nil {
		t.Fatal(err)
	}
	return inst.ID
}

type oauthStatusBody struct {
	Connected      bool    `json:"connected"`
	Scope          string  `json:"scope"`
	ExpiresAt      *string `json:"expires_at"`
	ConnectedAt    *string `json:"connected_at"`
	RefreshedAt    *string `json:"refreshed_at"`
	RedirectURI    string  `json:"redirect_uri"`
	ManualRedirect bool    `json:"manual_redirect"`
}

func (e *testEnv) oauthStatus(t *testing.T, id string) oauthStatusBody {
	t.Helper()
	res, raw := e.do("GET", "/api/plugin-instances/"+id+"/oauth", nil)
	if res.StatusCode != 200 {
		t.Fatalf("oauth status = %d %s", res.StatusCode, raw)
	}
	var st oauthStatusBody
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *testEnv) startOAuth(t *testing.T, id string) (authorizeURL, state string) {
	t.Helper()
	res, raw := e.do("POST", "/api/plugin-instances/"+id+"/oauth/start", nil)
	if res.StatusCode != 200 {
		t.Fatalf("oauth start = %d %s", res.StatusCode, raw)
	}
	var body struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(body.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	return body.AuthorizeURL, u.Query().Get("state")
}

// callbackNoCookie calls the public callback without a session and without
// following the redirect.
func callbackNoCookie(t *testing.T, e *testEnv, query string) *http.Response {
	t.Helper()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Get(e.http.URL + "/api/oauth/callback?" + query)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res
}

type apiErrorBody struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	} `json:"error"`
}

func decodeAPIError(t *testing.T, raw string) apiErrorBody {
	t.Helper()
	var body apiErrorBody
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("decoding error body %q: %v", raw, err)
	}
	return body
}

func TestOAuthPluginList(t *testing.T) {
	e := newOAuthAPIEnv(t)
	res, raw := e.do("GET", "/api/plugins", nil)
	if res.StatusCode != 200 {
		t.Fatalf("plugins = %d %s", res.StatusCode, raw)
	}
	var plugins []struct {
		Name  string `json:"name"`
		OAuth bool   `json:"oauth"`
	}
	if err := json.Unmarshal([]byte(raw), &plugins); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range plugins {
		got[p.Name] = p.OAuth
	}
	if !got["oauth-test"] {
		t.Fatalf("oauth-test oauth = false: %s", raw)
	}
	if got["open-meteo"] {
		t.Fatalf("open-meteo oauth = true: %s", raw)
	}
	if strings.Contains(raw, "auth.test") {
		t.Fatalf("plugin list leaks oauth URLs: %s", raw)
	}
}

func TestOAuthConnectAndDisconnect(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-test", map[string]any{
		"client_id": "cid", "client_secret": "cs",
	})

	st := e.oauthStatus(t, id)
	if st.Connected {
		t.Fatal("connected before starting")
	}
	wantRedirect := e.http.URL + "/api/oauth/callback"
	if st.RedirectURI != wantRedirect || st.ManualRedirect {
		t.Fatalf("status = %+v, want redirect %q", st, wantRedirect)
	}

	authorize, state := e.startOAuth(t, id)
	if !strings.Contains(authorize, "client_id=cid") {
		t.Fatalf("authorize URL = %q", authorize)
	}

	res := callbackNoCookie(t, e, "state="+url.QueryEscape(state)+"&code=good")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status = %d", res.StatusCode)
	}
	if loc, want := res.Header.Get("Location"), "/plugins/instances/"+id+"?oauth=connected"; loc != want {
		t.Fatalf("callback location = %q, want %q", loc, want)
	}

	st = e.oauthStatus(t, id)
	if !st.Connected || st.ExpiresAt == nil {
		t.Fatalf("status after callback = %+v", st)
	}

	res, raw := e.do("DELETE", "/api/plugin-instances/"+id+"/oauth", nil)
	if res.StatusCode != 204 {
		t.Fatalf("disconnect = %d %s", res.StatusCode, raw)
	}
	if st = e.oauthStatus(t, id); st.Connected {
		t.Fatal("still connected after delete")
	}
	res, raw = e.do("DELETE", "/api/plugin-instances/"+id+"/oauth", nil)
	if res.StatusCode != 204 {
		t.Fatalf("second disconnect = %d %s", res.StatusCode, raw)
	}
}

func TestOAuthStartMissingClientID(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-test", map[string]any{
		"client_id": "", "client_secret": "cs",
	})
	res, raw := e.do("POST", "/api/plugin-instances/"+id+"/oauth/start", nil)
	if res.StatusCode != 400 {
		t.Fatalf("start = %d %s", res.StatusCode, raw)
	}
	body := decodeAPIError(t, raw)
	if body.Error.Code != "validation_failed" || body.Error.Fields["client_id"] != "is required to connect" {
		t.Fatalf("error = %+v", body.Error)
	}
}

func TestOAuthCallbackUnknownState(t *testing.T) {
	e := newOAuthAPIEnv(t)
	res := callbackNoCookie(t, e, "state=unknown&code=good")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status = %d", res.StatusCode)
	}
	loc := res.Header.Get("Location")
	if !strings.HasPrefix(loc, "/plugins/instances?oauth=error&message=") {
		t.Fatalf("location = %q", loc)
	}
}

func TestOAuthCallbackProviderErrorConsumesState(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-test", map[string]any{"client_id": "cid"})
	_, state := e.startOAuth(t, id)

	res := callbackNoCookie(t, e, "state="+url.QueryEscape(state)+"&error=access_denied")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status = %d", res.StatusCode)
	}
	want := "/plugins/instances/" + id + "?oauth=error&message=authorization+failed%3A+access_denied"
	if loc := res.Header.Get("Location"); loc != want {
		t.Fatalf("location = %q, want %q", loc, want)
	}

	// The state was consumed, so a later code exchange has no instance ID.
	res = callbackNoCookie(t, e, "state="+url.QueryEscape(state)+"&code=good")
	loc := res.Header.Get("Location")
	if !strings.HasPrefix(loc, "/plugins/instances?oauth=error") {
		t.Fatalf("second callback location = %q", loc)
	}
}

func TestOAuthCallbackTokenFailure(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-test", map[string]any{"client_id": "cid"})
	_, state := e.startOAuth(t, id)

	res := callbackNoCookie(t, e, "state="+url.QueryEscape(state)+"&code=bad")
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("callback status = %d", res.StatusCode)
	}
	loc := res.Header.Get("Location")
	if !strings.HasPrefix(loc, "/plugins/instances/"+id+"?oauth=error&message=") {
		t.Fatalf("location = %q", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if msg := u.Query().Get("message"); !strings.Contains(msg, "invalid_grant") {
		t.Fatalf("message = %q", msg)
	}
}

func TestOAuthFixedRedirectAndPaste(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-fixed", map[string]any{"client_id": "cid"})

	st := e.oauthStatus(t, id)
	if !st.ManualRedirect || st.RedirectURI != "https://example.com/cb" {
		t.Fatalf("status = %+v", st)
	}

	_, state := e.startOAuth(t, id)
	res, raw := e.do("POST", "/api/plugin-instances/"+id+"/oauth/complete", map[string]any{
		"redirect_url": "https://example.com/cb?code=good&state=" + url.QueryEscape(state),
	})
	if res.StatusCode != 200 {
		t.Fatalf("complete = %d %s", res.StatusCode, raw)
	}
	var completed oauthStatusBody
	if err := json.Unmarshal([]byte(raw), &completed); err != nil {
		t.Fatal(err)
	}
	if !completed.Connected {
		t.Fatalf("complete status = %+v", completed)
	}

	res, raw = e.do("POST", "/api/plugin-instances/"+id+"/oauth/complete", map[string]any{
		"redirect_url": "https://example.com/cb?code=x",
	})
	if res.StatusCode != 400 {
		t.Fatalf("missing state = %d %s", res.StatusCode, raw)
	}
	if got := decodeAPIError(t, raw).Error.Fields["redirect_url"]; got != "must contain the code and state parameters" {
		t.Fatalf("field = %q", got)
	}

	res, raw = e.do("POST", "/api/plugin-instances/"+id+"/oauth/complete", map[string]any{
		"redirect_url": "https://example.com/cb?error=access_denied&state=s",
	})
	if res.StatusCode != 400 {
		t.Fatalf("provider error = %d %s", res.StatusCode, raw)
	}
	if got := decodeAPIError(t, raw).Error.Fields["redirect_url"]; got != "the provider returned an error: access_denied" {
		t.Fatalf("field = %q", got)
	}
}

func TestOAuthUnsupportedAndUnknown(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "open-meteo", map[string]any{})

	res, raw := e.do("GET", "/api/plugin-instances/"+id+"/oauth", nil)
	if res.StatusCode != 400 {
		t.Fatalf("non-oauth plugin = %d %s", res.StatusCode, raw)
	}
	if body := decodeAPIError(t, raw); body.Error.Code != "bad_request" {
		t.Fatalf("code = %q", body.Error.Code)
	}

	res, raw = e.do("GET", "/api/plugin-instances/does-not-exist/oauth", nil)
	if res.StatusCode != 404 {
		t.Fatalf("unknown instance = %d %s", res.StatusCode, raw)
	}
}

func TestOAuthRequiresSession(t *testing.T) {
	e := newOAuthAPIEnv(t)
	id := e.createOAuthInstance(t, "oauth-test", map[string]any{"client_id": "cid"})

	// A fresh client has no session cookie.
	req, err := http.NewRequest("POST", e.http.URL+"/api/plugin-instances/"+id+"/oauth/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Requested-With", "solarview")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("start without session = %d, want 401", res.StatusCode)
	}

	if res := callbackNoCookie(t, e, "state=x&code=y"); res.StatusCode == 401 {
		t.Fatal("callback must be public")
	}
}
