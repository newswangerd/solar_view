package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"solarview/internal/model"
	"solarview/internal/secrets"
)

const oauthTestSchema = `{ "type": "object", "properties": {
  "client_id": { "type": "string" },
  "client_secret": { "type": "string", "x-secret": true },
  "port": { "type": "integer" }
} }`

func baseTestOAuth() model.PluginOAuth {
	o := model.PluginOAuth{
		AuthorizeURL: "https://auth.test/authorize",
		TokenURL:     "https://auth.test/token",
		ClientID:     "cid",
	}
	o.ApplyDefaults()
	return o
}

func TestValidateOAuth(t *testing.T) {
	raw := json.RawMessage(oauthTestSchema)
	secretFields, err := secrets.SecretFields(raw)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name   string
		change func(*model.PluginOAuth)
		want   string
	}{
		{"valid", func(o *model.PluginOAuth) {}, ""},
		{"both client id sources", func(o *model.PluginOAuth) {
			o.ClientIDField = "client_id"
		}, `oauth must set exactly one of client_id and client_id_field`},
		{"neither client id source", func(o *model.PluginOAuth) {
			o.ClientID = ""
			o.ClientIDField = ""
		}, `oauth must set exactly one of client_id and client_id_field`},
		{"client_id_field is not a string property", func(o *model.PluginOAuth) {
			o.ClientID = ""
			o.ClientIDField = "port"
		}, `oauth.client_id_field "port" must be a top-level string property of config_schema`},
		{"client_secret_field is not a secret", func(o *model.PluginOAuth) {
			o.ClientSecretField = "client_id"
		}, `oauth.client_secret_field "client_id" must be a top-level x-secret string property of config_schema`},
		{"both client secret sources", func(o *model.PluginOAuth) {
			o.ClientSecret = "x"
			o.ClientSecretField = "client_secret"
		}, `oauth must not set both client_secret and client_secret_field`},
		{"authorize_url is not http", func(o *model.PluginOAuth) {
			o.AuthorizeURL = "ftp://auth.test/a"
		}, `oauth.authorize_url must be an absolute http or https URL`},
		{"token_url is relative", func(o *model.PluginOAuth) {
			o.TokenURL = "/token"
		}, `oauth.token_url must be an absolute http or https URL`},
		{"redirect_uri is not a url", func(o *model.PluginOAuth) {
			o.RedirectURI = "not a url"
		}, `oauth.redirect_uri must be an absolute http or https URL`},
		{"scope has a space", func(o *model.PluginOAuth) {
			o.Scopes = []string{"read write"}
		}, `oauth.scopes[0] "read write" is not a valid scope`},
		{"scope separator is invalid", func(o *model.PluginOAuth) {
			o.ScopeSeparator = ";"
		}, `oauth.scope_separator must be " " or ","`},
		{"client auth is invalid", func(o *model.PluginOAuth) {
			o.ClientAuth = "header"
		}, `oauth.client_auth must be "body" or "basic"`},
		{"authorize_params overrides state", func(o *model.PluginOAuth) {
			o.AuthorizeParams = map[string]string{"state": "x"}
		}, `oauth.authorize_params must not set "state"`},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := baseTestOAuth()
			c.change(&o)
			err := ValidateOAuth(&o, raw, secretFields)
			if c.want == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != c.want {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func oauthPluginSource(name, oauth string) string {
	return fmt.Sprintf(`module.exports = {
  manifest: {
    name: %q,
    version: "1.0.0",
    type: "inverter",
    title: %q,
    config_schema: %s,
    oauth: %s
  },
  fetch() { return []; }
};`, name, name, oauthTestSchema, oauth)
}

func TestLoadOAuthManifest(t *testing.T) {
	t.Run("invalid block is a load error", func(t *testing.T) {
		dir := t.TempDir()
		writePlugin(t, dir, "bad", oauthPluginSource("bad", `{
  authorize_url: "https://auth.test/authorize",
  token_url: "https://auth.test/token",
  client_id: "cid",
  client_id_field: "client_id"
}`))
		reg := NewRegistry(dir, nil, testLogger())
		reg.LoadAll(context.Background())
		p := reg.Get("bad")
		if p == nil || p.Err == nil {
			t.Fatalf("expected a load error, got %+v", p)
		}
		if !strings.Contains(p.Err.Error(), "exactly one of client_id") {
			t.Fatalf("err = %v", p.Err)
		}
	})

	t.Run("defaults are applied", func(t *testing.T) {
		dir := t.TempDir()
		writePlugin(t, dir, "good", oauthPluginSource("good", `{
  authorize_url: "https://auth.test/authorize",
  token_url: "https://auth.test/token",
  client_id: "cid"
}`))
		reg := NewRegistry(dir, nil, testLogger())
		reg.LoadAll(context.Background())
		p := reg.Get("good")
		if p == nil || !p.Usable() {
			t.Fatalf("load error: %v", p)
		}
		o := p.Manifest.OAuth
		if o == nil {
			t.Fatal("OAuth block missing")
		}
		if o.ScopeSeparator != " " || o.ClientAuth != "body" || o.PKCE == nil || !*o.PKCE {
			t.Fatalf("defaults = %+v", o)
		}
	})
}
