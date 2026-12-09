package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"solarview/internal/model"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

type recordedTokenRequest struct {
	form   url.Values
	header http.Header
}

type tokenServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []recordedTokenRequest
	respond func(w http.ResponseWriter, r *http.Request)
}

func newTokenServer(t *testing.T) *tokenServer {
	t.Helper()
	ts := &tokenServer{}
	ts.respond = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at1","refresh_token":"rt1","expires_in":3600,"token_type":"Bearer"}`))
	}
	ts.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		ts.mu.Lock()
		ts.reqs = append(ts.reqs, recordedTokenRequest{form: r.PostForm, header: r.Header.Clone()})
		respond := ts.respond
		ts.mu.Unlock()
		respond(w, r)
	}))
	t.Cleanup(ts.srv.Close)
	return ts
}

func (ts *tokenServer) setRespond(f func(w http.ResponseWriter, r *http.Request)) {
	ts.mu.Lock()
	ts.respond = f
	ts.mu.Unlock()
}

func (ts *tokenServer) requests() []recordedTokenRequest {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]recordedTokenRequest(nil), ts.reqs...)
}

func (ts *tokenServer) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return len(ts.reqs)
}

type oauthEnv struct {
	o    *OAuth
	reg  *Registry
	st   *store.Store
	box  *secrets.Box
	inst model.PluginInstance
	ts   *tokenServer
	now  time.Time
}

// newOAuthEnv builds a store, a test plugin with the given extra oauth fields
// and an instance with the given config.
func newOAuthEnv(t *testing.T, extraOAuth string, cfg map[string]any) *oauthEnv {
	t.Helper()
	ctx := context.Background()
	ts := newTokenServer(t)
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	box := testBox(t)
	dir := t.TempDir()
	src := fmt.Sprintf(`module.exports = {
  manifest: {
    name: "oauth-test",
    version: "1.0.0",
    type: "inverter",
    title: "OAuth test",
    config_schema: %s,
    oauth: {
      authorize_url: "https://auth.test/authorize",
      token_url: %q,
      client_id: "cid",
      %s
    }
  },
  fetch() { return []; },
  test() { return oauth.accessToken(); }
};`, oauthTestSchema, ts.srv.URL+"/token", extraOAuth)
	writePlugin(t, dir, "oauth-test", src)
	reg := NewRegistry(dir, nil, testLogger())
	reg.LoadAll(ctx)
	if p := reg.Get("oauth-test"); !p.Usable() {
		t.Fatalf("plugin load: %v", p.Err)
	}

	cfgRaw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.SealConfig(cfgRaw, nil, []string{"client_secret"})
	if err != nil {
		t.Fatal(err)
	}
	inst := model.PluginInstance{
		ID: "i1", PluginName: "oauth-test", Type: "inverter", Name: "Test",
		Config: sealed, Enabled: true,
	}
	if err := st.CreatePluginInstance(ctx, inst); err != nil {
		t.Fatal(err)
	}

	e := &oauthEnv{
		reg: reg, st: st, box: box, inst: inst, ts: ts,
		now: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}
	o := NewOAuth(reg, st, box, testLogger())
	o.Now = func() time.Time { return e.now }
	o.HTTPClient = ts.srv.Client()
	e.o = o
	return e
}

func (e *oauthEnv) beginURL(t *testing.T) *url.URL {
	t.Helper()
	raw, err := e.o.Begin(context.Background(), e.inst, "http://sv.local:8080/")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *oauthEnv) beginState(t *testing.T) string {
	t.Helper()
	return e.beginURL(t).Query().Get("state")
}

func (e *oauthEnv) complete(t *testing.T, state string) (string, error) {
	t.Helper()
	return e.o.Complete(context.Background(), e.inst.ID, state, "abc")
}

func (e *oauthEnv) connect(t *testing.T) {
	t.Helper()
	state := e.beginState(t)
	if _, err := e.complete(t, state); err != nil {
		t.Fatalf("complete: %v", err)
	}
}

func TestOAuthBegin(t *testing.T) {
	t.Run("authorize URL", func(t *testing.T) {
		e := newOAuthEnv(t, `authorize_url: "https://auth.test/authorize?tenant=x",
      scopes: ["a", "b"],`, nil)
		u := e.beginURL(t)
		if u.Host != "auth.test" {
			t.Fatalf("host = %q", u.Host)
		}
		q := u.Query()
		want := map[string]string{
			"tenant":                "x",
			"response_type":         "code",
			"client_id":             "cid",
			"scope":                 "a b",
			"redirect_uri":          "http://sv.local:8080/api/oauth/callback",
			"code_challenge_method": "S256",
		}
		for k, v := range want {
			if got := q.Get(k); got != v {
				t.Fatalf("%s = %q, want %q", k, got, v)
			}
		}
		state := q.Get("state")
		if len(state) != 43 {
			t.Fatalf("state length = %d", len(state))
		}
		e.o.mu.Lock()
		pa := e.o.pending[state]
		e.o.mu.Unlock()
		if len(pa.Verifier) != 43 {
			t.Fatalf("verifier length = %d", len(pa.Verifier))
		}
		sum := sha256.Sum256([]byte(pa.Verifier))
		if got, want := q.Get("code_challenge"), base64.RawURLEncoding.EncodeToString(sum[:]); got != want {
			t.Fatalf("challenge = %q, want %q", got, want)
		}
	})

	t.Run("comma scope separator", func(t *testing.T) {
		e := newOAuthEnv(t, `scopes: ["a", "b"], scope_separator: ",",`, nil)
		if got := e.beginURL(t).Query().Get("scope"); got != "a,b" {
			t.Fatalf("scope = %q", got)
		}
	})

	t.Run("pkce off", func(t *testing.T) {
		e := newOAuthEnv(t, `pkce: false,`, nil)
		q := e.beginURL(t).Query()
		if _, ok := q["code_challenge"]; ok {
			t.Fatal("unexpected code_challenge")
		}
		if _, ok := q["code_challenge_method"]; ok {
			t.Fatal("unexpected code_challenge_method")
		}
	})

	t.Run("no scopes", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		q := e.beginURL(t).Query()
		if _, ok := q["scope"]; ok {
			t.Fatalf("unexpected scope = %q", q.Get("scope"))
		}
	})

	t.Run("fixed redirect URI", func(t *testing.T) {
		e := newOAuthEnv(t, `redirect_uri: "https://example.com/cb",`, nil)
		if got := e.beginURL(t).Query().Get("redirect_uri"); got != "https://example.com/cb" {
			t.Fatalf("redirect_uri = %q", got)
		}
	})

	t.Run("missing client id field", func(t *testing.T) {
		e := newOAuthEnv(t, `client_id: "", client_id_field: "client_id",`, nil)
		_, err := e.o.Begin(context.Background(), e.inst, "http://sv.local:8080/")
		var ce *OAuthConfigError
		if !errors.As(err, &ce) || ce.Field != "client_id" {
			t.Fatalf("err = %v, want OAuthConfigError for client_id", err)
		}
	})
}

func TestOAuthComplete(t *testing.T) {
	ctx := context.Background()

	t.Run("body auth stores an encrypted token", func(t *testing.T) {
		e := newOAuthEnv(t, `client_secret: "cs",`, nil)
		u := e.beginURL(t)
		state := u.Query().Get("state")

		id, err := e.complete(t, state)
		if err != nil {
			t.Fatal(err)
		}
		if id != e.inst.ID {
			t.Fatalf("instance = %q", id)
		}
		reqs := e.ts.requests()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d", len(reqs))
		}
		f := reqs[0].form
		for k, want := range map[string]string{
			"grant_type":    "authorization_code",
			"code":          "abc",
			"redirect_uri":  "http://sv.local:8080/api/oauth/callback",
			"client_id":     "cid",
			"client_secret": "cs",
		} {
			if got := f.Get(k); got != want {
				t.Fatalf("%s = %q, want %q", k, got, want)
			}
		}
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if got, want := u.Query().Get("code_challenge"), base64.RawURLEncoding.EncodeToString(sum[:]); got != want {
			t.Fatalf("verifier does not match challenge")
		}

		row, ok, err := e.st.GetOAuthToken(ctx, e.inst.ID)
		if err != nil || !ok {
			t.Fatalf("token = %v, %v", ok, err)
		}
		wantExpiry := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)
		if row.ExpiresAt == nil || !row.ExpiresAt.Equal(wantExpiry) {
			t.Fatalf("expires = %v", row.ExpiresAt)
		}
		wantNow := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
		if !row.ConnectedAt.Equal(wantNow) || !row.RefreshedAt.Equal(wantNow) {
			t.Fatalf("times = %v %v", row.ConnectedAt, row.RefreshedAt)
		}
		if strings.Contains(row.TokenEnc, "at1") || strings.Contains(row.TokenEnc, "rt1") {
			t.Fatalf("token is not encrypted: %q", row.TokenEnc)
		}
	})

	t.Run("basic client auth", func(t *testing.T) {
		e := newOAuthEnv(t, `client_secret: "cs", client_auth: "basic",`, nil)
		state := e.beginState(t)
		if _, err := e.complete(t, state); err != nil {
			t.Fatal(err)
		}
		reqs := e.ts.requests()
		if len(reqs) != 1 {
			t.Fatalf("requests = %d", len(reqs))
		}
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("cid:cs"))
		if got := reqs[0].header.Get("Authorization"); got != want {
			t.Fatalf("authorization = %q, want %q", got, want)
		}
		if _, ok := reqs[0].form["client_secret"]; ok {
			t.Fatal("client_secret must not be in the form for basic auth")
		}
	})

	t.Run("state is single use", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		state := e.beginState(t)
		if _, err := e.complete(t, state); err != nil {
			t.Fatal(err)
		}
		if _, err := e.complete(t, state); !errors.Is(err, ErrOAuthStateInvalid) {
			t.Fatalf("err = %v, want ErrOAuthStateInvalid", err)
		}
	})

	t.Run("expired authorization", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		state := e.beginState(t)
		e.now = e.now.Add(11 * time.Minute)
		if _, err := e.complete(t, state); !errors.Is(err, ErrOAuthStateInvalid) {
			t.Fatalf("err = %v, want ErrOAuthStateInvalid", err)
		}
	})

	t.Run("wrong instance keeps the entry", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		state := e.beginState(t)
		if _, err := e.o.Complete(ctx, "other", state, "abc"); !errors.Is(err, ErrOAuthStateInvalid) {
			t.Fatalf("err = %v, want ErrOAuthStateInvalid", err)
		}
		if _, err := e.complete(t, state); err != nil {
			t.Fatalf("retry with the right instance: %v", err)
		}
	})

	t.Run("provider error", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_request","error_description":"bad code"}`))
		})
		state := e.beginState(t)
		_, err := e.complete(t, state)
		if !errors.Is(err, ErrOAuthExchange) {
			t.Fatalf("err = %v, want ErrOAuthExchange", err)
		}
		want := "oauth token request failed: token endpoint returned 400: invalid_request (bad code)"
		if err.Error() != want {
			t.Fatalf("message = %q, want %q", err.Error(), want)
		}
		if _, ok, _ := e.st.GetOAuthToken(ctx, e.inst.ID); ok {
			t.Fatal("token stored after a failed exchange")
		}
	})

	t.Run("form encoded response", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			_, _ = w.Write([]byte("access_token=at2&token_type=bearer"))
		})
		state := e.beginState(t)
		if _, err := e.complete(t, state); err != nil {
			t.Fatal(err)
		}
		row, ok, err := e.st.GetOAuthToken(ctx, e.inst.ID)
		if err != nil || !ok {
			t.Fatalf("token = %v, %v", ok, err)
		}
		if row.ExpiresAt != nil {
			t.Fatalf("expires = %v, want nil", row.ExpiresAt)
		}
	})
}

func TestOAuthAccessToken(t *testing.T) {
	ctx := context.Background()

	t.Run("not connected", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		if _, err := e.o.AccessToken(ctx, e.inst, false); !errors.Is(err, ErrOAuthNotConnected) {
			t.Fatalf("err = %v, want ErrOAuthNotConnected", err)
		}
	})

	t.Run("valid token is returned without a request", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		n := e.ts.count()
		tok, err := e.o.AccessToken(ctx, e.inst, false)
		if err != nil || tok != "at1" {
			t.Fatalf("token = %q, %v", tok, err)
		}
		if e.ts.count() != n {
			t.Fatalf("token refreshed too early")
		}
	})

	t.Run("refresh near expiry", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at2","expires_in":3600}`))
		})
		// 30 s before the 13:00 expiry.
		e.now = time.Date(2026, 12, 9, 12, 59, 30, 0, time.UTC)
		n := e.ts.count()
		tok, err := e.o.AccessToken(ctx, e.inst, false)
		if err != nil || tok != "at2" {
			t.Fatalf("token = %q, %v", tok, err)
		}
		reqs := e.ts.requests()
		if len(reqs) != n+1 {
			t.Fatalf("requests = %d, want %d", len(reqs), n+1)
		}
		last := reqs[len(reqs)-1].form
		if last.Get("grant_type") != "refresh_token" || last.Get("refresh_token") != "rt1" {
			t.Fatalf("refresh form = %v", last)
		}
		row, _, err := e.st.GetOAuthToken(ctx, e.inst.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !row.ConnectedAt.Equal(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)) {
			t.Fatalf("connected_at = %v", row.ConnectedAt)
		}
		if !row.RefreshedAt.Equal(e.now) {
			t.Fatalf("refreshed_at = %v, want %v", row.RefreshedAt, e.now)
		}

		// The old refresh token is kept when the response omits it.
		if _, err := e.o.AccessToken(ctx, e.inst, true); err != nil {
			t.Fatal(err)
		}
		reqs = e.ts.requests()
		if got := reqs[len(reqs)-1].form.Get("refresh_token"); got != "rt1" {
			t.Fatalf("refresh token = %q, want rt1", got)
		}
	})

	t.Run("force refresh", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at3","expires_in":3600}`))
		})
		n := e.ts.count()
		tok, err := e.o.AccessToken(ctx, e.inst, true)
		if err != nil || tok != "at3" {
			t.Fatalf("token = %q, %v", tok, err)
		}
		if e.ts.count() != n+1 {
			t.Fatal("force did not refresh")
		}
	})

	t.Run("invalid grant disconnects", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		})
		if _, err := e.o.AccessToken(ctx, e.inst, true); !errors.Is(err, ErrOAuthNotConnected) {
			t.Fatalf("err = %v, want ErrOAuthNotConnected", err)
		}
		if _, ok, _ := e.st.GetOAuthToken(ctx, e.inst.ID); ok {
			t.Fatal("token row kept after invalid_grant")
		}
	})

	t.Run("temporary refresh failure keeps the token", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"server_error"}`))
		})
		if _, err := e.o.AccessToken(ctx, e.inst, true); !errors.Is(err, ErrOAuthExchange) {
			t.Fatalf("err = %v, want ErrOAuthExchange", err)
		}
		if _, ok, _ := e.st.GetOAuthToken(ctx, e.inst.ID); !ok {
			t.Fatal("token row removed after a temporary failure")
		}
	})

	t.Run("no refresh token and expired", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.ts.setRespond(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"at1","expires_in":60}`))
		})
		e.connect(t)
		e.now = e.now.Add(time.Minute)
		if _, err := e.o.AccessToken(ctx, e.inst, false); !errors.Is(err, ErrOAuthNotConnected) {
			t.Fatalf("err = %v, want ErrOAuthNotConnected", err)
		}
		if _, ok, _ := e.st.GetOAuthToken(ctx, e.inst.ID); !ok {
			t.Fatal("token row removed when there was no refresh token")
		}
	})
}

func TestOAuthHostAPI(t *testing.T) {
	ctx := context.Background()

	t.Run("access token and refresh", func(t *testing.T) {
		dir := t.TempDir()
		writePlugin(t, dir, "tok", pluginSource("tok", "1.0.0", "inverter",
			`fetch() { return []; }, test() { return [oauth.accessToken(), oauth.refresh()]; }`))
		reg := NewRegistry(dir, nil, testLogger())
		reg.LoadAll(ctx)
		rt := NewRuntime(testLogger())
		res, _, err := rt.Call(ctx, CallRequest{
			Plugin: reg.Get("tok"), InstanceID: "i1", Function: "test",
			AccessToken: func(ctx context.Context, force bool) (string, error) {
				if force {
					return "tok-forced", nil
				}
				return "tok", nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		list, ok := res.([]any)
		if !ok || len(list) != 2 || list[0] != "tok" || list[1] != "tok-forced" {
			t.Fatalf("result = %#v", res)
		}
	})

	t.Run("no oauth manifest block", func(t *testing.T) {
		dir := t.TempDir()
		writePlugin(t, dir, "tok", pluginSource("tok", "1.0.0", "inverter",
			`fetch() { return []; }, test() { return oauth.accessToken(); }`))
		reg := NewRegistry(dir, nil, testLogger())
		reg.LoadAll(ctx)
		rt := NewRuntime(testLogger())
		_, _, err := rt.Call(ctx, CallRequest{
			Plugin: reg.Get("tok"), InstanceID: "i1", Function: "test",
		})
		if err == nil || !strings.Contains(err.Error(), "this plugin does not declare oauth in its manifest") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("not available while loading", func(t *testing.T) {
		dir := t.TempDir()
		src := pluginSource("early", "1.0.0", "inverter", `fetch() { return []; }`) + "\noauth.accessToken();"
		writePlugin(t, dir, "early", src)
		reg := NewRegistry(dir, nil, testLogger())
		reg.LoadAll(ctx)
		p := reg.Get("early")
		if p == nil || p.Err == nil || !strings.Contains(p.Err.Error(), "not available while loading") {
			t.Fatalf("err = %v", p.Err)
		}
	})

	t.Run("host test uses the stored token", func(t *testing.T) {
		e := newOAuthEnv(t, "", nil)
		e.connect(t)
		host := &Host{
			Registry: e.reg, Runtime: NewRuntime(testLogger()),
			Store: e.st, Box: e.box, Log: testLogger(), OAuth: e.o,
		}
		res, err := host.Test(ctx, e.inst, nil)
		if err != nil {
			t.Fatal(err)
		}
		if res != "at1" {
			t.Fatalf("result = %#v", res)
		}
	})
}
