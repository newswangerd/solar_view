# 08 HTTP API

## General rules

- **Routing.** Use the standard library `http.ServeMux` with Go 1.22 method patterns, e.g.
  `mux.HandleFunc("GET /api/power-plants/{id}", h.getPlant)`.
- **Bodies.** Requests and responses are JSON (`Content-Type: application/json`). Reject
  request bodies over 1 MiB (`http.MaxBytesReader`).
- **Unknown fields.** Decode with `DisallowUnknownFields`. An unknown field returns 400
  `bad_request`.
- **Errors** always have this shape:
  ```json
  { "error": { "code": "validation_failed", "message": "Invalid power plant", "fields": { "battery.capacity_wh": "must be greater than 0" } } }
  ```
  | Status | Code |
  |---|---|
  | 400 | `bad_request`, `validation_failed` |
  | 401 | `unauthorized` |
  | 403 | `csrf` |
  | 404 | `not_found`, `no_data` |
  | 409 | `already_set_up`, `in_use`, `conflict` |
  | 429 | `too_many_attempts` |
  | 500 | `internal` (log the real error; never send it to the client) |
- **Times** in query parameters are RFC 3339. Invalid values → 400.
- **Lists** are returned as JSON arrays, never `null`.
- **Request logging.** Middleware logs method, path, status and duration at `debug`. Requests
  that end in 5xx are logged at `error`.

### Middleware order (outermost first)

1. Recover
2. Request logging
3. Security headers: `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`,
   `X-Frame-Options: DENY`
4. CSRF (API only)
5. Auth (API only)

## Endpoints

### System and auth

| Method & path | Body | Response |
|---|---|---|
| `GET /api/health` | – | `{"status":"ok","version":"..."}` |
| `GET /api/session` | – | `{"authenticated":bool,"setup_required":bool}` |
| `POST /api/setup` | `{"password"}` | 204 + cookie |
| `POST /api/login` | `{"password"}` | 204 + cookie, or 401 |
| `POST /api/logout` | – | 204 |
| `PUT /api/password` | `{"current_password","new_password"}` | 204 |
| `GET /api/timezone?latitude=&longitude=` | – | `{"time_zone":"America/Denver"}` |

### Plugins and instances

| Method & path | Body | Response |
|---|---|---|
| `GET /api/plugins` | – | `[{name, version, type, title, description, config_schema, oauth, bundled, load_error, last_reload_error, loaded_at}]`. `oauth` is `true` when the manifest has an `oauth` block. The block itself is never returned. |
| `GET /api/plugin-instances?type=` | – | `[PluginInstance]` with secrets masked |
| `POST /api/plugin-instances` | `{plugin_name, name, config, enabled}` | 201 `PluginInstance` |
| `GET /api/plugin-instances/{id}` | – | `PluginInstance` |
| `PUT /api/plugin-instances/{id}` | `{name, config, enabled}` | `PluginInstance` |
| `DELETE /api/plugin-instances/{id}` | – | 204, or 409 `in_use` with `fields.references = "plant:<name>, profile:<name>"` |
| `POST /api/plugin-instances/{id}/test` | `{"power_plant_id": optional}` | `{"ok":bool,"result":any,"error":string,"duration_ms":int}` |

**Test behaviour by type.** Always returns 200; failures are reported with `ok: false`.

| Type | What "test" does |
|---|---|
| inverter | `fetch` for the last 10 minutes |
| weather | `fetch` for the next 24 hours. Requires `power_plant_id` for the location; without it, returns 400. |
| load_controller | `read`; if unsupported, the result is `"read not supported"` |
| alert | `send` with a test message (`test: true`) |

**Create and update** do the following:
1. Look up the plugin. If it doesn't exist or failed to load, return 400.
2. Merge secrets (`01-runtime.md`).
3. Validate against `config_schema`. Errors go into `fields` keyed by JSON pointer.
4. Encrypt secrets and save.
5. Call `scheduler.Reload()`.

### OAuth

The flow itself is specified in `03-plugins.md` § OAuth. Handlers live in
`internal/api/oauth_handlers.go` and use `Server.OAuth` (`*plugin.OAuth`).

**Base URL.** `requestBaseURL(r *http.Request) string` (in `server.go`) returns
`scheme + "://" + r.Host`. The scheme is `https` when `r.TLS != nil` or `X-Forwarded-Proto:
https` is present, and `http` otherwise. `recordBaseURL` reuses it. Endpoints that need a
redirect URI pass `requestBaseURL(r)` to `plugin.OAuth`.

| Method & path | Body | Response |
|---|---|---|
| `GET /api/plugin-instances/{id}/oauth` | – | `model.OAuthStatus` (`02-data.md`) |
| `POST /api/plugin-instances/{id}/oauth/start` | none (ignored) | `{"authorize_url": "..."}` |
| `POST /api/plugin-instances/{id}/oauth/complete` | `{"redirect_url": "..."}` | `model.OAuthStatus` |
| `DELETE /api/plugin-instances/{id}/oauth` | – | 204 (idempotent, also allowed when the plugin no longer uses OAuth) |
| `GET /api/oauth/callback?state=&code=&error=&error_description=` | – | 303 redirect into the UI (below). **Public**: no session required. |

**Errors for the instance endpoints:**
- Unknown instance → 404 `not_found`.
- `plugin.ErrOAuthNotSupported` (plugin missing, failed to load, or has no `oauth` block) →
  400 `bad_request` with message `plugin does not use oauth`. `DELETE` skips this check.
- `start`: `*plugin.OAuthConfigError` → 400 `validation_failed` with message `OAuth client is
  not configured` and `fields[<Field>] = <Message>` (e.g. `fields.client_id = "is required to
  connect"`). The instance doesn't have to be enabled to connect.
- `complete`, in this order. Every 400 `validation_failed` here uses the message `invalid
  redirect URL`. Like the other instance endpoints, `plugin.ErrOAuthNotSupported` (checked
  up front, or returned by `Complete`) gives 400 `bad_request`.
  1. `redirect_url` doesn't parse with `url.Parse`, or is empty → 400 `validation_failed`,
     `fields.redirect_url = "must be a URL"`.
  2. Its query has `error` → call `OAuth.Cancel(state)`, then 400 `validation_failed`,
     `fields.redirect_url = "the provider returned an error: <error>"`. Append `":
     <error_description>"` when present.
  3. `code` or `state` is missing → 400 `validation_failed`, `fields.redirect_url = "must
     contain the code and state parameters"`.
  4. `OAuth.Complete(ctx, id, state, code)` returns `ErrOAuthStateInvalid` → 400
     `validation_failed`, `fields.redirect_url = "this authorization expired or belongs to
     another instance; click Connect again"`.
  5. It returns an error matching `ErrOAuthExchange` → 400 `validation_failed`,
     `fields.redirect_url = err.Error()`.
  6. Any other error → 500.

**Callback** (`GET /api/oauth/callback`). This is the browser returning from the provider,
so it answers with `303 See Other` redirects, never JSON. Let `msg` be the error text,
truncated to 300 characters and escaped with `url.QueryEscape`.
- `error` present → `id := OAuth.Cancel(state)`, `msg = "authorization failed: <error>"`
  (append `": <error_description>"` when present).
- Otherwise, `state` or `code` empty → `id := ""`, `msg = "the provider did not return an
  authorization code"`.
- Otherwise `id, err := OAuth.Complete(ctx, "", state, code)`. If it fails, `msg =
  err.Error()`.
- Redirect to:
  - success: `/plugins/instances/<id>?oauth=connected`
  - failure with a known `id`: `/plugins/instances/<id>?oauth=error&message=<msg>`
  - failure without an `id`: `/plugins/instances?oauth=error&message=<msg>`
- Log failures at warn with `instance_id` (when known) and the error.

The callback is safe without a session because `state` is a single-use 256-bit secret that
expires after 10 minutes and is only created by an authenticated `start`.

### Power plants

| Method & path | Body | Response |
|---|---|---|
| `GET /api/power-plants` | – | `[PlantSummary]` (below) |
| `POST /api/power-plants` | `PowerPlant` | 201 `PowerPlant` |
| `GET /api/power-plants/{id}` | – | `PowerPlant` |
| `PUT /api/power-plants/{id}` | `PowerPlant` | `PowerPlant` |
| `DELETE /api/power-plants/{id}` | – | 204 (cascades: profiles, snapshots, weather, forecast, predictions, plant alerts) |
| `GET /api/power-plants/{id}/snapshots?from=&to=&resolution=raw\|hourly` | – | `[PlantSnapshot]` or `[PlantHourly]` |
| `GET /api/power-plants/{id}/weather?from=&to=` | – | `[WeatherSnapshot]` (as chosen by `WeatherForRange`) |
| `GET /api/power-plants/{id}/forecast` | – | `Forecast`, or 404 `no_data` |
| `POST /api/power-plants/{id}/forecast/run` | – | `Forecast` (synchronous `RunNow`) |
| `POST /api/power-plants/{id}/backfill` | – | `{ok, error}`. Force-loads up to a week of history, recalibrates and triggers a forecast. |
| `GET /api/power-plants/{id}/accuracy?days=14` | – | `[{hour_start, predicted_w, actual_w, curtailed, backfilled}]` |
| `GET /api/power-plants/{id}/base-load` | – | `{hour_w:[24], source:[24], computed_at}`. `source` is `learned`, `default`, `daily` or `profile` (see `06-forecast.md`). |
| `GET /api/power-plants/{id}/alerts?state=active\|resolved\|all` | – | `[Alert]`, including `plugin_error` alerts for referenced instances |

**Snapshot query rules:**
- `from` defaults to now − 24 h and `to` defaults to now.
- `resolution=raw` is allowed only for ranges ≤ 3 days; otherwise 400.
- Without a `resolution` parameter: use `raw` for ranges ≤ 2 days, otherwise `hourly`.

**`PlantSummary`:**

```json
{ "id", "name", "time_zone",
  "latest_snapshot": PlantSnapshot | null,
  "forecast_summary": { "generated_at", "stale", "min_soc_pct", "min_soc_time", "next_event": Event | null } | null,
  "active_alert_count": 3 }
```

**Create and update** do the following:
1. Decode the body.
2. `ApplyDefaults()`, then `Validate()`.
3. Check that referenced instances exist with the correct types.
4. Save.
5. Call `scheduler.Reload()` and `runner.InvalidatePlant(id)`, then `runner.Trigger(id)`.

### Load profiles

| Method & path | Body | Response |
|---|---|---|
| `GET /api/power-plants/{id}/load-profiles` | – | `[LoadProfile]` sorted by priority descending, each with `control: {manual_override, last_error, applied_running} \| null` |
| `POST /api/power-plants/{id}/load-profiles` | `LoadProfile` (`priority` ignored) | 201 `LoadProfile` (highest priority) |
| `PUT /api/load-profiles/{id}` | `LoadProfile` (`priority` ignored) | `LoadProfile` |
| `DELETE /api/load-profiles/{id}` | – | 204 (switches the controller off first, see `07`). 409 `in_use` with message `load profile is used by scenarios` and `fields.references = "scenario:<name>, scenario:<name>"` (from `ScenariosUsingProfile`, in that order) when any scenario of the plant has a profile load for it. Nothing is switched off or deleted then. |
| `PUT /api/power-plants/{id}/load-profiles/order` | `{"ids":[...]}`, highest priority first, must contain exactly all profile IDs | `[LoadProfile]` |
| `POST /api/load-profiles/{id}/resume` | – | 204 |
| `POST /api/load-profiles/validate-power-expression` | `{"power_expression", "config": object (optional, default {}), "power_plant_id": optional}` | `{"ok":bool,"error":string,"preview":[{"label":"Cold (−5 °C)","power_w":3000}, …]}`. Runs `profile.CheckPower(power_expression, config, PreviewSamples(soc))`, so a missing `cfg.*` key is reported as an error. `preview` is present only when `ok`; see `06-forecast.md` § Power expressions. |
| `GET /api/builtin-profiles` | – | `[{name,title,description,kind,mandatory,config_schema}]` from `builtin.List()` |
| `GET /api/load-profile-templates` | – | `[{name,title,description,config_schema}]` |
| `POST /api/load-profile-templates/{name}/instantiate` | `{"config":{...}}` | `LoadProfile` draft (not saved) |

**Creating a built-in profile.** Use the normal create endpoint with `builtin` and
`config` set:

```json
{ "name": "Base load", "enabled": true, "builtin": "constant-base-load", "config": { "power_w": 300 } }
```

**Validation and storage** (`02-data.md`):
1. The built-in must exist.
2. `config` must validate against its schema; errors go under
   `fields["config/<pointer>"]`. The server sets the profile's `config_schema` to the
   built-in's.
3. Mandatory built-ins have their scheduling fields cleared.
4. At most one enabled `base_load` built-in per plant.
5. `PUT` must not change `builtin`. If it does, return 400 `fields.builtin = "cannot be changed"`.

**Reordering.** Assign priorities `n, n−1, …, 1` in one transaction. To avoid violating the
unique constraint along the way, first set all priorities to their negative values, then set
the final values.

After any profile change, call `runner.InvalidatePlant` and `runner.Trigger`.

### Scenarios

Handlers live in `internal/api/scenario_handlers.go`. See `02-data.md` § Scenario and
`06-forecast.md` § Scenarios.

| Method & path | Body | Response |
|---|---|---|
| `GET /api/power-plants/{id}/scenarios` | – | `[Scenario]` (`ListScenarios` order). 404 `not_found` for an unknown plant. |
| `POST /api/power-plants/{id}/scenarios` | `Scenario` | 201 `Scenario` |
| `GET /api/scenarios/{id}` | – | `Scenario` |
| `PUT /api/scenarios/{id}` | `Scenario` | `Scenario`. 409 `conflict` with message `deactivate the scenario before editing it` when it's active. |
| `DELETE /api/scenarios/{id}` | – | 204. If it was active, call `runner.Trigger(plantID)` afterwards. |
| `POST /api/scenarios/{id}/simulate` | `{"start_day": "YYYY-MM-DD"}` (optional) | `ScenarioSimulation` |
| `POST /api/scenarios/{id}/activate` | `{"start_day": "YYYY-MM-DD"}` (optional) | `Scenario` with `activation` set |
| `POST /api/scenarios/{id}/deactivate` | none (ignored) | `Scenario` with `activation: null`. Idempotent: an inactive scenario returns 200 unchanged. |

Unknown scenario IDs return 404 `not_found` (`scenario not found`).

**Create and update:**
1. Decode the body. Server-managed fields (`id`, `power_plant_id`, `activation`,
   `finished_at`, `created_at`, `updated_at`) are ignored. A `null` `loads` becomes `[]`.
2. Trim `name` and each load `name`, then run `Validate()`.
3. Run the store checks from `02-data.md` (unique name, profile exists in this plant, is
   regular). Return all errors together as 400 `validation_failed` with message
   `invalid scenario`.
4. Save with `CreateScenario` or `UpdateScenario`. Return the stored scenario. Inactive
   scenarios don't affect the forecast, so don't trigger it.

**`start_day`.** It's optional for simulate and activate. Both endpoints accept an empty
request body, which counts as `{}`; decode a non-empty body with the usual rules. When it's empty or missing, use
the plant's current local day (`time.Now().In(plant.Location()).Format("2006-01-02")`).
Otherwise it must parse as `2006-01-02` and lie between today and today + 13 days (local),
inclusive. If not, return 400 `validation_failed` with message `invalid start day` and
`fields.start_day = "must be a date from today to 13 days ahead"`.

**Profile conflicts.** Before simulating or activating scenario `S`: for each `profile` load
of `S`, look for another **active** scenario of the plant (not `S`) with a `profile` load for
the same profile. If one exists, return 409 `conflict` with message
`load profile "<profile name>" is already used by active scenario "<other scenario name>"`.

**Simulate**, in this order:
1. Scenario not found → 404. It's active → 409 `conflict` with message
   `scenario is active; its loads are already in the forecast`.
2. Validate `start_day`.
3. Profile conflicts → 409.
4. `runner.Simulate(ctx, plantID, scenario, startDay)`. `forecast.ErrNoData` → 404 `no_data`
   (`no snapshot is available yet`). Any other error → 500.

**Activate**, in this order:
1. Scenario not found → 404. Already active → 409 `conflict` with message
   `scenario is already active`.
2. Validate `start_day`.
3. Profile conflicts → 409.
4. `SetScenarioActivation(id, &{StartDay, ActivatedAt: now}, nil)`. This clears
   `finished_at`.
5. `runner.Trigger(plantID)`, then return the stored scenario.

**Deactivate:** if active, `SetScenarioActivation(id, nil, nil)` (`finished_at` is always
null while a scenario is active), then `runner.Trigger(plantID)`. Return the stored
scenario.

**Forecast JSON.** `Forecast.scenarios` is always an array. `store.GetForecast` turns a
missing or `null` value from an older stored forecast into `[]`.

### Alerts

| Method & path | Response |
|---|---|
| `GET /api/alerts?state=active\|resolved\|all&limit=100` | `[Alert]`, newest `last_seen_at` first |
| `GET /api/alerts/{id}` | `Alert` + `deliveries: [{plugin_instance_id, instance_name, state, status, attempts, last_error, sent_at}]` |

## SPA serving (`internal/api/spa.go`)

The handler is mounted at `/` for every path that doesn't start with `/api/`.

1. Clean the path. If the file exists in the dist FS, serve it with `http.FileServerFS`.
   - Files under `/assets/` get `Cache-Control: public, max-age=31536000, immutable`.
   - Everything else gets `Cache-Control: no-cache`.
2. Otherwise, serve `index.html` (client-side routing) with `no-cache`.
3. If `index.html` is missing, serve the plain-text "UI not built" message (`01-runtime.md`).

In `--dev` mode, use `os.DirFS("web/dist")` instead of the embed.
