package plugin

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"unicode/utf8"

	"solarview/internal/model"
)

// scopeRe matches the RFC 6749 scope characters, without ",".
var scopeRe = regexp.MustCompile(`^[\x21\x23-\x2B\x2D-\x5B\x5D-\x7E]+$`)

// reservedAuthorizeParams may not be set through authorize_params.
var reservedAuthorizeParams = []string{
	"response_type", "client_id", "redirect_uri", "scope", "state",
	"code_challenge", "code_challenge_method",
}

// ValidateOAuth checks a plugin's oauth manifest block in the order of the
// rule table in docs/spec/03-plugins.md § OAuth manifest block. It returns
// the first failure with the message documented there.
func ValidateOAuth(o *model.PluginOAuth, configSchema json.RawMessage, secretFields []string) error {
	if o == nil {
		return nil
	}
	if !validAbsoluteHTTPURL(o.AuthorizeURL) {
		return fmt.Errorf("oauth.authorize_url must be an absolute http or https URL")
	}
	if !validAbsoluteHTTPURL(o.TokenURL) {
		return fmt.Errorf("oauth.token_url must be an absolute http or https URL")
	}
	if o.RedirectURI != "" && !validAbsoluteHTTPURL(o.RedirectURI) {
		return fmt.Errorf("oauth.redirect_uri must be an absolute http or https URL")
	}
	if (o.ClientID != "") == (o.ClientIDField != "") {
		return fmt.Errorf("oauth must set exactly one of client_id and client_id_field")
	}
	if utf8.RuneCountInString(o.ClientID) > 500 {
		return fmt.Errorf("oauth.client_id must be at most 500 characters")
	}
	if o.ClientIDField != "" {
		if !isTopLevelStringProperty(configSchema, o.ClientIDField) {
			return fmt.Errorf("oauth.client_id_field %q must be a top-level string property of config_schema", o.ClientIDField)
		}
	}
	if o.ClientSecret != "" && o.ClientSecretField != "" {
		return fmt.Errorf("oauth must not set both client_secret and client_secret_field")
	}
	if utf8.RuneCountInString(o.ClientSecret) > 500 {
		return fmt.Errorf("oauth.client_secret must be at most 500 characters")
	}
	if o.ClientSecretField != "" {
		if !containsString(secretFields, o.ClientSecretField) {
			return fmt.Errorf("oauth.client_secret_field %q must be a top-level x-secret string property of config_schema", o.ClientSecretField)
		}
	}
	if len(o.Scopes) > 50 {
		return fmt.Errorf("oauth.scopes must have at most 50 entries")
	}
	for i, s := range o.Scopes {
		if !scopeRe.MatchString(s) {
			return fmt.Errorf("oauth.scopes[%d] %q is not a valid scope", i, s)
		}
	}
	if o.ScopeSeparator != " " && o.ScopeSeparator != "," {
		return fmt.Errorf("oauth.scope_separator must be \" \" or \",\"")
	}
	if o.ClientAuth != "body" && o.ClientAuth != "basic" {
		return fmt.Errorf("oauth.client_auth must be \"body\" or \"basic\"")
	}
	for _, key := range reservedAuthorizeParams {
		if _, ok := o.AuthorizeParams[key]; ok {
			return fmt.Errorf("oauth.authorize_params must not set %q", key)
		}
	}
	return nil
}

// validAbsoluteHTTPURL reports whether s is an absolute http(s) URL with a
// host and no more than 2000 characters.
func validAbsoluteHTTPURL(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > 2000 {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	return true
}

// isTopLevelStringProperty reports whether name is a top-level property of the
// schema with type "string".
func isTopLevelStringProperty(configSchema json.RawMessage, name string) bool {
	var doc struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
	}
	if len(configSchema) == 0 {
		return false
	}
	if err := json.Unmarshal(configSchema, &doc); err != nil {
		return false
	}
	prop, ok := doc.Properties[name]
	return ok && prop.Type == "string"
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
