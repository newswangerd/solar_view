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
- Scenarios (`TestScenarioRoundTrip`, `TestScenarioActivation`):
  - `CreateScenario` with two loads, one fixed load with `power_w: 800, energy_wh: null` and
    one profile load with `power_w: null, energy_wh: 50000`, then `GetScenario` returns
    equal values. The nil pointers stay nil, `activation` is nil and `finished_at` is nil.
  - `UpdateScenario` changes the name and replaces the loads with one load. `GetScenario`
    shows the change, and `created_at` is unchanged.
  - `ListScenarios` returns `"b"`, `"A"`, `"c"` (created in that order) as `A, b, c`.
  - `SetScenarioActivation(id, &{StartDay: "2026-12-09", ActivatedAt: t}, nil)` → `GetScenario`
    has that activation, and `ActiveScenarios` returns only this scenario of the plant's two.
  - `SetScenarioActivation(id, nil, &t2)` → `activation` is nil, `finished_at` = `t2`, and
    `ActiveScenarios` is empty. A later `SetScenarioActivation(id, &a, nil)` clears
    `finished_at` again.
  - `ScenariosUsingProfile(plant, "p1")` returns only the scenarios with a profile load for
    `p1`.
  - `DeleteScenario` removes it, and a second call returns `ErrNotFound`.
  - `DeletePlant` cascades to the plant's scenarios (add to `TestDeletePlantCascades`).
  - `GetForecast` on a stored forecast without a `scenarios` key returns `Scenarios` = `[]`
    (non-nil).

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

## model: scenarios (`internal/model/model_test.go`, `TestScenarioValidate`)

A valid base scenario: name `"Hot tub night"` with the two fixed loads from `02-data.md`
(day 0 17:00–23:00 at 800 W, day 1 09:00–10:30 at 3000 W) → no errors. Also valid: a profile
load `{kind:"profile", name:"EV", day:0, start:"14:00", end:"", energy_wh:50000,
profile_id:"p1"}`, and a fixed load `00:00`–`24:00` with `energy_wh: 24000`.

Each row below changes the base scenario and expects **exactly** these keys. An "added" profile
load is the valid profile load above with only the stated change.

| Change | Expected keys |
|---|---|
| `name = "  "` | `name` |
| `loads = []` | `loads` |
| `loads[0].kind = "x"` | `loads[0].kind` |
| `loads[0].day = 14` | `loads[0].day` |
| `loads[0].start = "24:00"` | `loads[0].start` |
| `loads[0].end = "17:00"` | `loads[0].end` |
| `loads[0].energy_wh = 1000` (with `power_w` still set) | `loads[0].power_w` |
| `loads[0].power_w = null` (neither set) | `loads[0].power_w` |
| `loads[0].power_w = 0` | `loads[0].power_w` |
| `loads[0].profile_id = "p1"` | `loads[0].profile_id` |
| add a profile load without `profile_id` | `loads[2].profile_id` |
| add a profile load without `energy_wh` | `loads[2].energy_wh` |
| add a profile load with `end = "10:00"` and `power_w = 5` | `loads[2].end`, `loads[2].power_w` |
| add two profile loads for `p1` | `loads[3].profile_id` |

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

### Scenarios (`internal/forecast/scenario_test.go`)

**`ResolveScenario`**, plant zone `America/Denver` (UTC−7 in December, UTC−6/−7 around
2026-11-01). Each load is resolved on its own:

| Start day | Load | Expected |
|---|---|---|
| `2026-12-09` | fixed, day 0, 17:00–23:00, `power_w` 800 | Start `2026-12-10T00:00:00Z`, End `2026-12-10T06:00:00Z`, PowerW 800 |
| `2026-12-09` | fixed, day 1, 09:00–10:30, `power_w` 3000 | Start `2026-12-10T16:00:00Z`, End `2026-12-10T17:30:00Z` |
| `2026-12-09` | fixed, day 0, 22:00–02:00, `energy_wh` 4000 | Start `2026-12-10T05:00:00Z`, End `2026-12-10T09:00:00Z`, PowerW 1000 |
| `2026-12-09` | fixed, day 0, 00:00–24:00, `energy_wh` 24000 | Start `2026-12-09T07:00:00Z`, End `2026-12-10T07:00:00Z`, PowerW 1000 |
| `2026-11-01` | fixed, day 0, 00:00–24:00, `energy_wh` 25000 | End − Start = 25 h, PowerW 1000 |
| `2026-12-09` | profile, day 0, 14:00, `energy_wh` 50000, `profile_id` `p1` | Start `2026-12-09T21:00:00Z`, TargetWh 50000, ProfileID `p1`, LoadIndex 0 |
| `2026-13-01` | any | error |

**Engine with scenario loads.** Use the engine test setup above (`testPlant()`, UTC,
t0 = `2026-06-21T00:00:00Z`, 60-minute steps, 24 h, PV 0 unless stated, base 0, soc 80).
Fixed loads have `ScenarioID "s1"` and `LoadIndex` = their position.

| Scenario | Setup | Assert |
|---|---|---|
| Fixed block | fixed `[t0+2h, t0+4h)`, 1000 W | `ScenarioLoadW` is 1000 at steps 2 and 3 and 0 elsewhere. `ProfileLoadW` is 0 and `LoadPowerW` is 1000 at steps 2–3. Step 3 `StateOfChargeEndPct` = 60. `Scenarios[0]`: `EnergyWh` 2000, `DeliveredWh` 2000, `Completed` true, `EndTime` = t0+4h |
| Partial overlap | fixed `[t0+30m, t0+90m)`, 2000 W | `ScenarioLoadW` is 1000 at steps 0 and 1 |
| Fixed takes power first | max output 3000; fixed `[t0, t0+1h)` 2500 W; enabled flexible profile A `"1000"` | step 0: A `blocked`, one `profile_blocked` event. Step 1: A `running` |
| Fixed never blocked | max discharge 1000; fixed `[t0, t0+1h)` 3000 W | step 0 `UnmetW` = 2000 |
| Profile run | **disabled** flexible profile EV `"2000"`; profile load Start t0, TargetWh 5000 | `PowerW` 2000, 2000, 1000 at steps 0–2 (reason `running`). Step 3 reason `scenario_inactive`, not running. `Scenarios[0]`: `DeliveredWh` 5000, `Completed` true, `EndTime` t0+3h |
| Run ignores daily max | **enabled** profile `"1000"` with `max_energy` 2000 Wh/day; run Start t0, TargetWh 5000 | running with 1000 W at steps 0–4, `EndTime` t0+5h. Step 5 reason `energy_limit` |
| Run not started | disabled profile `"2000"`; run Start t0+3h, TargetWh 5000 | steps 0–2 `scenario_inactive`; step 3 `running` |
| Delivered before t0 | disabled profile `"2000"`; run Start t0−2h, TargetWh 5000, DeliveredWh 4000 | step 0 `PowerW` 1000; `Scenarios[0]`: `DeliveredWh` 5000, `EndTime` t0+1h |
| Not finished | disabled profile `"1000"`; run Start t0, TargetWh 100000 | running at all 24 steps; `Completed` false, `EndTime` nil, `DeliveredWh` 24000 |
| Run follows hours | horizon 48 h with 48 h of weather; disabled profile `"2000"` with hours 10:00–12:00; run Start t0, TargetWh 5000 | step 0 reason `outside_hours`; steps 10 and 11 `PowerW` 2000; step 34 `PowerW` 1000; step 35 `scenario_inactive`; `EndTime` = `2026-06-22T11:00:00Z` |
| No scenarios | any existing test | `Scenarios` is non-nil and empty |

**`Compare`.** Build both forecasts by hand: t0 = `2026-06-21T00:00:00Z`, three 1-hour
steps, `StartSOCPct` 90.

- Baseline: `StateOfChargeEndPct` 80, 70, 60. Profile A runs at 2000 W in steps 0 and 1, and
  profile B at 500 W in step 0. Events: `curtailment` at t0 (local day `2026-06-21`).
- Scenario: `StateOfChargeEndPct` 70, 50, 10, and `UnmetW` 0, 0, 500. Profile A runs at
  1000 W in step 0 only, and B at 500 W in step 0. Events: the same `curtailment`, plus
  `battery_empty` at t0+2h.

Expected:
- Baseline: `MinSOCPct` 60, `MinSOCTime` t0+3h, `EndSOCPct` 60, `BatteryEmptyAt` nil,
  `UnmetWh` 0.
- Scenario: `MinSOCPct` 10, `MinSOCTime` t0+3h, `EndSOCPct` 10, `BatteryEmptyAt` t0+2h,
  `UnmetWh` 500.
- `NewEvents` = only the `battery_empty` event.
- `ProfileEnergy` = `[{A, 4000, 1000}]` (B is unchanged, so it's left out).
- `Compare` of two forecasts with no steps: `MinSOCPct = EndSOCPct = StartSOCPct`,
  `MinSOCTime` nil, and `NewEvents` and `ProfileEnergy` are non-nil and empty.

### Runner with scenarios (`internal/forecast/runner_scenario_test.go`)

Use a real store in a temp dir. Set up a UTC plant (1000 W array, capacity 10000 Wh, reserve
10, PV from weather with GHI 0), a plant snapshot at `now − 1 min` with SOC 80, and 48 hourly
forecast weather rows from `t0 − 1h`. Fix `runner.Now` to `2026-06-21T12:30:00Z`, so t0 =
12:00. Profile EV is regular, **disabled**, flexible, with power `"2000"` and no hours.
Alerts and Controller are nil.

| Test | Setup | Assert |
|---|---|---|
| Progress carries over | Scenario active with start day `2026-06-21` and one profile load: day 0, start `10:00`, EV, 5000 Wh. Engine log row at `10:00` running with `power_w` 2000. | `RunNow` → step 0 EV `PowerW` 1000. `Scenarios[0]`: `DeliveredWh` 5000, `Completed` true. The scenario is still active afterwards. |
| Finished run deactivates | Same, but the profile load starts at `09:00` and the log row is at `09:00` (6000 Wh delivered by t0) | `RunNow` → `Scenarios` is empty and step 0 has no EV decision. `GetScenario` has `activation` nil and `finished_at` = now. The latest EV engine log row is `running = false`. |
| Fixed block in the past finishes | Active scenario with one fixed load, day 0, 08:00–09:00, 1000 W | Deactivated after `RunNow`, with `finished_at` set |
| Simulate writes nothing | Inactive scenario with a fixed load, day 0, 13:00–15:00, 2000 W; start day `2026-06-21` | `Simulate` → `Baseline.Steps[1].ScenarioLoadW` = 0, `Scenario.Steps[1].ScenarioLoadW` = 2000, `Comparison.Scenario.MinSOCPct` < `Comparison.Baseline.MinSOCPct`. Afterwards `GetForecast` returns `ErrNotFound` (nothing saved), and the profile state log is still empty. |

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

- **Scenarios** (`internal/api/scenario_test.go`). Create a plant (UTC) with one regular,
  disabled profile `EV` (`"2000"`) and a built-in `constant-base-load` profile.
  - `POST …/scenarios` with the hot tub loads → 201. `GET …/scenarios` has 1 entry with
    `activation: null`.
  - A second create with the same name in another case (`"HOT TUB NIGHT"`) → 400 with
    `fields.name`.
  - A fixed load with both `power_w` and `energy_wh` → 400 with `fields["loads[0].power_w"]`.
  - A profile load with an unknown `profile_id` → 400 with
    `fields["loads[0].profile_id"] = "does not exist"`. With the built-in profile's ID →
    `"must be a regular load profile"`.
  - Scenario `EV full` with a profile load for `EV`: `DELETE /api/load-profiles/<EV>` →
    409 `in_use` with `fields.references = "scenario:EV full"`, and the profile still
    exists.
  - `simulate` before any snapshot → 404 `no_data`. After inserting a snapshot and 48 h of
    weather → 200, where `scenario.scenarios` has one entry per load, `baseline.scenarios`
    is `[]`, and `comparison.new_events` is an array.
  - `simulate` with `start_day` yesterday or `"2026-02-30"` → 400 with `fields.start_day`.
  - `activate` with no body → 200 with `activation.start_day` = today (UTC). `activate`
    again → 409 `conflict`. `PUT` → 409 `conflict`. `simulate` → 409 `conflict`.
  - A second scenario with a profile load for `EV`: `activate` → 409 `conflict` with a
    message containing `"EV"` and `"EV full"`.
  - `deactivate` → 200 with `activation: null`. `deactivate` again → 200.
  - `DELETE /api/scenarios/<id>` → 204, then `GET` → 404.
