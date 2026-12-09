# 03 Plugins

## Plugin format

A plugin is a directory inside the plugin directory:

```
<plugin-dir>/<name>/index.js     required, entry point
<plugin-dir>/<name>/...          other files are allowed but are NOT loadable (there is no require())
```

`index.js` is a classic script, not an ES module. Before running it, the runtime defines
`module` and `exports` globals. The script must assign its plugin object to `module.exports`:

```js
module.exports = {
  manifest: {
    name: "open-meteo",            // must equal the directory name
    version: "1.0.0",              // MAJOR.MINOR.PATCH, digits only
    type: "weather",               // "inverter" | "weather" | "load_controller" | "alert"
    title: "Open-Meteo",           // display name, 1–100 chars
    description: "Free weather forecasts from open-meteo.com",  // optional, ≤ 500 chars
    config_schema: {               // JSON Schema (draft 2020-12), must be type "object"
      type: "object",
      properties: { api_key: { type: "string", title: "API key", "x-secret": true } },
      required: [],
      additionalProperties: false
    },
    oauth: { /* optional, see "OAuth manifest block" below */ }
  },
  fetch(config, args) { /* ... */ return []; }
};
```

### Manifest validation (on load)

| Field | Rule |
|---|---|
| `name` | Matches `^[a-z0-9][a-z0-9-]{0,62}$` **and** equals the directory name |
| `version` | Matches `^\d+\.\d+\.\d+$` |
| `type` | One of the four types |
| `title` | 1–100 characters |
| `config_schema` | A JSON object with `"type": "object"` that compiles with `jsonschema.NewCompiler()` (draft 2020-12 default) |
| Required functions | Must be present for the type (see below) and be callable |
| `oauth` | Optional. If present, it must pass the rules in [OAuth manifest block](#oauth-manifest-block) |

If any rule fails, the plugin's load error is recorded (`LoadedPlugin.Err`) and it can't be
used.

### OAuth manifest block

A plugin of **any** type whose API needs OAuth 2.0 declares an `oauth` object in its manifest.
Solar View then runs the authorization code flow (with PKCE) for each plugin instance, stores
the tokens encrypted, refreshes them, and hands the plugin a valid access token through
`oauth.accessToken()` (see [Host API](#host-api)). Only the authorization code grant is
supported.

```js
oauth: {
  authorize_url: "https://auth.example.com/oauth/authorize",  // required
  token_url: "https://auth.example.com/oauth/token",          // required
  scopes: ["read:inverter", "offline_access"],                // optional, default []
  scope_separator: " ",                                       // optional, " " (default) or ","
  client_id: "abc123",                // exactly one of client_id / client_id_field
  // client_id_field: "client_id",    //   name of a config property the user fills in
  client_secret: "s3cr3t",            // optional; at most one of client_secret / client_secret_field
  // client_secret_field: "client_secret",
  client_auth: "body",                // optional, "body" (default) or "basic"
  pkce: true,                         // optional, default true (S256)
  redirect_uri: "https://example.com/solarview-callback",  // optional fixed redirect URI
  authorize_params: { prompt: "consent" }                   // optional extra authorize query params
}
```

Go type: `model.PluginOAuth` in `internal/model/plugin.go`, the field `PluginManifest.OAuth
*PluginOAuth` (`json:"oauth,omitempty"`). `PKCE` is a `*bool` so that a missing value can
default to `true`. `(*PluginOAuth).ApplyDefaults()` sets `scope_separator = " "`,
`client_auth = "body"` and `pkce = true` when they are missing or empty. It runs before
validation.

**Validation** (`plugin.ValidateOAuth(o *model.PluginOAuth, configSchema json.RawMessage,
secretFields []string) error`, in `internal/plugin/oauth_manifest.go`). The loader calls it
in `loadManifestAndFunctions`, after the schema compiles, whenever `manifest.OAuth != nil`.
The first failing rule is returned as the load error, using the exact message shown:

| Field | Rule | Error message |
|---|---|---|
| `authorize_url` | An absolute URL (`url.Parse` succeeds, scheme `http` or `https`, non-empty host), ≤ 2000 characters | `oauth.authorize_url must be an absolute http or https URL` |
| `token_url` | Same | `oauth.token_url must be an absolute http or https URL` |
| `redirect_uri` | Empty, or the same URL rule | `oauth.redirect_uri must be an absolute http or https URL` |
| `client_id` / `client_id_field` | Exactly one is non-empty | `oauth must set exactly one of client_id and client_id_field` |
| `client_id` | ≤ 500 characters | `oauth.client_id must be at most 500 characters` |
| `client_id_field` | Names a top-level property of `config_schema` with `"type": "string"` | `oauth.client_id_field "<name>" must be a top-level string property of config_schema` |
| `client_secret` / `client_secret_field` | Not both non-empty | `oauth must not set both client_secret and client_secret_field` |
| `client_secret` | ≤ 500 characters | `oauth.client_secret must be at most 500 characters` |
| `client_secret_field` | Is listed in `secretFields` (a top-level `x-secret` string property) | `oauth.client_secret_field "<name>" must be a top-level x-secret string property of config_schema` |
| `scopes` | ≤ 50 entries | `oauth.scopes must have at most 50 entries` |
| `scopes[i]` | Matches `^[\x21\x23-\x2B\x2D-\x5B\x5D-\x7E]+$` (RFC 6749 scope characters, without `,`) | `oauth.scopes[<i>] "<scope>" is not a valid scope` |
| `scope_separator` | `" "` or `","` | `oauth.scope_separator must be " " or ","` |
| `client_auth` | `"body"` or `"basic"` | `oauth.client_auth must be "body" or "basic"` |
| `authorize_params` | No key is one of `response_type`, `client_id`, `redirect_uri`, `scope`, `state`, `code_challenge`, `code_challenge_method` | `oauth.authorize_params must not set "<key>"` |

`authorize_params` values must be strings. A non-string value makes the manifest fail to
decode (`decoding manifest: ...`), which is also a load error.

**Where the client credentials come from.**
- `client_id` / `client_secret`: literal values that the plugin author ships in the plugin
  (a shared app registered by the author). A literal secret in a plugin file is not really
  secret. Use it only for providers that issue secrets to installed apps.
- `client_id_field` / `client_secret_field`: the user registers their own app with the
  provider and types the ID and secret into the instance config. `client_secret_field` must
  be an `x-secret` property, so it is encrypted like any other secret. `client_id_field` may
  be a plain or an `x-secret` string property.
- If `client_secret_field` is declared but empty in an instance's config, no secret is sent
  (public client). Plugin authors who need a secret mark the field `required` in the schema.

**The redirect (callback) URI.**
- By default the redirect URI is `<base URL>/api/oauth/callback`, where `<base URL>` is the
  scheme and host of the request that started the flow (see `08-api.md` § OAuth). The UI
  shows this URI so the user can register it with the provider.
- If the manifest sets `redirect_uri`, that exact value is used instead. This is for shared
  client IDs whose redirect URI was registered once by the plugin author. If that URI
  doesn't lead back to Solar View's callback, the user copies the address the provider sent
  them to and pastes it into the instance form, which calls the `oauth/complete` endpoint.

`GET /api/plugins` exposes only `oauth: true|false`. The `oauth` block itself (including a
literal `client_secret`) is never returned by the API.

### Required functions per type

All functions are **synchronous**. Promises and `async` functions aren't supported. If a
function returns a thenable, that's an error: `"async functions are not supported"`.

| Type | Function | Arguments | Returns |
|---|---|---|---|
| `inverter` | `fetch(config, args)` | `args = { from: ISO string, to: ISO string }` | Array of inverter snapshots (below) |
| `weather` | `fetch(config, args)` | `args = { latitude, longitude, from, to, arrays: [{ id, azimuth_deg, tilt_deg }] }` | Array of weather snapshots (below) |
| `load_controller` | `apply(config, args)` | `args = { profile: { id, name }, running: bool, power_w }` | Nothing (`undefined`). Throw to signal failure. |
| `load_controller` | `read(config, args)` *(optional)* | `args = { profile: { id, name } }` | `{ running: bool, power_w: number \| null }` |
| `alert` | `send(config, alert)` | Alert object (below) | Nothing. Throw to signal failure. |
| any | `test(config, args)` *(optional)* | Same `args` as the main function | Any JSON-serializable value shown in the UI. If missing, "Test" calls the main function (or `read` for controllers, or `send` with a test alert for alert plugins). |

**Inverter snapshot (returned by the plugin):**

```js
{ timestamp: "2026-12-08T14:03:00Z", state_of_charge: 87.5, pv_power: 1430, load_power: 420,
  battery_power: -1010, curtailed: false /* optional; omit or null if unknown */ }
```

**Weather snapshot (returned by the plugin):**

```js
{ period_start: "...Z", period_end: "...Z", kind: "forecast" /* or "observation" */,
  issued_at: "...Z",
  ghi: 512, dni: 300, dhi: 210,            // dni/dhi may be omitted or null
  temperature: 4.2, wind_speed: 3.1, snow_depth: 0,
  cloud_cover: 40, precipitation: 0, snowfall: 0, albedo: null,
  poa_irradiance: { "<array id>": 640 },   // optional
  ghi_p10: null, ghi_p90: null }
```

`source` is filled in by the host (`plugin_name`); plugins don't set it.

**Alert object (passed to `send`):** see `model.AlertMessage` in `internal/model/alert.go`.
Fields: `id`, `type`, `severity`, `state`, `power_plant { id, name }`, `event_time`,
`subject { id, name }` (profile or plugin instance; may be `null`), `title`, `message`, `url`,
`test` (bool, `true` only for the test button).

### Converting results to Go

1. `value.Export()` the returned value.
2. `json.Marshal` it.
3. `json.Unmarshal` into the Go struct (`model.PluginInverterSnapshot`,
   `model.PluginWeatherSnapshot`, `model.ControllerReading`).

All timestamps must be RFC 3339 strings. If a timestamp doesn't parse, drop that item and log
a warning with the index. If the top-level value isn't an array (for `fetch`), the whole call
fails.

## Runtime (`internal/plugin/runtime.go`)

- **Compile once, run fresh.** Compile each plugin once per file version with
  `goja.Compile(name, src, false)`. Every function call creates a **new** `goja.Runtime`
  (runtimes are not goroutine-safe), runs the compiled program, takes `module.exports`, and
  calls the function. Don't reuse runtimes.
- **Field names.** Call `vm.SetFieldNameMapper(goja.TagFieldNameMapper("json", true))`.
- **Arguments.** Pass `config` and `args` as `map[string]any` produced by JSON
  round-tripping, so the JS side sees plain objects.
- **Timeout.** Default 30 s per call (`Runtime.Timeout`). Use
  `t := time.AfterFunc(timeout, func(){ vm.Interrupt("timeout") })` and `defer t.Stop()`.
  The HTTP host function uses a context with the same deadline, so a blocked request is
  cancelled too. A timeout error message is `plugin call timed out after 30s`.
- **Panics.** Recover from them inside the call wrapper and turn them into errors.
- **Concurrency.** Calls for different instances may run at the same time. Calls for the
  **same instance** are serialized with a per-instance mutex.

### Host API

Install these globals before running the program:

| Global | Behaviour |
|---|---|
| `module`, `exports` | `module = { exports: {} }`, `exports = module.exports` |
| `console.log/info/warn/error(...args)` | Logs via `slog` with `plugin`, `instance_id` attributes. Arguments are joined with spaces; objects are JSON-stringified. |
| `log.info/warn/error` | Same as `console.*` |
| `http.fetch(req)` | Synchronous HTTP. `req = { url, method = "GET", headers = {}, body = string \| object \| null, timeout_ms = 15000 }`. If `body` is an object, it's JSON-encoded and `Content-Type: application/json` is set unless already present. Returns `{ status, headers: { lowercase-name: string }, body: string }`. Reads at most 10 MiB of the response body; beyond that it throws `response too large`. Network errors throw a JS `Error` with the Go error message. It does **not** throw on non-2xx status. Only `http` and `https` URLs are allowed. |
| `secrets.get(name)` | Returns the decrypted secret config value, or `null`. |
| `cache.get(key)` / `cache.set(key, value, ttl_seconds)` | In-memory per-instance cache (value must be JSON-serializable; it's stored as JSON). Cleared on restart and when the plugin reloads. For tokens and similar. |
| `oauth.accessToken()` | Returns a valid OAuth access token string for this instance. The host refreshes it first if it expires within 60 s. Throws if the plugin has no `oauth` manifest block (`this plugin does not declare oauth in its manifest`), if the instance isn't connected, or if a refresh fails (see [OAuth](#oauth-internalpluginoauthgo)). |
| `oauth.refresh()` | Forces a refresh and returns the new access token. Call it when the API rejects a token with 401 before it was due to expire. Throws like `accessToken()`, and also when there is no refresh token. |
| `JSON`, `Date`, `Math` | Built into goja |

During **manifest loading**, the plugin runs in a runtime where `http.fetch`, `secrets.get`,
`cache.*` and `oauth.*` all throw `not available while loading`. Plugins must not do work at
the top level.

The host does **not** add the token to requests automatically. Plugins send it themselves,
e.g. `headers: { Authorization: "Bearer " + oauth.accessToken() }`.

**Wiring.** `CallRequest` has a field `AccessToken func(ctx context.Context, force bool)
(string, error)`, and `hostEnv` has a matching `accessToken` field. `Host.invoke` sets it
only when `h.OAuth != nil` and `p.Manifest.OAuth != nil`, to a closure that calls
`h.OAuth.AccessToken(ctx, inst, force)`. The JS functions call it with the call's context
(`env.ctx`). `accessToken()` passes `force = false` and `refresh()` passes `force = true`. If
the field is nil, both functions throw `this plugin does not declare oauth in its manifest`.
Go errors become JS errors with `vm.NewGoError`, like `http.fetch`.

There's no `require`, `setTimeout`, filesystem or process access.

## Registry (`internal/plugin/registry.go`)

```go
type LoadedPlugin struct {
    Name     string
    Dir      string
    Manifest model.PluginManifest
    Program  *goja.Program   // nil if Err != nil
    Schema   *jsonschema.Schema
    Hash     string          // sha256 of index.js
    Bundled  bool
    Err      error           // load error, nil if OK
    LoadedAt time.Time
}
```

- `Registry` holds a `map[string]*LoadedPlugin` guarded by `sync.RWMutex`.
- `Get(name)` returns the current pointer. Callers keep the pointer for the length of one
  call, so a reload mid-call is safe.
- `LoadAll(ctx)`: for every subdirectory of the plugin dir, call `Load(ctx, name)`.
- `Load(ctx, name)`:
  1. Read `index.js`. Compute its hash. If the hash equals the currently loaded hash, do
     nothing.
  2. Compile it and extract and validate the manifest.
  3. **On success,** replace the entry and clear that instance's `cache`. Fire
     `OnChange(name)`.
  4. **On failure,** if a previous good version is loaded, keep it but set
     `LastReloadErr`. Otherwise store an entry with `Err` set. Log the error and fire
     `OnChange(name)`.
- `Remove(name)`: delete the entry and fire `OnChange(name)`.
- `OnChange` is a callback set by `app`. It runs instance reconciliation for that plugin and
  then `scheduler.Reload()`.

### Instance reconciliation (`plugin.Reconcile(ctx, store, registry, name)`)

For each instance with `plugin_name == name`:

1. **Plugin missing** → set `disabled_reason = "plugin_missing"`.
2. **Plugin has `Err` and no good version** → set `"plugin_load_error"`.
3. **Config doesn't validate** against the schema (after decrypting secrets) → set
   `"config_invalid"`.
4. **Otherwise** → set `disabled_reason = ""`. This re-enables instances that were disabled
   by the system.

When `disabled_reason` changes to a non-empty value, raise a `plugin_error` system alert for
that instance (see `07-alerts-control.md`). When it becomes empty, resolve the alert.

## Bundled plugins: install and update (`internal/plugin/install.go`)

`InstallBundled(bundled fs.FS, pluginDir, backupDir string) error` runs at startup, before
`LoadAll`. For each top-level directory `name` in `bundled` that contains `index.js`:

1. Read the bundled manifest version. Use the same manifest loader as the registry, run on
   the embedded source.
2. If `<pluginDir>/<name>/index.js` doesn't exist → copy the whole directory and continue.
3. Read the installed manifest version. If it fails to load, treat the version as `0.0.0`.
4. If `bundled > installed` (compare numerically, major then minor then patch):
   1. Move `<pluginDir>/<name>` to `<backupDir>/<name>-<installedVersion>-<unixSeconds>`
      with `os.Rename`, creating `backupDir` first.
   2. Copy the bundled directory into `<pluginDir>/<name>`.
   3. Log `bundled plugin updated` with the old and new versions.
5. Otherwise, leave it alone. This includes the case where installed > bundled, which means
   the user edited the plugin and bumped the version themselves.

Copied files get mode 0644 and directories 0755. Record bundled names in the registry so the
UI can show a "bundled" badge.

## Watcher (`internal/plugin/watcher.go`)

- Use `fsnotify`.
  - Watch `pluginDir` itself, plus every existing subdirectory. `fsnotify` isn't recursive.
  - When a `Create` event is for a new directory, add a watch on it.
- **Debounce** per plugin name: start or reset a 500 ms timer on each event, then handle it.
  - `<pluginDir>/<name>/index.js` exists → `registry.Load(ctx, name)`.
  - Otherwise, the plugin is in the registry → `registry.Remove(name)`.
- Ignore names starting with `.` and files other than `index.js` (but a change to any file
  in the directory still triggers the debounced check; checking the hash makes this cheap).
- If a watcher error occurs, log it and keep going.

## Plugin invocation helpers (`internal/plugin/host.go`)

These are the only functions other packages use to call plugins:

```go
func (h *Host) FetchInverter(ctx, inst model.PluginInstance, from, to time.Time) ([]model.InverterSnapshot, error)
func (h *Host) FetchWeather(ctx, inst model.PluginInstance, plant model.PowerPlant, from, to time.Time) ([]model.WeatherSnapshot, error)
func (h *Host) ApplyController(ctx, inst model.PluginInstance, p model.LoadProfile, running bool) error
func (h *Host) ReadController(ctx, inst model.PluginInstance, p model.LoadProfile) (*model.ControllerReading, bool /*supported*/, error)
func (h *Host) SendAlert(ctx, inst model.PluginInstance, msg model.AlertMessage) error
func (h *Host) Test(ctx, inst model.PluginInstance, plant *model.PowerPlant) (any, error)
```

`Host` has an `OAuth *OAuth` field (may be nil in tests). See
[OAuth](#oauth-internalpluginoauthgo).

Each helper does the following:
1. Checks that the instance is runnable and the plugin type matches. Otherwise it returns
   `ErrInstanceNotRunnable`.
2. Builds the config. Secrets are removed from `config` and made available to
   `secrets.get`.
3. Runs the call and converts the result.
4. Updates instance health in the store:
   - **On success:** `consecutive_failures = 0`, `last_success_at = now`, `last_error = ""`.
   - **On failure:** `consecutive_failures += 1`, `last_error = err.Error()` (truncated to
     500 characters).
   - **Alerts:** when `consecutive_failures` reaches 3, raise a `plugin_error` alert. The
     first success afterwards resolves it.

An `oauth.accessToken()` failure that the plugin doesn't catch fails the call like any other
error. So an instance that isn't connected shows `last_error = "oauth account not connected:
..."` and raises `plugin_error` after 3 failures.

## OAuth (`internal/plugin/oauth.go`)

`*plugin.OAuth` runs the authorization code flow and manages tokens for instances whose
plugin declares an `oauth` block. `app` builds it with `plugin.NewOAuth(registry, store, box,
log)` and assigns it to both `Host.OAuth` and `api.Server.OAuth`.

```go
type OAuth struct {
    Registry   *Registry
    Store      *store.Store
    Box        *secrets.Box
    HTTPClient *http.Client     // NewOAuth sets &http.Client{Timeout: 15 * time.Second}
    Log        *slog.Logger
    Now        func() time.Time // NewOAuth sets time.Now; always use .UTC()

    mu      sync.Mutex
    pending map[string]pendingAuth // keyed by state
}

type pendingAuth struct {
    InstanceID  string
    Verifier    string // PKCE code verifier ("" when pkce is false)
    RedirectURI string
    CreatedAt   time.Time
}

const PendingAuthTTL = 10 * time.Minute
const TokenExpiryMargin = 60 * time.Second

var (
    ErrOAuthNotSupported = errors.New("plugin does not use oauth")
    ErrOAuthNotConnected = errors.New("oauth account not connected: open the plugin instance and click Connect")
    ErrOAuthStateInvalid = errors.New("oauth authorization expired or unknown; click Connect again")
    ErrOAuthExchange     = errors.New("oauth token request failed")
)

// OAuthConfigError reports a missing instance config value needed to connect.
type OAuthConfigError struct{ Field, Message string } // Error(): "oauth: <Field> <Message>"

func NewOAuth(reg *Registry, st *store.Store, box *secrets.Box, log *slog.Logger) *OAuth
func (o *OAuth) RedirectURI(p *LoadedPlugin, baseURL string) string
func (o *OAuth) Begin(ctx context.Context, inst model.PluginInstance, baseURL string) (authorizeURL string, err error)
func (o *OAuth) Complete(ctx context.Context, wantInstanceID, state, code string) (instanceID string, err error)
func (o *OAuth) Cancel(state string) (instanceID string)
func (o *OAuth) AccessToken(ctx context.Context, inst model.PluginInstance, force bool) (string, error)
func (o *OAuth) Status(ctx context.Context, inst model.PluginInstance, baseURL string) (model.OAuthStatus, error)
func (o *OAuth) Disconnect(ctx context.Context, instanceID string) error
```

Every method that takes an instance first looks up `p := o.Registry.Get(inst.PluginName)`.
If `!p.Usable()` or `p.Manifest.OAuth == nil`, it returns `ErrOAuthNotSupported`.
`Disconnect`, `Cancel` and `RedirectURI` don't do this check.

**Resolving the client.** The helper `clientCredentials(p, inst) (id, secret string, err error)`
calls `o.Box.SplitConfig(inst.Config, p.SecretFields)`:
- `id` is `oauth.client_id` if set. Otherwise it is the value of `client_id_field`, taken
  from the secrets map if present, or else from `config[field]` when that is a string.
- `secret` is `oauth.client_secret` if set. Otherwise it is `secrets[client_secret_field]`
  (`""` if missing or not declared).
- If `id` is empty, it returns `&OAuthConfigError{Field: client_id_field, Message: "is required to connect"}`.

**`RedirectURI`** returns `oauth.redirect_uri` if set. Otherwise it returns
`strings.TrimSuffix(baseURL, "/") + "/api/oauth/callback"`.

**`Begin`**
1. Resolve the client (above).
2. `state` = 32 bytes from `crypto/rand`, encoded with `base64.RawURLEncoding`. If PKCE is
   on, `verifier` = another 32 random bytes, encoded the same way (43 characters).
3. Under `o.mu`, delete pending entries older than `PendingAuthTTL`, then store
   `pending[state] = {inst.ID, verifier, RedirectURI(p, baseURL), now}`.
4. Build the URL. Parse `authorize_url` and keep its existing query. Set every
   `authorize_params` entry, then `response_type=code`, `client_id`, `redirect_uri` and
   `state`. Set `scope` = `strings.Join(scopes, scope_separator)`, but only when there are
   scopes. When PKCE is on, also set `code_challenge` = `base64.RawURLEncoding(sha256(verifier))`
   and `code_challenge_method=S256`. Encode with `url.Values.Encode()`.

**`Complete`**
1. Under `o.mu`, look up `pending[state]`:
   - Missing → `ErrOAuthStateInvalid`.
   - Older than `PendingAuthTTL` → delete it, then `ErrOAuthStateInvalid`.
   - `wantInstanceID != ""` and it differs from the entry's instance → `ErrOAuthStateInvalid`,
     and **keep** the entry.
   - Otherwise delete it, because states are single-use.
2. Load the instance with `o.Store.GetPluginInstance` and check that the plugin supports
   OAuth. From here on, return the entry's instance ID together with any error.
3. Token request (below) with `grant_type=authorization_code`, `code`, `redirect_uri` (the
   pending entry's value), and `code_verifier` if PKCE is on.
4. Save the token with `ConnectedAt = RefreshedAt = now`. Log `oauth connected` at info with
   `instance_id` and `plugin`.

**`Cancel`** deletes `pending[state]` and returns its instance ID, or `""` if there was none.

**Token request** (helper used by `Complete` and refresh):
- Client authentication:
  - If `client_auth == "basic"` and `secret != ""`, send the header `Authorization: Basic
    base64(url.QueryEscape(id) + ":" + url.QueryEscape(secret))` (RFC 6749 §2.3.1).
  - Otherwise put `client_id` in the form, and `client_secret` too when `secret != ""`.
- `POST token_url` with headers `Content-Type: application/x-www-form-urlencoded` and
  `Accept: application/json`, using `o.HTTPClient` and the caller's `ctx`. Read at most
  1 MiB of the response.
- Parse the body as JSON. If that fails, parse it with `url.ParseQuery`, because some
  providers answer form-encoded. Fields: `access_token`, `refresh_token`, `token_type`,
  `scope`, `expires_in`, `error` and `error_description`. `expires_in` may be a JSON number
  or a numeric string.
- Errors:
  - A network error, a non-2xx status, a non-empty `error`, or a missing `access_token` is
    returned wrapped as `fmt.Errorf("%w: ...", ErrOAuthExchange)`.
  - The message is `oauth token request failed: token endpoint returned <status>:
    <error> (<error_description>)`, with the parts that are missing left out.
  - If there is no `access_token`, the message is `oauth token request failed: response has
    no access_token`.
  - The `error` code is kept, so refresh can detect `invalid_grant`: use the unexported type
    `tokenError{Status int; Code, Description string}`, wrapped so that both `errors.Is(err,
    ErrOAuthExchange)` and `errors.As(err, *tokenError)` work.
  - Never put the client secret, the code or any token in an error or a log line.
- `ExpiresAt` = `now + expires_in` seconds when `expires_in > 0`, otherwise `nil`, meaning
  the token never expires.

**Storage.**
- The token is stored with `o.Store.SaveOAuthToken`, using `store.OAuthToken` (`02-data.md`).
- `TokenEnc` = `o.Box.Encrypt(json.Marshal(tokenData{AccessToken, RefreshToken, TokenType}))`,
  with JSON names `access_token`, `refresh_token` and `token_type`.
- `Scope` is the response's `scope`. If that is empty, it is the requested scopes joined
  with `scope_separator`.

**`AccessToken`**
1. Check support. Get the token with `Store.GetOAuthToken`. If there is none, return
   `ErrOAuthNotConnected`. Decrypt `TokenEnc`.
2. If `!force` and (`ExpiresAt == nil` or `now + TokenExpiryMargin < ExpiresAt`), return
   the stored access token.
3. If the refresh token is empty, return `fmt.Errorf("%w (the provider gave no refresh
   token)", ErrOAuthNotConnected)`. Keep the stored row.
4. Refresh with a token request: `grant_type=refresh_token`, `refresh_token`. On success:
   - Keep the old refresh token, `token_type` and `scope` when the response leaves them empty.
   - Recompute `ExpiresAt`, set `RefreshedAt = now`, and keep `ConnectedAt`.
   - Save, then return the new access token.
5. If the refresh fails with `tokenError.Code == "invalid_grant"`:
   - Delete the stored token (`Store.DeleteOAuthToken`).
   - Log `oauth refresh token rejected` at warn with `instance_id`.
   - Return `fmt.Errorf("%w (refresh token rejected)", ErrOAuthNotConnected)`.
6. Any other refresh failure returns the error and keeps the stored token, so a temporary
   outage doesn't disconnect the instance.

Refreshes don't need their own lock. `AccessToken` is only called from inside plugin calls,
and `Runtime.Call` already serializes calls per instance.

**`Status`** returns `model.OAuthStatus`:
- `connected`: a token row exists.
- `scope`, `expires_at`, `connected_at` and `refreshed_at` come from the row, or are
  empty/null when there is none.
- `redirect_uri` = `RedirectURI(p, baseURL)`.
- `manual_redirect` = `oauth.redirect_uri != ""`.

**`Disconnect`** deletes the stored token. It returns nil if there was none. The token is not
revoked at the provider.

Pending authorizations live only in memory. A restart in the middle of a flow makes the
callback fail with `ErrOAuthStateInvalid`, and the user clicks Connect again.

## Bundled plugins (exact behaviour)

### `open-meteo` (weather) v1.0.0

- **Config:**
  - `model`: string, default `"best_match"`.
  - `api_url`: string, default `"https://api.open-meteo.com/v1/forecast"`.
- **Request** (`GET`, query string):
  - `latitude`, `longitude`
  - `hourly=temperature_2m,wind_speed_10m,shortwave_radiation,direct_normal_irradiance,diffuse_radiation,snow_depth,snowfall,cloud_cover,precipitation`
  - `wind_speed_unit=ms`
  - `timezone=GMT`
  - `timeformat=unixtime`
  - `past_days=2`
  - `forecast_days=` `ceil((to - now) / 1 day) + 1`, clamped to 1–16
  - `models=<model>`
- **Mapping** for each hourly index `i` with time `t` (Unix seconds):
  - Open-Meteo values are averages over the **preceding** hour, so `period_start = t − 3600`
    and `period_end = t`.
  - `ghi` = `shortwave_radiation`, `dni` = `direct_normal_irradiance`,
    `dhi` = `diffuse_radiation`.
  - `temperature` = `temperature_2m`, `wind_speed` = `wind_speed_10m`.
  - `snow_depth` = `snow_depth × 100` (metres → cm).
  - `snowfall`, `cloud_cover`, `precipitation` as given.
  - `kind` = `"observation"` if `period_end <= now`, else `"forecast"`.
  - `issued_at` = now truncated to the hour.
- **Skipping:** skip any entry where a required value is `null`.
- **Range:** only return entries whose period overlaps `[args.from, args.to)`.

### `demo-inverter` (inverter) v1.0.0

Generates plausible, deterministic data so the app can be developed without hardware.

- **Config:** `pv_peak_w` (default 3000), `base_load_w` (default 300), `battery_capacity_wh`
  (default 10000).
- **Behaviour:** returns one snapshot at `args.to` (rounded down to the minute). With `h` =
  UTC hour as a fraction (0–24):
  - `pv = max(0, pv_peak_w × sin(π × (h − 13 + 6) / 12))`. This peaks at 13:00 UTC; it's a
    demo.
  - `load = base_load_w + 200 × (h >= 17 && h < 22 ? 1 : 0)`.
  - `soc = 50 + 40 × sin(π × (h − 10) / 12)`.
  - `battery_power = load − pv`.

### `webhook-alert` (alert) v1.0.0

- **Config:** `url` (required, format `uri`), `secret_header_value` (`x-secret`, optional).
- **`send`:**
  - `POST` the alert object as JSON to `url`, with header
    `X-SolarView-Signature: <secret_header_value>` if set.
  - Throw if the status isn't 2xx.

### `http-switch` (load_controller) v1.0.0

- **Config:**
  - `on_url`, `off_url` (required)
  - `method` (`GET`/`POST`, default `POST`)
  - `state_url` (optional)
  - `state_on_value` (default `"on"`)
  - `auth_header_value` (`x-secret`, optional; sent as `Authorization`)
- **`apply`:** request `on_url` or `off_url`. Throw if not 2xx.
- **`read`:** only if `state_url` is set.
  1. `GET state_url`.
  2. `running = body.trim() === state_on_value`, or, if the body is JSON with a `state`
     field, compare that field instead.
  3. `power_w = null`.
- If `state_url` isn't set, `read` returns `null`. The host treats a `null` result from
  `read` as "not supported".
