# Writing plugins

Solar View talks to the outside world through **plugins**: small JavaScript files that read
your inverter, fetch the weather, switch loads or send alerts. You can add or edit a plugin
while the app is running, and the change is picked up within a second.

This guide shows how to write your own. If you only want to use the plugins that ship with
Solar View, see the [README](../../README.md) instead.

> The exact rules are in [`docs/spec/03-plugins.md`](../spec/03-plugins.md). If this guide and
> the spec ever disagree, the spec is right.

## Contents

- [The four plugin types](#the-four-plugin-types)
- [Your first plugin in five minutes](#your-first-plugin-in-five-minutes)
- [Where plugins live](#where-plugins-live)
- [The manifest](#the-manifest)
- [Configuration and secrets](#configuration-and-secrets)
- [Signing in with OAuth](#signing-in-with-oauth)
- [What a plugin can use (the host API)](#what-a-plugin-can-use-the-host-api)
- [Inverter plugins](#inverter-plugins)
- [Weather plugins](#weather-plugins)
- [Load controller plugins](#load-controller-plugins)
- [Alert plugins](#alert-plugins)
- [The Test button](#the-test-button)
- [Testing and debugging](#testing-and-debugging)
- [Customizing a bundled plugin](#customizing-a-bundled-plugin)
- [Checklist](#checklist)

## The four plugin types

| Type | What it does | Function you write | How often it's called |
|---|---|---|---|
| `inverter` | Reads battery level and power flows from an inverter | `fetch` | Every inverter polling interval (1 minute by default) |
| `weather` | Supplies observed and forecast sunshine, temperature, etc. | `fetch` | Every weather polling interval (1 hour by default) |
| `load_controller` | Switches a real device on or off to follow the plan | `apply` (and optionally `read`) | When the plan for *now* changes (`read`: every minute) |
| `alert` | Delivers alerts somewhere: chat, push, email gateway… | `send` | When an alert is raised or resolved |

One plugin can be set up several times. Each setup is a **plugin instance** with its own
settings, for example two `deye` instances for two different Deye accounts.

## Your first plugin in five minutes

Say your inverter has a local web page at `http://192.168.1.50/status.json` that returns:

```json
{ "soc": 82, "pv": 1430, "load": 420, "batt": -1010 }
```

Create the file `data/plugins/my-inverter/index.js` (the `data` folder is your
`--data-dir`):

```js
// My inverter: reads the local status page.
module.exports = {
  manifest: {
    name: "my-inverter",          // must match the folder name
    version: "1.0.0",
    type: "inverter",
    title: "My inverter",
    description: "Reads status.json from the inverter's local web page.",
    config_schema: {
      type: "object",
      properties: {
        url: { type: "string", title: "Status URL", format: "uri",
               default: "http://192.168.1.50/status.json" }
      },
      required: ["url"],
      additionalProperties: false
    }
  },

  fetch(config, args) {
    const res = http.fetch({ url: config.url });
    if (res.status !== 200) {
      throw new Error("status page returned HTTP " + res.status);
    }
    const s = JSON.parse(res.body);
    return [{
      timestamp: new Date().toISOString(),
      state_of_charge: s.soc,
      pv_power: s.pv,
      load_power: s.load,
      battery_power: s.batt     // positive = discharging, negative = charging
    }];
  }
};
```

Then:

1. Open **Plugins** in the web UI. `my-inverter` appears in the list. If it shows a red load
   error instead, fix what it says and save the file again.
2. Go to **Plugin instances → Add**, pick `my-inverter`, give it a name and check the URL.
3. Press **Test**. You should see the snapshot your plugin returned.
4. Link the instance to your power plant under **Power plants**.

That's a complete, working plugin. The rest of this guide explains each part in more detail.

## Where plugins live

```
<data-dir>/plugins/            (or --plugin-dir / SOLARVIEW_PLUGIN_DIR)
├── open-meteo/
│   └── index.js
├── my-inverter/
│   ├── index.js               ← required: the plugin itself
│   └── README.md              ← optional: notes for humans
└── ...
```

- Each plugin is a folder with an `index.js` file inside. The folder name must equal the
  plugin's `name`.
- **Only `index.js` is loaded.** You can keep other files in the folder, such as a README, but
  the plugin can't load them: there is no `require` or `import`. Put everything your plugin
  needs into `index.js`.
- **Hot reload.** Solar View watches this folder. Save a change and the plugin is reloaded
  within about half a second. Instances use the new code on their next call.
  - If the new version has an error (a syntax error or a bad manifest), Solar View keeps
    running the last good version and shows the error on the **Plugins** page.
  - Deleting a plugin's folder disables its instances. Their settings are kept, so putting the
    folder back brings them back.

## The manifest

Every plugin assigns an object to `module.exports` with a `manifest` and one or more
functions. `index.js` is a plain script, not an ES module, so write
`module.exports = { ... }`, not `export default`.

| Field | Required | Rule |
|---|---|---|
| `name` | yes | Lowercase letters, digits and `-`, starting with a letter or digit, at most 63 characters. **Must equal the folder name.** |
| `version` | yes | `MAJOR.MINOR.PATCH`, digits only, e.g. `1.2.0` |
| `type` | yes | `inverter`, `weather`, `load_controller` or `alert` |
| `title` | yes | Name shown in the UI, 1–100 characters |
| `description` | no | Up to 500 characters, shown in the UI |
| `config_schema` | yes | A JSON Schema for the settings, with `"type": "object"`. See below. |

If any rule is broken, the plugin doesn't load and the **Plugins** page shows why.

> **Don't do any work at the top level of the file.** Solar View runs your file once just to
> read the manifest. During that run, `http.fetch`, `secrets.get` and `cache` all throw
> `not available while loading`. Keep all real work inside your functions. Plain helper
> functions and constants at the top level are fine.

## Configuration and secrets

`config_schema` describes your plugin's settings. Solar View uses it to draw the settings form
in the UI and to check what the user entered. Your functions receive the saved settings as
their first argument, `config`.

```js
config_schema: {
  type: "object",
  properties: {
    host:     { type: "string",  title: "Host", description: "IP address or host name" },
    port:     { type: "integer", title: "Port", default: 502, minimum: 1, maximum: 65535 },
    mode:     { type: "string",  title: "Mode", enum: ["fast", "safe"], default: "safe" },
    verbose:  { type: "boolean", title: "Log every request" },
    api_key:  { type: "string",  title: "API key", "x-secret": true }
  },
  required: ["host", "api_key"],
  additionalProperties: false
}
```

**What the form can show:**

| Schema | Form input |
|---|---|
| `type: "string"` | Text box. `format: "uri"` gives a URL box, `enum` gives a drop-down, `"x-secret": true` gives a password box. |
| `type: "number"` or `"integer"` | Number box, honouring `minimum` and `maximum` |
| `type: "boolean"` | Checkbox |
| `type: "object"` | A nested group of fields |
| `type: "array"` of strings or numbers | A list with add/remove buttons |
| Anything else | A raw JSON text box |

Use `title` for the label and `description` for help text. Required fields get an asterisk.

**Secrets.** Mark passwords, API keys and tokens with `"x-secret": true`. Secret values are:

- encrypted in the database,
- never sent back to the browser after they're saved, and
- **not** included in `config`. Read them with `secrets.get("api_key")` instead.

Only **top-level string** properties can be secret. A secret inside a nested object, or on a
non-string property, is ignored (with a warning in the log).

**Defaults.** The form fills in `default` values when the user creates an instance. But if you
later add a new setting to your plugin, existing instances won't have it until someone edits
and saves them. Always cope with optional settings being missing:

```js
const port = config.port != null ? config.port : 502;
```

**Changing the schema.** If a new version of your plugin's schema rejects an instance's
existing settings (for example, you add a new required field), that instance is disabled and
flagged in the UI until someone edits and saves it.

## Signing in with OAuth

Some APIs don't use an API key. The user signs in to the provider, the provider sends them
back to Solar View, and your plugin receives an access token. Add an `oauth` block to your
manifest and Solar View does the whole flow for you: it opens the provider's consent page,
catches the redirect, encrypts the tokens, and refreshes them before they expire.

Use OAuth only when the provider expects a user to approve access. If the API gives the user a
plain API key, keep using an `"x-secret": true` setting and `secrets.get` — that's simpler.

### The manifest block

```js
module.exports = {
  manifest: {
    name: "my-inverter",
    version: "1.0.0",
    type: "inverter",
    title: "My inverter",
    config_schema: {
      type: "object",
      properties: {
        client_id:     { type: "string", title: "Client ID" },
        client_secret: { type: "string", title: "Client secret", "x-secret": true }
      },
      required: ["client_id", "client_secret"]
    },
    oauth: {
      authorize_url: "https://auth.example.com/oauth/authorize",
      token_url: "https://auth.example.com/oauth/token",
      scopes: ["read:inverter", "offline_access"],
      client_id_field: "client_id",
      client_secret_field: "client_secret"
    }
  },
  fetch(config, args) { /* ... */ }
};
```

All fields:

| Field | Meaning | Default |
|---|---|---|
| `authorize_url` | The provider's consent page. Required. | – |
| `token_url` | The provider's token endpoint. Required. | – |
| `scopes` | List of scopes to request. | `[]` |
| `scope_separator` | `" "` or `","`, how scopes are joined. | `" "` |
| `client_id` | App ID you ship in the plugin. Use **either** this or `client_id_field`. | – |
| `client_id_field` | Name of a config setting that holds the user's own app ID. | – |
| `client_secret` | App secret you ship in the plugin. | – |
| `client_secret_field` | Name of an `x-secret` config setting with the user's app secret. | – |
| `client_auth` | `"body"` or `"basic"`, how the client ID and secret are sent to the token endpoint. | `"body"` |
| `pkce` | Use PKCE (S256). Leave this on. | `true` |
| `redirect_uri` | A fixed redirect address, if you registered one for a shared app. | – |
| `authorize_params` | Extra query parameters for the consent page, e.g. `{ prompt: "consent" }`. | `{}` |

Only the authorization code flow is supported. Don't set both a literal and a setting for the
client ID, and don't set both `client_secret` and `client_secret_field`.

### A shared app or the user's own app

A plugin can ship one app that every Solar View user signs in through (`client_id`, and
sometimes `client_secret`), or each user can register their own app with the provider and type
the ID and secret into the instance settings (`client_id_field`, `client_secret_field`).

A literal `client_secret` in your plugin file is **not** a secret: anyone with the file can read
it. Only ship one when the provider hands out secrets for installed apps. When users make their
own app, mark the secret field `"x-secret": true` so Solar View encrypts it.

### The redirect URI

By default Solar View uses

```
<your Solar View address>/api/oauth/callback
```

and shows it in the instance form. Ask the user to register that exact address as the app's
redirect (callback) URL. Solar View takes the scheme and host from the browser request, so it
also works behind a reverse proxy.

If you have a shared app whose redirect address was registered once and points somewhere else,
set `redirect_uri` in the manifest. The provider will then send the user to that address, which
may not reach Solar View; the form lets the user paste the full address they landed on, and
Solar View picks the code out of it.

### Using the token

Call `oauth.accessToken()` when you make a request. Solar View refreshes it first if it expires
within a minute:

```js
fetch(config, args) {
  let token = oauth.accessToken();
  let res = http.fetch({
    url: "https://api.example.com/v1/status",
    headers: { Authorization: "Bearer " + token }
  });
  if (res.status === 401) {
    // The provider rejected a token that had not expired yet: refresh and retry once.
    token = oauth.refresh();
    res = http.fetch({
      url: "https://api.example.com/v1/status",
      headers: { Authorization: "Bearer " + token }
    });
  }
  // ...
}
```

Tokens live in the plugin instance, encrypted, and are never written to logs. Don't keep them
in `cache`; ask for them every time with `oauth.accessToken()`.

Both functions throw if the user hasn't connected the account yet or if a refresh fails. If you
let that error escape, the instance shows "oauth account not connected: open the plugin instance
and click Connect" and stops working until the user connects it again.

### What the user sees

The instance form gets an **Account connection** section with a Connect button and the redirect
URI to register. Clicking Connect saves the form, sends the browser to the provider's consent
page, and comes back to Solar View. The section then shows Connected until the user clicks
Disconnect.

## What a plugin can use (the host API)

Plugins run in a sandboxed JavaScript engine ([goja](https://github.com/dop251/goja)). You can
use modern syntax such as `const`/`let`, arrow functions and template strings, but none of the
browser or Node.js APIs. These globals are available:

| Global | What it does |
|---|---|
| `http.fetch(request)` | Makes an HTTP request and **waits for the answer** (it is synchronous, not a promise). |
| `secrets.get(name)` | Returns the value of a secret setting, or `null` |
| `cache.get(key)`, `cache.set(key, value, ttl_seconds)` | A small in-memory store for this instance, e.g. for login tokens |
| `oauth.accessToken()` | Returns a valid access token for the connected account, refreshing it if it expires within a minute |
| `oauth.refresh()` | Forces a refresh and returns the new access token; call it after a `401` |
| `console.log/info/warn/error(...)`, `log.info/warn/error(...)` | Writes to the Solar View log, tagged with the plugin and instance |
| `JSON`, `Date`, `Math`, and the rest of standard JavaScript | As usual |

There's **no** `require`, `import`, `setTimeout`, `fetch()` (use `http.fetch`), file access or
process access.

### `http.fetch`

```js
const res = http.fetch({
  url: "https://api.example.com/v1/status",   // http or https only
  method: "POST",                             // default "GET"
  headers: { Authorization: "Bearer " + token },
  body: { station: 42 },                      // object → sent as JSON; string → sent as is
  timeout_ms: 15000                           // default 15 s
});

res.status    // 200
res.headers   // { "content-type": "application/json", ... } (names are lowercase)
res.body      // the response as a string; use JSON.parse(res.body) for JSON
```

- When `body` is an object, it's sent as JSON and `Content-Type: application/json` is added for
  you (unless you set it yourself).
- **A 4xx or 5xx status does not throw.** Check `res.status` yourself. Network errors, such as
  an unreachable host or a timeout, do throw.
- Responses larger than 10 MiB throw `response too large`.

### `cache`

Every call runs in a **fresh** JavaScript engine, so ordinary variables don't survive between
calls. Use `cache` when you need to remember something, such as a login token:

```js
function getToken(config) {
  let token = cache.get("token");
  if (token) return token;

  const res = http.fetch({
    url: config.api_url + "/login",
    method: "POST",
    body: { user: config.username, password: secrets.get("password") }
  });
  if (res.status !== 200) throw new Error("login failed: HTTP " + res.status);

  token = JSON.parse(res.body).token;
  cache.set("token", token, 3000);   // keep it for 50 minutes
  return token;
}
```

The cache belongs to one instance. It's cleared when Solar View restarts and whenever the
plugin is reloaded. Values must be JSON-serializable.

### The rules your code runs under

- **Everything is synchronous.** `async` functions and promises aren't supported. If your
  function returns a promise, the call fails with `async functions are not supported`.
- **30-second time limit per call.** A call that runs longer is stopped with
  `plugin call timed out after 30s`. Any HTTP request still in flight is cancelled too.
- **One call at a time per instance.** Calls for the same instance never overlap. Different
  instances can run at the same time.
- **Throw to report failure.** Throw an `Error` with a clear message. The message is shown
  in the UI as the instance's last error.
- **Repeated failures raise an alert.** After 3 failed calls in a row, Solar View raises a
  `plugin_error` alert for the instance. The next successful call clears it.

## Inverter plugins

```js
fetch(config, args)   // args = { from: "2026-12-09T10:00:00Z", to: "2026-12-09T10:01:00Z" }
  → array of snapshots
```

Return the readings taken between `args.from` and `args.to`. Each reading is a **snapshot**:

```js
{
  timestamp: "2026-12-09T10:00:42Z",  // when the reading was taken (UTC, RFC 3339)
  state_of_charge: 87.5,              // battery %, 0–100
  pv_power: 1430,                     // W from the panels right now
  load_power: 420,                    // W the house is using right now
  battery_power: -1010,               // W: positive = discharging, negative = charging
  curtailed: false                    // optional: true if PV is being held back (e.g. battery full)
}
```

Everything is in **watts (power), not watt-hours (energy)**. If your device only reports
energy counters, work out the average power over the interval yourself.

**What range will you be asked for?**

- **Normal polling** asks for roughly the last minute (at most the last 10 minutes). Most
  devices only have a "current values" reading. In that case, return a single snapshot of the
  latest values. That's fine.
- **History backfill.** When a new power plant is set up, or when the user presses the history
  button, Solar View asks for **the last 7 days**. If your device or cloud keeps history,
  return every reading in that range. This gives base-load learning and calibration a head
  start. If it doesn't keep history, just return the latest reading as usual.

  A simple way to tell the two apart, used by the bundled `deye` and `demo-inverter` plugins:

  ```js
  const spanMs = Date.parse(args.to) - Date.parse(args.from);
  if (spanMs > 3600 * 1000) {
    return fetchHistory(config, args.from, args.to);
  }
  return [fetchLatest(config)];
  ```

**What gets thrown away.** Solar View quietly drops (and logs) snapshots that are more than
2 minutes in the future or more than 24 hours old (except during a backfill), have a state of
charge outside 0–100, have a power value that isn't a finite number, or have a timestamp it
can't parse. Returning the same timestamp twice is harmless; duplicates are ignored. If you
return something that isn't an array, the whole call fails.

**Several inverters.** A power plant can link several inverter instances. Solar View adds
their powers together and averages their state of charge, weighted by battery capacity. One
instance should therefore report one inverter (or one cloud "station"), not the whole house
twice.

## Weather plugins

```js
fetch(config, args)
// args = {
//   latitude: 59.91, longitude: 10.75,
//   from: "2026-12-07T10:00:00Z", to: "2026-12-17T10:00:00Z",
//   arrays: [{ id: "a1b2...", azimuth_deg: 180, tilt_deg: 35 }]
// }
  → array of weather snapshots
```

Solar View normally asks for the past 2 days plus the whole forecast horizon (7 days by
default) plus one extra day. During a history backfill, `from` goes back 7 days instead.
Return whatever your provider has in that range (past observations are a bonus, not a
requirement), with one snapshot per time period, typically one per hour:

```js
{
  period_start: "2026-12-09T10:00:00Z",
  period_end:   "2026-12-09T11:00:00Z",
  kind: "forecast",                 // or "observation" for periods that are already over
  issued_at: "2026-12-09T09:00:00Z",// when this forecast was made

  // required
  ghi: 512,                         // W/m², global horizontal irradiance
  temperature: 4.2,                 // °C
  wind_speed: 3.1,                  // m/s at 10 m
  snow_depth: 0,                    // cm on the ground

  // recommended: without them, Solar View estimates them from ghi (less accurate)
  dni: 300,                         // W/m², direct normal irradiance
  dhi: 210,                         // W/m², diffuse horizontal irradiance

  // optional
  cloud_cover: 40,                  // %
  precipitation: 0,                 // mm over the period
  snowfall: 0,                      // cm over the period
  albedo: null,                     // 0–1 ground reflectance; default 0.2, or 0.6 with snow
  poa_irradiance: { "a1b2...": 640 },// W/m² on each array's panels, if your provider computes it
  ghi_p10: null, ghi_p90: null      // pessimistic / optimistic ghi, if your provider has them
}
```

Use `null` or leave a field out when you don't have a value. Don't set `source`; Solar View
fills it in.

**Get the time period right.** Irradiance values must be the **average over the period** from
`period_start` to `period_end`. Providers label their hours differently. Open-Meteo, for
example, labels each hourly value with the *end* of the hour it averages, so the bundled
`open-meteo` plugin sets `period_start = t − 1 hour` and `period_end = t`. Check your
provider's documentation: getting this wrong shifts every solar forecast by an hour.

**Observations and forecasts.**

- Mark a period `"observation"` once it has ended (`period_end` is in the past), and
  `"forecast"` otherwise.
- `issued_at` tells Solar View which forecast is newest. If your provider doesn't say when it
  produced the forecast, use the current time rounded down to the hour.
- For an observation, set `issued_at` to `period_end`.
- When several snapshots cover the same period, Solar View prefers an observation, otherwise
  the forecast with the latest `issued_at`.

**What gets thrown away.** Snapshots are dropped when `period_end` isn't after
`period_start`, the period is longer than 3 hours, a required value is missing, `ghi` is
negative, or `kind` isn't `observation` or `forecast`.

**Running out of forecast.** The forecast in the UI stops at the last hour that has weather.
If your provider only gives 3 days, the forecast is 3 days long.

**`arrays`** lists the plant's solar arrays (their id, compass direction and tilt). You only
need it if your provider can calculate the sunlight on tilted panels itself. In that case,
return it in `poa_irradiance`, keyed by array id.

## Load controller plugins

A load controller switches a real device on and off: a smart plug, a relay, an EV charger,
or a Home Assistant switch. The user links it to a [load profile](writing-load-profiles.md).
Solar View then turns the device on and off to follow the plan.

```js
apply(config, args)
// args = { profile: { id: "...", name: "Water heater" }, running: true, power_w: 2000 }
// Return nothing. Throw if switching failed.

read(config, args)              // optional
// args = { profile: { id: "...", name: "Water heater" } }
// Return { running: true, power_w: 1980 }, or { running: true, power_w: null } if you
// can't measure power, or null if you can't read the state at all.
```

**`apply`** is called when the plan for the current moment changes, for example when the
water heater should switch on. If it throws, Solar View records the error and tries again on
the next forecast run (at the latest 15 minutes later). After 3 failures in a row it raises a
`plugin_error` alert. Make `apply` safe to call twice with the same value: setting a switch
that's already on to "on" should just succeed.

**`read`** is optional, but worth writing if the device can report its state. Solar View calls
it every minute, and uses it to:

- **Notice manual switching.** If someone turns the device on or off by hand and it stays that
  way for more than 2 minutes after Solar View last switched it, the profile shows **Manual
  override**. Solar View stops switching it until the plan changes or the user presses
  **Resume automatic control**.
- **Learn your base load better.** Knowing exactly when a load ran lets Solar View subtract it
  from the house's history, so it isn't counted as always-on base load. `power_w` makes this
  more accurate.

**Safety.** Solar View can be restarted, lose network or crash. Think about what your device
should do if it stops hearing from Solar View. A heater that stays on forever might be a
problem. Many smart plugs support an "auto-off after N minutes" timer; consider using it.

When a profile is deleted, or its controller is unlinked, Solar View calls `apply` once with
`running: false`, ignoring any error.

See the bundled `http-switch` plugin (`plugins/http-switch/index.js`) for a complete example.

## Alert plugins

```js
send(config, alert)
// Return nothing. Throw if sending failed.
```

`alert` looks like this:

```js
{
  id: "f3a9...",
  type: "battery_empty",          // battery_empty, soc_below_minimum, profile_blocked,
                                  // curtailment, stale_data or plugin_error
  severity: "critical",           // info, warning or critical
  state: "active",                // "active" when raised, "resolved" when it clears
  power_plant: { id: "...", name: "Cabin" },     // null for plugin_error
  event_time: "2026-12-10T05:00:00Z",            // when it's predicted to happen; may be null
  subject: { id: "...", name: "Water heater" },  // the profile or plugin instance; may be null
  title: "Battery predicted empty Thu 05:00",
  message: "Battery predicted to reach reserve (20%) at Thu 05:00",
  url: "http://solarview.local:8080/plants/...",
  test: false                     // true only when the user presses Test
}
```

- `title` and `message` are written for people. Most alert plugins can just send those two
  and the `url`.
- Each alert is sent once when it becomes active. For `warning` and `critical` alerts, it's
  sent again when it's resolved. If you only want "problem" messages, return early when
  `alert.state === "resolved"`.
- If `send` throws, Solar View retries with backoff, 3 attempts in total. Failed deliveries
  are shown in the UI but don't raise more alerts.

A minimal chat-style plugin:

```js
send(config, alert) {
  const icon = alert.state === "resolved" ? "✅" : alert.severity === "critical" ? "🔴" : "🟡";
  const res = http.fetch({
    url: config.webhook_url,
    method: "POST",
    body: { text: icon + " " + alert.title + "\n" + alert.message + "\n" + alert.url }
  });
  if (res.status < 200 || res.status >= 300) {
    throw new Error("chat webhook returned HTTP " + res.status);
  }
}
```

## The Test button

Every instance has a **Test** button in the UI. It shows whatever the call returns, as JSON.
By default it:

| Type | Test does |
|---|---|
| `inverter`, `weather` | Calls `fetch` |
| `load_controller` | Calls `read` |
| `alert` | Calls `send` with a sample alert where `test: true` |

To change this, add your own `test(config, args)` function. It receives the same `args` as the
main function and can return anything JSON-serializable. This is useful for a connection
check that doesn't switch anything, or for returning extra diagnostics:

```js
test(config, args) {
  const res = http.fetch({ url: config.state_url });
  return { reachable: res.status === 200, status: res.status, body: res.body.slice(0, 200) };
}
```

## Testing and debugging

- **Plugins page.** Shows each plugin's version and any load error. If a reload failed, it
  also shows the last reload error, and the previous good version keeps running.
- **Plugin instances page.** Shows each instance's status: OK, failing (with the last error
  message), or disabled (with the reason: plugin missing, plugin failed to load, or settings no
  longer valid).
- **Logs.** `console.log(...)` and `log.info(...)` write to Solar View's log, tagged with your
  plugin name and instance ID. Objects are printed as JSON. Run with `--log-level debug` to
  see everything else Solar View is doing too.
- **Try things quickly.** Keep the UI open on the instance, edit `index.js`, save, and press
  **Test** again. No restart needed.
- **Try it without hardware.** For an inverter plugin, the bundled `demo-inverter` shows the
  shape of the data and how to handle a history request.

Common mistakes:

| Symptom | Likely cause |
|---|---|
| `manifest name "x" does not match directory "y"` | The folder and `manifest.name` differ |
| `plugin type "inverter" must export a fetch function` | The main function is missing or misspelled |
| `not available while loading` | You called `http.fetch`, `secrets.get` or `cache` at the top level of the file |
| `async functions are not supported` | Your function is `async` or returns a promise |
| Snapshots silently missing | Bad timestamp format, timestamps in local time instead of UTC, SOC as a fraction (0.87) instead of a percent (87), or watt-hours instead of watts |
| Solar forecast is an hour early or late | Wrong `period_start`/`period_end` for your provider's hour labels |
| Secret is `undefined` | Read it with `secrets.get("name")`, not `config.name` |
| Settings field missing after an update | Existing instances don't get new defaults; handle missing values in code |

## Customizing a bundled plugin

The plugins that ship with Solar View (`open-meteo`, `deye`, `demo-inverter`, `http-switch`,
`webhook-alert`) are owned by the app. When you update Solar View and a bundled plugin has a
newer version, your installed copy is replaced. The old copy is moved to
`<data-dir>/plugins.backup/<name>-<version>-<timestamp>/` first, so nothing is lost.

To make lasting changes to a bundled plugin, **copy it to a new folder with a new name**:

1. Copy `plugins/http-switch/` to `plugins/my-switch/`.
2. In `index.js`, set `name: "my-switch"` and change `title` so you can tell them apart.
3. Edit as you like. Solar View never touches it.

(If you edit a bundled plugin in place *and* give it a higher version number than the bundled
one, it won't be overwritten either. A separate name is clearer.)

## Checklist

- [ ] The folder name equals `manifest.name`; `version` is `x.y.z`
- [ ] Nothing runs at the top level except definitions
- [ ] Functions are synchronous; failures `throw new Error("clear message")`
- [ ] HTTP status codes are checked (`http.fetch` doesn't throw on 4xx/5xx)
- [ ] Passwords and keys are `"x-secret": true` and read with `secrets.get`
- [ ] OAuth plugins send `"Bearer " + oauth.accessToken()` and never store tokens in `cache` or logs
- [ ] Optional settings have fallbacks in code
- [ ] Power in **W**, energy in **Wh**, temperature in **°C**, SOC in **%**, timestamps in **UTC**
- [ ] Battery power: **positive = discharging**
- [ ] Weather: irradiance is the average over `[period_start, period_end)`
- [ ] Inverter: returns history when asked for a long range (if the device has it)
- [ ] Load controller: `apply` is safe to repeat; the device fails safe without Solar View
- [ ] Each call finishes well within 30 seconds
