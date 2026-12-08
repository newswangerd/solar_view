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
