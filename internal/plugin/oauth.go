package plugin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"solarview/internal/model"
	"solarview/internal/secrets"
	"solarview/internal/store"
)

// PendingAuthTTL is how long a started authorization may be completed.
const PendingAuthTTL = 10 * time.Minute

// TokenExpiryMargin is how close to expiry a token must be before it is
// refreshed.
const TokenExpiryMargin = 60 * time.Second

var (
	// ErrOAuthNotSupported means the instance's plugin has no usable oauth block.
	ErrOAuthNotSupported = errors.New("plugin does not use oauth")
	// ErrOAuthNotConnected means the instance has no usable stored token.
	ErrOAuthNotConnected = errors.New("oauth account not connected: open the plugin instance and click Connect")
	// ErrOAuthStateInvalid means the state is unknown, expired or single-used.
	ErrOAuthStateInvalid = errors.New("oauth authorization expired or unknown; click Connect again")
	// ErrOAuthExchange is the base error for token endpoint failures.
	ErrOAuthExchange = errors.New("oauth token request failed")
)

// OAuthConfigError reports a missing instance config value needed to connect.
type OAuthConfigError struct{ Field, Message string }

// Error implements error.
func (e *OAuthConfigError) Error() string { return "oauth: " + e.Field + " " + e.Message }

// pendingAuth is one in-flight authorization, keyed by state.
type pendingAuth struct {
	InstanceID  string
	Verifier    string // PKCE code verifier ("" when pkce is false)
	RedirectURI string
	CreatedAt   time.Time
}

// OAuth runs the authorization code flow and manages tokens for plugin
// instances. See docs/spec/03-plugins.md § OAuth.
type OAuth struct {
	Registry   *Registry
	Store      *store.Store
	Box        *secrets.Box
	HTTPClient *http.Client
	Log        *slog.Logger
	Now        func() time.Time

	mu      sync.Mutex
	pending map[string]pendingAuth // keyed by state
}

// NewOAuth creates an OAuth manager.
func NewOAuth(reg *Registry, st *store.Store, box *secrets.Box, log *slog.Logger) *OAuth {
	if log == nil {
		log = slog.Default()
	}
	return &OAuth{
		Registry:   reg,
		Store:      st,
		Box:        box,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
		Log:        log,
		Now:        time.Now,
		pending:    map[string]pendingAuth{},
	}
}

func (o *OAuth) now() time.Time { return o.Now().UTC() }

// supported returns the plugin and its oauth block, or ErrOAuthNotSupported.
func (o *OAuth) supported(inst model.PluginInstance) (*LoadedPlugin, *model.PluginOAuth, error) {
	p := o.Registry.Get(inst.PluginName)
	if !p.Usable() || p.Manifest.OAuth == nil {
		return nil, nil, ErrOAuthNotSupported
	}
	return p, p.Manifest.OAuth, nil
}

// RedirectURI returns the fixed redirect URI, or baseURL + the callback path.
func (o *OAuth) RedirectURI(p *LoadedPlugin, baseURL string) string {
	if p != nil && p.Manifest.OAuth != nil && p.Manifest.OAuth.RedirectURI != "" {
		return p.Manifest.OAuth.RedirectURI
	}
	return strings.TrimSuffix(baseURL, "/") + "/api/oauth/callback"
}

// clientCredentials resolves the OAuth client ID and secret from the manifest
// or the instance config.
func (o *OAuth) clientCredentials(p *LoadedPlugin, inst model.PluginInstance) (id, secret string, err error) {
	oa := p.Manifest.OAuth
	cfg, secretValues, err := o.Box.SplitConfig(inst.Config, p.SecretFields)
	if err != nil {
		return "", "", err
	}
	if oa.ClientID != "" {
		id = oa.ClientID
	} else if v, ok := secretValues[oa.ClientIDField]; ok {
		id = v
	} else if v, ok := cfg[oa.ClientIDField].(string); ok {
		id = v
	}
	if oa.ClientSecret != "" {
		secret = oa.ClientSecret
	} else if oa.ClientSecretField != "" {
		secret = secretValues[oa.ClientSecretField]
	}
	if id == "" {
		return "", "", &OAuthConfigError{Field: oa.ClientIDField, Message: "is required to connect"}
	}
	return id, secret, nil
}

// Begin starts an authorization and returns the provider's authorize URL.
func (o *OAuth) Begin(ctx context.Context, inst model.PluginInstance, baseURL string) (string, error) {
	_ = ctx
	p, oa, err := o.supported(inst)
	if err != nil {
		return "", err
	}
	clientID, _, err := o.clientCredentials(p, inst)
	if err != nil {
		return "", err
	}
	state, err := randomToken()
	if err != nil {
		return "", err
	}
	verifier := ""
	if oa.UsePKCE() {
		verifier, err = randomToken()
		if err != nil {
			return "", err
		}
	}
	now := o.now()
	redirect := o.RedirectURI(p, baseURL)

	o.mu.Lock()
	if o.pending == nil {
		o.pending = map[string]pendingAuth{}
	}
	for k, v := range o.pending {
		if now.Sub(v.CreatedAt) > PendingAuthTTL {
			delete(o.pending, k)
		}
	}
	o.pending[state] = pendingAuth{
		InstanceID:  inst.ID,
		Verifier:    verifier,
		RedirectURI: redirect,
		CreatedAt:   now,
	}
	o.mu.Unlock()

	u, err := url.Parse(oa.AuthorizeURL)
	if err != nil {
		return "", fmt.Errorf("parsing oauth.authorize_url: %w", err)
	}
	q := u.Query()
	for k, v := range oa.AuthorizeParams {
		q.Set(k, v)
	}
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirect)
	q.Set("state", state)
	if len(oa.Scopes) > 0 {
		q.Set("scope", strings.Join(oa.Scopes, oa.ScopeSeparator))
	}
	if oa.UsePKCE() {
		sum := sha256.Sum256([]byte(verifier))
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		q.Set("code_challenge_method", "S256")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Complete exchanges an authorization code for a token and stores it.
func (o *OAuth) Complete(ctx context.Context, wantInstanceID, state, code string) (string, error) {
	now := o.now()
	o.mu.Lock()
	pa, ok := o.pending[state]
	if !ok {
		o.mu.Unlock()
		return "", ErrOAuthStateInvalid
	}
	if now.Sub(pa.CreatedAt) > PendingAuthTTL {
		delete(o.pending, state)
		o.mu.Unlock()
		return "", ErrOAuthStateInvalid
	}
	if wantInstanceID != "" && wantInstanceID != pa.InstanceID {
		o.mu.Unlock()
		return pa.InstanceID, ErrOAuthStateInvalid
	}
	delete(o.pending, state) // states are single-use
	o.mu.Unlock()

	inst, err := o.Store.GetPluginInstance(ctx, pa.InstanceID)
	if err != nil {
		return pa.InstanceID, err
	}
	p, oa, err := o.supported(inst)
	if err != nil {
		return pa.InstanceID, err
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", pa.RedirectURI)
	if oa.UsePKCE() {
		form.Set("code_verifier", pa.Verifier)
	}
	resp, err := o.tokenRequest(ctx, p, inst, form)
	if err != nil {
		return pa.InstanceID, err
	}
	scope := resp.Scope
	if scope == "" {
		scope = requestedScope(oa)
	}
	if err := o.saveToken(ctx, inst.ID, tokenData{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		TokenType:    resp.TokenType,
	}, scope, expiryFrom(now, resp.ExpiresIn), now, now); err != nil {
		return pa.InstanceID, err
	}
	o.Log.Info("oauth connected", "instance_id", inst.ID, "plugin", inst.PluginName)
	return inst.ID, nil
}

// Cancel removes a pending authorization and returns its instance ID.
func (o *OAuth) Cancel(state string) (instanceID string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	pa, ok := o.pending[state]
	if !ok {
		return ""
	}
	delete(o.pending, state)
	return pa.InstanceID
}

// AccessToken returns a valid access token for the instance, refreshing it
// first when forced or when it expires within TokenExpiryMargin.
func (o *OAuth) AccessToken(ctx context.Context, inst model.PluginInstance, force bool) (string, error) {
	p, _, err := o.supported(inst)
	if err != nil {
		return "", err
	}
	row, found, err := o.Store.GetOAuthToken(ctx, inst.ID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", ErrOAuthNotConnected
	}
	td, err := o.loadToken(row)
	if err != nil {
		return "", err
	}
	now := o.now()
	if !force && (row.ExpiresAt == nil || now.Add(TokenExpiryMargin).Before(*row.ExpiresAt)) {
		return td.AccessToken, nil
	}
	if td.RefreshToken == "" {
		return "", fmt.Errorf("%w (the provider gave no refresh token)", ErrOAuthNotConnected)
	}

	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", td.RefreshToken)
	resp, err := o.tokenRequest(ctx, p, inst, form)
	if err != nil {
		var te *tokenError
		if errors.As(err, &te) && te.Code == "invalid_grant" {
			if delErr := o.Store.DeleteOAuthToken(ctx, inst.ID); delErr != nil {
				return "", delErr
			}
			o.Log.Warn("oauth refresh token rejected", "instance_id", inst.ID)
			return "", fmt.Errorf("%w (refresh token rejected)", ErrOAuthNotConnected)
		}
		return "", err
	}

	if resp.RefreshToken == "" {
		resp.RefreshToken = td.RefreshToken
	}
	if resp.TokenType == "" {
		resp.TokenType = td.TokenType
	}
	if resp.Scope == "" {
		resp.Scope = row.Scope
	}
	if err := o.saveToken(ctx, inst.ID, tokenData{
		AccessToken:  resp.AccessToken,
		RefreshToken: resp.RefreshToken,
		TokenType:    resp.TokenType,
	}, resp.Scope, expiryFrom(now, resp.ExpiresIn), row.ConnectedAt, now); err != nil {
		return "", err
	}
	return resp.AccessToken, nil
}

// Status returns the instance's connection status.
func (o *OAuth) Status(ctx context.Context, inst model.PluginInstance, baseURL string) (model.OAuthStatus, error) {
	p, oa, err := o.supported(inst)
	if err != nil {
		return model.OAuthStatus{}, err
	}
	st := model.OAuthStatus{
		RedirectURI:    o.RedirectURI(p, baseURL),
		ManualRedirect: oa.RedirectURI != "",
	}
	row, found, err := o.Store.GetOAuthToken(ctx, inst.ID)
	if err != nil {
		return st, err
	}
	if !found {
		return st, nil
	}
	st.Connected = true
	st.Scope = row.Scope
	st.ExpiresAt = row.ExpiresAt
	st.ConnectedAt = &row.ConnectedAt
	st.RefreshedAt = &row.RefreshedAt
	return st, nil
}

// Disconnect removes the stored token. It returns nil when there was none.
func (o *OAuth) Disconnect(ctx context.Context, instanceID string) error {
	return o.Store.DeleteOAuthToken(ctx, instanceID)
}

// tokenData is the plaintext stored inside plugin_oauth_tokens.token_enc.
type tokenData struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
}

// tokenResponse is a successful token endpoint response.
type tokenResponse struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	Scope        string
	ExpiresIn    int64 // seconds; 0 means no expiry reported
}

// tokenError is a token endpoint error. Unwrap makes it match
// ErrOAuthExchange while keeping the provider's error code.
type tokenError struct {
	Status      int
	Code        string
	Description string
}

// Error implements error.
func (e *tokenError) Error() string {
	msg := "oauth token request failed"
	if e.Status != 0 {
		msg += fmt.Sprintf(": token endpoint returned %d", e.Status)
	}
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Description != "" {
		if e.Code != "" {
			msg += " (" + e.Description + ")"
		} else {
			msg += ": " + e.Description
		}
	}
	return msg
}

// Unwrap makes errors.Is(err, ErrOAuthExchange) true.
func (e *tokenError) Unwrap() error { return ErrOAuthExchange }

// tokenBody is a raw token endpoint response, JSON or form encoded.
type tokenBody struct {
	AccessToken      string          `json:"access_token"`
	RefreshToken     string          `json:"refresh_token"`
	TokenType        string          `json:"token_type"`
	Scope            string          `json:"scope"`
	ExpiresIn        json.RawMessage `json:"expires_in"`
	Error            string          `json:"error"`
	ErrorDescription string          `json:"error_description"`
}

// tokenRequest POSTs a token request and parses the response.
func (o *OAuth) tokenRequest(ctx context.Context, p *LoadedPlugin, inst model.PluginInstance, form url.Values) (tokenResponse, error) {
	clientID, secret, err := o.clientCredentials(p, inst)
	if err != nil {
		return tokenResponse{}, err
	}
	oa := p.Manifest.OAuth
	basic := oa.ClientAuth == "basic" && secret != ""
	if !basic {
		form.Set("client_id", clientID)
		if secret != "" {
			form.Set("client_secret", secret)
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oa.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("%w: %v", ErrOAuthExchange, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if basic {
		creds := url.QueryEscape(clientID) + ":" + url.QueryEscape(secret)
		req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(creds)))
	}

	client := o.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("%w: %v", ErrOAuthExchange, err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("%w: %v", ErrOAuthExchange, err)
	}

	tb, parseErr := parseTokenBody(data)
	if parseErr != nil {
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return tokenResponse{}, &tokenError{Status: res.StatusCode}
		}
		return tokenResponse{}, fmt.Errorf("%w: %v", ErrOAuthExchange, parseErr)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 || tb.Error != "" {
		return tokenResponse{}, &tokenError{
			Status:      res.StatusCode,
			Code:        tb.Error,
			Description: tb.ErrorDescription,
		}
	}
	if tb.AccessToken == "" {
		return tokenResponse{}, fmt.Errorf("%w: response has no access_token", ErrOAuthExchange)
	}
	return tokenResponse{
		AccessToken:  tb.AccessToken,
		RefreshToken: tb.RefreshToken,
		TokenType:    tb.TokenType,
		Scope:        tb.Scope,
		ExpiresIn:    parseExpiresIn(tb.ExpiresIn),
	}, nil
}

// parseTokenBody parses a JSON body, falling back to form encoding.
func parseTokenBody(data []byte) (tokenBody, error) {
	var tb tokenBody
	if err := json.Unmarshal(data, &tb); err == nil {
		return tb, nil
	}
	values, err := url.ParseQuery(string(data))
	if err != nil {
		return tokenBody{}, err
	}
	tb = tokenBody{
		AccessToken:      values.Get("access_token"),
		RefreshToken:     values.Get("refresh_token"),
		TokenType:        values.Get("token_type"),
		Scope:            values.Get("scope"),
		Error:            values.Get("error"),
		ErrorDescription: values.Get("error_description"),
	}
	if v := values.Get("expires_in"); v != "" {
		tb.ExpiresIn = json.RawMessage(strconv.Quote(v))
	}
	return tb, nil
}

// parseExpiresIn accepts a JSON number or a numeric string.
func parseExpiresIn(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n float64
	if err := json.Unmarshal(raw, &n); err == nil {
		return int64(n)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return v
		}
	}
	return 0
}

// expiryFrom converts expires_in seconds into an absolute time. Zero means
// no expiry.
func expiryFrom(now time.Time, expiresIn int64) *time.Time {
	if expiresIn <= 0 {
		return nil
	}
	t := now.Add(time.Duration(expiresIn) * time.Second)
	return &t
}

// requestedScope joins the manifest scopes with the configured separator.
func requestedScope(oa *model.PluginOAuth) string {
	if len(oa.Scopes) == 0 {
		return ""
	}
	return strings.Join(oa.Scopes, oa.ScopeSeparator)
}

// saveToken encrypts and stores a token.
func (o *OAuth) saveToken(ctx context.Context, instanceID string, td tokenData, scope string, expiresAt *time.Time, connectedAt, refreshedAt time.Time) error {
	raw, err := json.Marshal(td)
	if err != nil {
		return err
	}
	enc, err := o.Box.Encrypt(string(raw))
	if err != nil {
		return err
	}
	return o.Store.SaveOAuthToken(ctx, store.OAuthToken{
		PluginInstanceID: instanceID,
		TokenEnc:         enc,
		Scope:            scope,
		ExpiresAt:        expiresAt,
		ConnectedAt:      connectedAt,
		RefreshedAt:      refreshedAt,
	})
}

// loadToken decrypts a stored token.
func (o *OAuth) loadToken(row store.OAuthToken) (tokenData, error) {
	plain, err := o.Box.Decrypt(row.TokenEnc)
	if err != nil {
		return tokenData{}, fmt.Errorf("decrypting oauth token: %w", err)
	}
	var td tokenData
	if err := json.Unmarshal([]byte(plain), &td); err != nil {
		return tokenData{}, fmt.Errorf("decoding oauth token: %w", err)
	}
	return td, nil
}

// randomToken returns 32 random bytes as base64url without padding.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
