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
    }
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

If any rule fails, the plugin's load error is recorded (`LoadedPlugin.Err`) and it can't be
used.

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
| `JSON`, `Date`, `Math` | Built into goja |

During **manifest loading**, the plugin runs in a runtime where `http.fetch`, `secrets.get`
and `cache.*` all throw `not available while loading`. Plugins must not do work at the top
level.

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
