# 10 Testing

Run `go test ./...` before marking any milestone complete. Use table-driven tests and the
standard `testing` package only. Name test files `*_test.go` next to the code. Tests that need
a database use `store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))`.

## solar (M6)

| Test | Input | Expected |
|---|---|---|
| Equinox noon at the equator | 2026-03-20 12:07 UTC (around solar noon at lon 0), lat 0, lon 0 | zenith < 1.0° |
| Summer solstice, Denver | Find the minimum zenith over 2026-06-21 (scan 1-minute steps, 17:00–21:00 UTC), lat 39.74, lon −105.18 | min zenith = 39.74 − 23.44 = 16.30 ± 0.3° |
| Winter solstice, Denver | Same scan on 2026-12-21 | min zenith = 39.74 + 23.44 = 63.18 ± 0.3° |
| Morning azimuth | Denver, 2026-06-21 14:00 UTC (08:00 MDT) | azimuth between 60° and 100° (east-ish) |
| Afternoon azimuth | Denver, 2026-06-21 23:00 UTC (17:00 MDT) | azimuth between 260° and 300° |
| Night | Denver, 2026-06-21 08:00 UTC | zenith > 90° |
| Erbs clear sky | ghi=800, zenith=30°, e0=1367 | dhi/ghi between 0.20 and 0.35 (kt ≈ 0.676 → kd ≈ 0.286); `dni·cosZ + dhi ≈ ghi` (±1 W) |
| Erbs overcast | ghi=100, zenith=60°, e0=1367 | dhi/ghi ≥ 0.9 |
| Erbs sun down | ghi=5, zenith=95° | dni = 0, dhi = 5 |
| POA flat panel | tilt 0, any azimuth, albedo 0.2 | POA total = ghi (±1 W) when `dni·cosZ + dhi = ghi` |
| POA facing sun | tilt = zenith, arrayAzN = sunAz | beam = dni (±0.5%) |
| POA facing away | tilt 90, arrayAzN = sunAz + 180 | beam = 0 |
| Shaded | `shaded = true` | beam = 0 |
| Horizon interpolation | points (−90°, 10°), (0°, 20°) (array convention) → N-based 90°, 180°; sunAzN 135° | 15° |
| Horizon wrap | points at az 170° (elev 10) and −170° (elev 30) → N-based 350°, 10°; sunAzN 0° | 20° |
| Cell temp | poa 1000, tAir 25, wind 1 | 25 + 1000/31.84 = 56.41 ± 0.01 |
| Array power | 1000 W, poa provided 1000, tAir chosen so tCell = 25, losses 14%, calibration 1 | 860 W ± 0.5 |
| Clipping | same with limit 500 | 500 W, `Clipped = true` |
| Snow | covered | 0 W |
| Snow melt | covered, snow_depth 10, snowfall 0, temp 5 °C, tilt 30, poa 0, 1-hour steps | uncovered after exactly 5 steps |
| Snow new | snow_depth 5, snowfall 1 cm in a 1-hour period, step 1 h | Covered becomes true |
| Snow depth 0 | any | Covered false |

## store (M1, then each milestone)

- `Open` twice on the same file works, and every record type has a table (exists in the
  boilerplate).
- Deleting a plant cascades to its profiles (exists in the boilerplate). Add the same check
  for snapshots, weather, forecasts and alerts' deliveries as you implement them.
- Every store method gets a round-trip test: write a model value, read it back, compare.
  Include zero-value updates (e.g. `enabled` true → false) to catch GORM's
  `Updates(struct)` skipping zero values.
- OAuth tokens:
  - `SaveOAuthToken` then `GetOAuthToken` round-trips every field, including
    `ExpiresAt` both set and nil.
  - A second save for the same instance overwrites it: there's one row, with the new values.
  - `ExpiresAt` set → nil persists as nil.
  - `DeleteOAuthToken` removes the row, and calling it again returns nil.
  - `DeletePluginInstance` cascades to the token row.
- Scenario profiles (`TestProfileScenarioRoundTrip`):
  - `CreateProfile` with `scenario = {start_at: 2026-12-09T17:00:00Z, end_at: nil,
    energy_wh: 5000}` → `GetProfile` returns an equal `Scenario`, with `EndAt` still nil.
  - `UpdateProfile` with `scenario = nil` → `GetProfile` returns `Scenario == nil`.
  - `GetForecast` on a stored forecast saved with `Scenarios: nil` returns a non-nil, empty
    `Scenarios`.

## profile/builtin (exists in the boilerplate)

- `constant-base-load` returns its configured power, and rejects negative power.
- An unknown name returns an error.
- Every registered built-in has an object `config_schema`.
- When you add a built-in, add its own `PowerW` test.

## profile (M7)

- `InWindows`:
  - `10:00–16:00` at 09:59 → false, 10:00 → true, 15:59 → true, 16:00 → false.
  - `22:00–06:00` at 23:00 → true, 05:59 → true, 06:00 → false, 12:00 → false.
  - Empty list → true.
  - `"00:00"–"24:00"` → always true.
- **Power expressions** (`expr_test.go`, exists in the boilerplate):
  - Constants: int and float.
  - `duty()`: within the step, longer than the step, and with a 15-minute step.
  - The heater example at 20 °C / 10 °C / 0 °C → 0 / 1000 / 3000 W in a 60-minute step.
  - Negative results clamp to 0.
  - Expressions that read `cfg.*` values and `data.*` fields (e.g. `data.surplus_power`).
  - Compile errors for empty, unknown variables (including bare `surplus_power` without
    `data.`), booleans and strings.
  - `CheckPower` errors for a missing `cfg` key and a non-numeric `cfg` value.
- **Templates:**
  - Every template's expression runs via `CheckPower` with its schema defaults as `cfg`
    (exists in the boilerplate).
  - The space heater gives 2000 / 667 / 0 W at −5 / 10 / 25 °C with defaults (exists).
  - Once `Instantiate` exists: each template instantiates with its defaults and passes
    `LoadProfile.Validate()`; the draft's `power_expression` is byte-for-byte identical to
    the template's; `config` holds the filled values and `config_schema` the template's.

## model: scenario profiles (`internal/model/model_test.go`, `TestLoadProfileScenarioValidate`)

Base: a valid profile `{name: "Hot tub"}` with
`scenario = {start_at: 2026-12-09T17:00:00Z, end_at: 2026-12-10T10:30:00Z, energy_wh: nil}`
→ no errors. Also valid: `end_at: nil, energy_wh: 50000`, and `scenario: nil`.

| Change | Expected keys (exactly) |
|---|---|
| `start_at` = zero time | `scenario.start_at` |
| `end_at = nil`, `energy_wh = nil` | `scenario` |
| `end_at = start_at` | `scenario.end_at` |
| `end_at = start_at − 1h` | `scenario.end_at` |
| `energy_wh = 0` | `scenario.energy_wh` |
| `energy_wh = 10000001` | `scenario.energy_wh` |

## forecast engine (M7)

Build scenarios with synthetic weather, so the engine doesn't depend on solar math details.
Use `poa_irradiance` per array to control PV exactly: 1 array, 1000 W, losses 0, temperature
chosen so `tCell = 25`, so PV W = POA. Use `step_minutes = 60` and `horizon_hours = 24`.
"A 2000 W profile" means `power_expression: "2000"`.

| Scenario | Setup | Assert |
|---|---|---|
| Charge | PV 2000 all day, base 500, idle 0, soc 50, capacity 10000, eff 100, max charge 5000 | step 0 `StateOfChargeEndPct` = 65; soc reaches 100 and then `CurtailedW` = 1500 |
| Charge efficiency | as above, eff 90 | step 0 soc end = 50 + 1500×0.9/10000×100 = 63.5 |
| Discharge to empty | PV 0, base 1000, soc 30, reserve 10, capacity 10000 | soc decreases 10 %/step, reaches 10 at step 1, `battery_empty` event at step 1 start, exactly **one** `battery_empty` event, later steps have `UnmetW` = 1000 |
| Max discharge | PV 0, base 4000, max discharge 3000 | step 0 `UnmetW` = 1000 |
| Priority wins | PV 3000, base 0, max output 3000, profiles A (prio 2, 2000 W), B (prio 1, 2000 W), max discharge 0 | A running, B `blocked`, one `profile_blocked` event for B |
| Non-flexible kept | step 0: B (non-flexible, prio 1) running initially, A (flexible, prio 2) wants power that doesn't fit | B `kept_running`, A `blocked` |
| Flexible pre-empted | same, but B flexible | A running, B `blocked` |
| Min SOC | profile min 60, soc 50 | `below_min_soc`, one `soc_below_minimum` event per local day |
| Energy limit | 1000 W profile, max 2000 Wh/day, always eligible | runs 2 steps, then `energy_limit`; resets after local midnight |
| Energy clip | 1000 W profile, max 1500 Wh/day | step 0 `PowerW` 1000, step 1 `PowerW` 500, step 2 `energy_limit` |
| Hours window | 10:00–12:00 local, plant TZ America/Denver | runs only at local 10:00 and 11:00 |
| Weather-driven power | heater expression and `cfg` from `06-forecast.md`; weather temperature 20 °C for steps 0–1, 10 °C for 2–3, 0 °C after | `no_demand` (PowerW 0) for steps 0–1, `running` with PowerW 1000 for 2–3, 3000 after; `ProfileLoadW` matches |
| No demand beats SOC | profile `"0"`, min SOC 60, soc 50 | reason `no_demand`; **no** `soc_below_minimum` event |
| Surplus-following | EV expression `data.surplus_power > 1000 ? min(data.surplus_power, cfg.charger_power_w) : 0` with `cfg.charger_power_w = 3500`, PV 2500, base 500 | `PowerW` 2000 |
| Non-flexible finishes | non-flexible running, expression returns 0 | reason `no_demand`, not running next step |
| Expression error | `cfg.missing_key` with an empty config, or another expression that fails at runtime | reason `expression_error`, PowerW 0, the run continues |
| Weather missing | weather only for the first 5 hours | 5 steps, `TruncatedReason = "weather_missing"` |
| DST | America/Denver, t0 = 2026-11-01 06:00 UTC, 24 h | local hours in the steps go 00, 01, 01, 02, … (repeated hour), and windows are evaluated in local time |
| Curtailment event | PV 5000, base 0, soc 100 | one `curtailment` event per local day |
| Built-in base load | `BaseLoad` = 500 every hour, plus an enabled `constant-base-load` with `power_w` 200 | every step `BaseLoadW` = 200 (learned value ignored); the profile's decision is `Running`, `PowerW` 200, reason `mandatory`; `ProfileLoadW` excludes it |
| Mandatory load never blocked | a test-only mandatory `load` built-in of 4000 W registered in the test, max output 3000 | reason `mandatory`; `UnmetW` > 0; no `profile_blocked` event for it |

### Scenario profiles (`internal/forecast/scenario_test.go`)

Same setup as the table above: `testPlant()` (UTC), t0 = `2026-06-21T00:00:00Z`, 60-minute
steps, 24 h unless stated, PV 0, base 0, soc 80, every profile enabled and flexible.
"Scenario `X` W" means a profile with `power_expression "X"` and the given `scenario`.
`ScenarioDeliveredWh` is empty unless stated. Write `TestScenarioProfiles` as a table with
these rows:

| Case | Setup | Assert |
|---|---|---|
| Energy target | scenario 2000 W, start t0, `energy_wh` 5000 | `PowerW` 2000, 2000, 1000 at steps 0–2. Step 3 reason `scenario_finished`, not running. `Scenarios[0]`: `DeliveredWh` 5000, `Finished` true, `FinishedAt` t0+3h |
| Window | scenario 2000 W, start t0+3h, end t0+5h | steps 0–2 `scenario_not_started`; steps 3–4 `running` 2000; step 5 `scenario_finished`. `DeliveredWh` 4000, `FinishedAt` t0+5h |
| Partial steps | scenario 3000 W, start t0+20m, end t0+2h20m | `PowerW` 2000, 3000, 1000 at steps 0–2; step 3 `scenario_finished`. `DeliveredWh` 6000, `FinishedAt` t0+2h20m |
| Daily limit still applies | horizon 72 h with 72 h of weather; scenario 1000 W with `max_energy` 2000 Wh/day, start t0, `energy_wh` 5000 | running at steps 0, 1, 24, 25 (1000 W) and 48 (1000 W); steps 2–23 `energy_limit`; step 49 `scenario_finished`. `FinishedAt` t0+49h |
| Progress before t0 | scenario 2000 W, start t0−2h, `energy_wh` 5000, `ScenarioDeliveredWh` 4000 | step 0 `PowerW` 1000. `DeliveredWh` 5000, `FinishedAt` t0+1h |
| Already finished | as above, but `ScenarioDeliveredWh` 5000 | step 0 `scenario_finished`. `Finished` true, `FinishedAt` nil |
| Not within forecast | scenario 1000 W, start t0, `energy_wh` 100000 | running at all 24 steps. `Finished` false, `FinishedAt` nil, `DeliveredWh` 24000 |
| Hot tub | horizon 48 h with 48 h of weather; non-flexible; hours 17:00–23:00 and 09:00–10:30; expression `data.hour >= 17 ? 800 : 3000`; start `2026-06-21T17:00:00Z`, end `2026-06-22T10:30:00Z` | steps 9–10 `scenario_not_started`; steps 17–22 `PowerW` 800; steps 23–32 `outside_hours`; step 33 `PowerW` 3000; step 34 `PowerW` 1500; step 35 `scenario_finished`. `DeliveredWh` 9300, `FinishedAt` `2026-06-22T10:30:00Z` |
| Normal rules apply | max output 3000; scenario 2500 W (priority 1), start t0, `energy_wh` 5000; regular profile A `"1000"` (priority 2) | step 0: A `running`, the scenario `blocked`, with one `profile_blocked` event for the scenario |
| No scenarios | any profile without `scenario` | `Scenarios` is non-nil and empty |

### Runner with scenario profiles (`internal/forecast/runner_scenario_test.go`)

Use a real store in a temp dir:
- A UTC plant with `default_base_load_w` 0 and capacity 10000 Wh.
- A plant snapshot at `now − 1 min` with SOC 80.
- 48 hourly forecast weather rows with GHI 0, from `t0 − 1h`.
- `runner.Now` fixed to `2026-06-21T12:30:00Z`, so t0 = 12:00. Alerts and Controller are
  nil.
- Profile EV: enabled, flexible, `"2000"`, `scenario.energy_wh` 5000.

| Test | Setup | Assert |
|---|---|---|
| Progress carries over | `start_at` 10:00; engine log row at 10:00, running, `power_w` 2000 | `RunNow` → step 0 EV `PowerW` 1000; `Scenarios[0]`: `DeliveredWh` 5000, `FinishedAt` 13:00 |
| Finished before t0 | `start_at` 09:00; engine log row at 09:00, running, `power_w` 2000 (6000 Wh by t0) | `RunNow` → step 0 EV reason `scenario_finished`; `Finished` true, `FinishedAt` nil; the latest EV engine log row is `running = false` |

## baseload and calibration (M10)

- **Base load:**
  - 14 days of hourly rows with load 500 and no profiles → all hours `learned` at 500.
  - Only 2 days of data → `default`.
  - A controlled profile with 1000 W logged running for half an hour → that hour's base =
    load − 500.
- **Calibration:**
  - Synthetic hours where actual = 0.8 × predicted → factor 0.8.
  - Curtailed hours are excluded.
  - Fewer than 20 hours → factor unchanged.
  - Actual = 3 × predicted → clamped to 1.5.

## plugins (M3)

- **Loading:** load a plugin from a temp dir; the manifest is parsed. Name mismatch → load
  error. Missing `fetch` for the inverter type → load error.
- **Timeout:** a plugin with `while(true){}` and a 100 ms timeout returns a timeout error
  within 1 s.
- **`http.fetch`** against `httptest.Server`:
  - GET with headers.
  - POST with an object body → JSON content type.
  - Response over 10 MiB → throws.
- **`secrets.get`** returns the decrypted value, and the `config` passed to the plugin has no
  secret key.
- **Bundled install:**
  - Fresh install copies files.
  - A newer bundled version moves the old copy to backup.
  - An equal or older bundled version leaves the installed copy untouched.
- **Watcher:**
  - Writing a new plugin dir → loaded within 2 s.
  - Deleting it → removed within 2 s.
  - Writing a syntax error into a loaded plugin keeps the old version and sets
    `LastReloadErr`.
- **Bundled plugin tests:**
  - `open-meteo` mapping, using a recorded JSON fixture served by `httptest`.
  - `webhook-alert` sends the expected body.
  - `http-switch` calls `on_url`/`off_url`.

### OAuth (`internal/plugin/oauth_manifest_test.go`, `oauth_test.go`)

The base manifest for these tests is an inverter plugin with this `config_schema`:
`{type:"object", properties:{client_id:{type:"string"}, client_secret:{type:"string","x-secret":true}, port:{type:"integer"}}}`.
The base `oauth` block is `{authorize_url:"https://auth.test/authorize", token_url:<server>/token, client_id:"cid"}`.
Use a fake clock (`o.Now`) fixed at `2026-12-09T12:00:00Z` and an `httptest.Server` as the
token endpoint. The server records each request's form and headers.

**`ValidateOAuth`** (table-driven; base block with `ApplyDefaults()` applied, one change per row):

| Change | Expected error |
|---|---|
| none | `nil` |
| `client_id_field:"client_id"` added (both set) | `oauth must set exactly one of client_id and client_id_field` |
| `client_id:""` (neither set) | same |
| `client_id:""`, `client_id_field:"port"` | `oauth.client_id_field "port" must be a top-level string property of config_schema` |
| `client_secret_field:"client_id"` | `oauth.client_secret_field "client_id" must be a top-level x-secret string property of config_schema` |
| `client_secret:"x"`, `client_secret_field:"client_secret"` | `oauth must not set both client_secret and client_secret_field` |
| `authorize_url:"ftp://auth.test/a"` | `oauth.authorize_url must be an absolute http or https URL` |
| `token_url:"/token"` | `oauth.token_url must be an absolute http or https URL` |
| `redirect_uri:"not a url"` | `oauth.redirect_uri must be an absolute http or https URL` |
| `scopes:["read write"]` | `oauth.scopes[0] "read write" is not a valid scope` |
| `scope_separator:";"` | `oauth.scope_separator must be " " or ","` |
| `client_auth:"header"` | `oauth.client_auth must be "body" or "basic"` |
| `authorize_params:{state:"x"}` | `oauth.authorize_params must not set "state"` |

**Loading:**
- A plugin whose block has both `client_id` and `client_id_field` gets a load error
  (`LoadedPlugin.Err`) containing `exactly one of client_id`.
- A valid minimal block loads with `ScopeSeparator == " "`, `ClientAuth == "body"` and
  `*PKCE == true`.

**`Begin`** (instance with an empty config, `baseURL = "http://sv.local:8080/"`):
- With `authorize_url:"https://auth.test/authorize?tenant=x"` and `scopes:["a","b"]`, the
  returned URL has host `auth.test` and these query values:
  - `tenant=x`, `response_type=code`, `client_id=cid`, `scope="a b"`
  - `redirect_uri=http://sv.local:8080/api/oauth/callback`
  - `state` 43 characters long
  - `code_challenge_method=S256`, and `code_challenge` equal to
    `base64.RawURLEncoding(sha256(pending[state].Verifier))`
- With `scope_separator:","`, the scope is `"a,b"`.
- With `pkce:false`, there's no `code_challenge` and no `code_challenge_method`.
- With no scopes, there's no `scope` parameter.
- With `redirect_uri:"https://example.com/cb"`, the URL's `redirect_uri` is
  `https://example.com/cb`.
- With `client_id:""`, `client_id_field:"client_id"` and an empty config, it returns
  `*OAuthConfigError` with `Field == "client_id"`.

**`Complete`.** The token server answers `{"access_token":"at1","refresh_token":"rt1","expires_in":3600,"token_type":"Bearer"}`
unless a row says otherwise.
- Body auth with `client_secret:"cs"`: the server sees the form `grant_type=authorization_code`,
  `code=abc`, `redirect_uri=http://sv.local:8080/api/oauth/callback`, `client_id=cid`,
  `client_secret=cs`, and `code_verifier` matching the challenge. `Complete` returns the
  instance ID. `GetOAuthToken` then has:
  - `ExpiresAt = 2026-12-09T13:00:00Z`
  - `ConnectedAt = RefreshedAt = 2026-12-09T12:00:00Z`
  - a `TokenEnc` that doesn't contain `at1` or `rt1`
- `client_auth:"basic"`: the header is `Authorization: Basic base64("cid:cs")` and the form
  has no `client_secret`.
- Using the same state twice: the second call returns `ErrOAuthStateInvalid`.
- Advancing the clock by 11 minutes after `Begin` gives `ErrOAuthStateInvalid`.
- With `wantInstanceID = "other"`: `ErrOAuthStateInvalid`. A following call with the right
  ID succeeds, because the entry was kept.
- The server answers 400 `{"error":"invalid_request","error_description":"bad code"}`:
  `errors.Is(err, ErrOAuthExchange)`, the message is exactly `oauth token request failed:
  token endpoint returned 400: invalid_request (bad code)`, and no token is stored.
- The server answers `Content-Type: application/x-www-form-urlencoded` with the body
  `access_token=at2&token_type=bearer`: the token is stored with `ExpiresAt == nil`.

**`AccessToken`** (token saved first through `Complete`):
- No token → `errors.Is(err, ErrOAuthNotConnected)`.
- Expires in 1 h → returns `at1` without any request to the server.
- Clock moved to 30 s before expiry → it refreshes. The server sees
  `grant_type=refresh_token`, `refresh_token=rt1` and answers
  `{"access_token":"at2","expires_in":3600}`. The call returns `at2`. The stored refresh
  token is still `rt1` (check by calling `force=true` and inspecting the form).
  `ConnectedAt` is unchanged and `RefreshedAt` equals the clock.
- `force=true` with a valid token → it refreshes.
- The refresh gets 400 `{"error":"invalid_grant"}` → `errors.Is(err, ErrOAuthNotConnected)`
  and `GetOAuthToken` reports no row.
- The refresh gets 500 → `errors.Is(err, ErrOAuthExchange)` and the row is still there.
- The token response had no `refresh_token` and the token is expired →
  `ErrOAuthNotConnected`, and the row is still there.

**Host API:**
- `Runtime.Call` with `AccessToken` stubbed to return `"tok"` (`force=false`) and
  `"tok-forced"` (`force=true`). JS `test` returns `[oauth.accessToken(), oauth.refresh()]`,
  so the result is `["tok","tok-forced"]`.
- The same call with `AccessToken == nil` gives an error containing `this plugin does not
  declare oauth in its manifest`.
- A plugin that calls `oauth.accessToken()` at the top level gets a load error containing
  `not available while loading`.
- `Host.Test` on a connected OAuth inverter plugin whose `test` returns
  `oauth.accessToken()` returns `"at1"`.

## alerts (M8)

Use a fake `Sender` interface in place of the plugin host.

- New `battery_empty` → one pending delivery → sent once.
- The same forecast again → no new delivery.
- A forecast without the event → resolved delivery sent.
- Re-activation within 1 hour → `skipped`.
- Lead time 48 h with the event 72 h out → no delivery. When the event comes within 48 h on
  a later forecast → delivered.
- Delivery failure → retried with backoff, `failed` after 3 attempts.
- `info` alerts aren't sent under the default rule.

## API (M2, M4)

Use `httptest.NewServer` with the full handler and a temp store.

- **Auth flow:** session → setup → login → access → logout → 401.
- **CSRF:** a POST without the header → 403.
- **Plant validation:** a body with 5 invalid fields → 400 with exactly those 5 keys in
  `fields`.
- **Secrets:** create an instance with a secret → GET returns `"__unchanged__"` → PUT with
  `"__unchanged__"` keeps the value (verify by decrypting from the store).
- **Profile order:** the endpoint rejects lists with missing or extra IDs. The resulting
  priorities match the order.
- **OAuth** (`internal/api/oauth_test.go`). Setup:
  - Write a test plugin `oauth-test` (type `inverter`) into `e.srv.Registry.Dir` and call
    `Registry.Load`. Its schema is `client_id` (string) and `client_secret` (string,
    `x-secret`). Its block is `client_id_field:"client_id"`,
    `client_secret_field:"client_secret"`, `authorize_url:"https://auth.test/authorize"`,
    and `token_url` = an `httptest` server that answers `{"access_token":"at1","refresh_token":"rt1","expires_in":3600}`
    when `code=good`, and 400 `{"error":"invalid_grant"}` otherwise.
  - Callback requests use a client with **no cookies** and `CheckRedirect` returning
    `http.ErrUseLastResponse`.
  - `GET /api/plugins` → `oauth: true` for `oauth-test` and `false` for `open-meteo`. The
    body doesn't contain `auth.test`.
  - Instance with `{client_id:"cid", client_secret:"cs"}`:
    1. `GET …/oauth` → `connected: false`, `redirect_uri = <server URL>/api/oauth/callback`,
       `manual_redirect: false`.
    2. `POST …/oauth/start` → an `authorize_url` with `client_id=cid`. Read `state` from it.
    3. `GET /api/oauth/callback?state=<state>&code=good` (no cookie) → 303 with `Location:
       /plugins/instances/<id>?oauth=connected`.
    4. `GET …/oauth` → `connected: true`, with `expires_at` set.
    5. `DELETE …/oauth` → 204, and the status is `connected: false` again. A second
       `DELETE` → 204.
  - Instance with an empty `client_id` → `start` returns 400 `validation_failed` with
    `fields.client_id = "is required to connect"`.
  - Callback with `state=unknown&code=good` → 303 whose `Location` starts with
    `/plugins/instances?oauth=error&message=`.
  - After `start`, callback with `state=<state>&error=access_denied` → 303 to
    `/plugins/instances/<id>?oauth=error&message=authorization+failed%3A+access_denied`.
    Repeating the callback with `state=<state>&code=good` → 303 to `/plugins/instances?oauth=error…`,
    because the state was consumed.
  - Callback with `code=bad` and a valid state → 303 to
    `/plugins/instances/<id>?oauth=error&message=…`. The message contains `invalid_grant`.
  - A second plugin `oauth-fixed` is the same plus `redirect_uri:"https://example.com/cb"`:
    - status → `manual_redirect: true`, `redirect_uri: "https://example.com/cb"`.
    - After `start`, `POST …/oauth/complete {"redirect_url":"https://example.com/cb?code=good&state=<state>"}`
      → 200 with `connected: true`.
    - `{"redirect_url":"https://example.com/cb?code=x"}` → 400 with `fields.redirect_url =
      "must contain the code and state parameters"`.
    - `{"redirect_url":"https://example.com/cb?error=access_denied&state=s"}` → 400 with
      `fields.redirect_url = "the provider returned an error: access_denied"`.
  - `GET …/oauth` for an `open-meteo` instance → 400 `bad_request`.
  - `GET …/oauth` for an unknown ID → 404.
  - Without a session: `POST …/oauth/start` → 401, and `GET /api/oauth/callback` → not 401.
- **Scenario profiles** (`internal/api/scenario_test.go`, `TestScenarioProfileAPI`). Create a
  plant, then:
  - `POST …/load-profiles` with a regular profile and
    `scenario: {start_at: "2026-12-09T17:00:00Z", end_at: "2026-12-10T10:30:00Z", energy_wh: null}`
    → 201. `GET /api/load-profiles/{id}` returns the same `scenario`.
  - `scenario: {start_at: "2026-12-09T17:00:00Z", end_at: null, energy_wh: null}` → 400
    with `fields.scenario`.
  - A `constant-base-load` built-in with a `scenario` → 400 with
    `fields.scenario = "built-in profiles can't be scenarios"`.
  - `PUT` the first profile with `scenario: null` → 200, and `GET` returns
    `scenario: null`.
