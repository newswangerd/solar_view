# 06 Forecast Engine, Load Profiles, Base Load

## Load profile rules (`internal/profile`)

### Hours windows (`hours.go`)

`InWindows(windows []model.TimeWindow, local time.Time) bool`:

1. If `windows` is empty, return true.
2. Otherwise compute `m = local.Hour()*60 + local.Minute()`. For each window:
   1. Parse `start` → `s` and `end` → `e`, both in minutes. `"24:00"` = 1440.
   2. If `s < e`, the window matches when `s <= m && m < e`.
   3. If `s > e` (crosses midnight), it matches when `m >= s || m < e`.
3. Return true if any window matches.

Daylight saving needs no special handling: `local` is already the wall-clock time.

### Power expressions (`expr.go`)

Every regular profile has a `power_expression`. It is the profile's **power model**: an
[expr](https://github.com/expr-lang/expr) expression evaluated at every forecast step. It
returns an estimate of the **average power in W** the load would draw over that step's time
window, assuming it's allowed to run. Average power over the window equals the energy used in
the window divided by its length.

**Expressions are never templated or rewritten.** The stored `power_expression` string is
compiled exactly as written. Values reach it through exactly two environment variables:

| Variable | Contents |
|---|---|
| `cfg` | The profile's own configuration: `LoadProfile.Config` (a JSON object, `map[string]any`). Keys are whatever the profile's `config_schema` defines, e.g. `cfg.heater_power_w`. |
| `data` | The data for the step being evaluated (`profile.Data`, table below), e.g. `data.weather.temperature`. |

There are no other top-level variables. A bare name such as `surplus_power` is a compile
error; it must be written `data.surplus_power`.

Some examples:

| Expression | Meaning |
|---|---|
| `3500` | Constant 3.5 kW whenever it runs |
| `cfg.power_w` | Constant, taken from the profile's config |
| `duty(2000, 30)` | 2 kW for 30 minutes of the window (1000 W average in a 60-minute step) |
| `data.weather.temperature >= cfg.off_above_c ? 0 : data.weather.temperature >= 10 ? duty(cfg.heater_power_w, 30) : duty(cfg.cold_power_w, 60)` | Heater: off when warm, 2 kW for half the window at 10–15 °C, 3 kW for the whole window when colder (with `cfg = {off_above_c: 15, heater_power_w: 2000, cold_power_w: 3000}`) |
| `data.surplus_power > 1000 ? min(data.surplus_power, cfg.charger_power_w) : 0` | EV charger that follows surplus solar, capped at the charger power |

**Results:**
- A result of `0` (or less) means **no demand** this step. The profile doesn't run, with
  reason `no_demand`.
- Negative results are clamped to 0.
- NaN or ±Inf is an error.

The scheduling rules still decide **whether** the profile is allowed to draw that power:
hours, energy limit, minimum SOC, priority and the inverter/battery limits. The expression
only answers **how much** it would draw.

**API** (`internal/profile/expr.go`, already implemented):

- `Env` has three fields: `Cfg map[string]any` (exposed as `cfg`), `Data Data` (exposed as
  `data`) and `Duty` (exposed as `duty`).
- `NewEnv(cfg map[string]any, data Data) Env` builds the environment and binds `duty` to
  `data.StepMinutes`. **Always** build environments with `NewEnv`; a zero `Env` has no `duty`.
- `CompilePower(src string) (*PowerExpr, error)` compiles against `NewEnv(nil, Data{})` with
  `expr.AsFloat64()`.
  - Ints are accepted and converted.
  - Booleans, strings and unknown names (anything other than `cfg`, `data`, `duty` and expr
    built-ins) are compile errors. Wrong `data.*` field names are compile errors too.
  - `cfg.*` keys cannot be checked at compile time (it is a map). A missing key evaluates to
    `nil` and fails at run time; use `CheckPower` to catch it.
  - An empty `src` is an error. The maximum length is 2000 characters.
- `(*PowerExpr).Eval(env Env) (float64, error)` returns the average W, ≥ 0. A runtime error
  is returned to the engine, which records reason `expression_error` and treats the result
  as 0.
- `CheckPower(src string, cfg map[string]any, samples []Data) ([]float64, error)` compiles
  `src` and evaluates it with `cfg` against every sample. It returns the first error. Used by
  profile validation, template instantiation and the validate endpoint.
- `PreviewSamples(soc float64) (labels []string, samples []Data)` returns the preview samples
  described below.

**Functions** (in addition to expr's built-ins such as `min`, `max`, `abs`, `ceil`, `floor`
and `round`):

| Function | Meaning |
|---|---|
| `duty(power_w, minutes)` | `power_w × min(minutes, step_minutes) / step_minutes`: average W when drawing `power_w` for `minutes` of this step. Returns 0 if any argument ≤ 0. |

**`data` fields** (`profile.Data`, all snake_case in expressions):

| Field | Type | Meaning |
|---|---|---|
| `data.time` | time | Step start (UTC) |
| `data.local_time` | time | Step start (plant local time) |
| `data.hour`, `data.minute` | int | Local hour 0–23, minute 0–59 |
| `data.weekday` | int | 0 = Sunday … 6 = Saturday (local) |
| `data.month` | int | 1–12 (local) |
| `data.step_hours`, `data.step_minutes` | float | Step length (the input time window) |
| `data.weather.ghi`, `.dni`, `.dhi`, `.temperature`, `.wind_speed`, `.snow_depth`, `.cloud_cover`, `.precipitation`, `.snowfall` | float | Weather for the step. Missing optional values are `0`. |
| `data.pv_power` | float | Predicted PV potential for the step (W) |
| `data.base_load` | float | Predicted base load (W) |
| `data.load_power` | float | Base load + inverter idle + profiles already allocated **earlier in this step** (W) |
| `data.surplus_power` | float | `pv_power − load_power` (W, may be negative) |
| `data.state_of_charge` | float | SOC at step start (%) |
| `data.battery_energy` | float | Usable energy above reserve at step start (Wh) |
| `data.battery_capacity` | float | Battery capacity (Wh) |
| `data.profile.running` | bool | Whether this profile was running in the previous step |
| `data.profile.power` | float | Average W this profile drew in the previous step (0 if not running) |
| `data.profile.energy_today` | float | Wh this profile has used today (local day) |
| `data.profile.running_minutes` | float | Minutes since this profile started; 0 if not running |

**Profile config.** A regular profile may carry `config` (values) and `config_schema` (a JSON
Schema, `type: "object"`). Profiles created from a template get the template's schema;
hand-written profiles may leave both empty (`cfg` is then an empty map). See `02-data.md`.

**Validation and preview.** `POST /api/load-profiles/validate-power-expression` takes the
expression **and** the config. It runs `CheckPower(expr, config, samples)` and returns the
compile/run-time error text so the UI can show it inline, or the preview results. Each sample
is a 60-minute step at noon, with the plant's current SOC (or 50% if unknown),
`surplus_power = 0` and all other weather values 0:

| Sample | Temperature |
|---|---|
| Cold | −5 °C |
| Mild | 10 °C |
| Warm | 25 °C |

The UI shows the three results as W. See `08-api.md`.

### Templates (`templates.go`, `templates/*.json`)

A template is a ready-made profile **plus a config schema**. Its `power_expression` reads
its tunable values from `cfg`; instantiating a template **never edits the expression**.

```json
{
  "name": "ev-charging",
  "title": "EV charging",
  "description": "Charge an electric vehicle from surplus solar, up to the charger's power.",
  "config_schema": { "type": "object", "properties": {
      "charger_power_w": { "type": "number", "title": "Charger power (W)", "default": 3500, "exclusiveMinimum": 0 },
      "min_surplus_w":   { "type": "number", "title": "Start when surplus is above (W)", "default": 1000, "minimum": 0 },
      "daily_energy_wh": { "type": "number", "title": "Energy needed per day (Wh)", "default": 15000, "exclusiveMinimum": 0 }
    }, "required": ["charger_power_w", "min_surplus_w", "daily_energy_wh"] },
  "profile": { "name": "EV charging", "enabled": true, "flexible": true,
               "hours": [{ "start": "09:00", "end": "17:00" }], "min_state_of_charge_pct": 60,
               "power_expression": "data.surplus_power > cfg.min_surplus_w ? min(data.surplus_power, cfg.charger_power_w) : 0" },
  "bindings": { "max_energy.amount_wh": "daily_energy_wh" }
}
```

`Instantiate(t Template, config map[string]any) (model.LoadProfile, error)`:
1. Fill in schema defaults for missing config keys, then validate `config` against
   `config_schema`.
2. Copy `profile`, deep-copying slices. Copy `power_expression` **unchanged**.
3. Set `Config = config` and `ConfigSchema = t.ConfigSchema`.
4. `CheckPower(PowerExpression, Config, PreviewSamples(50))` must succeed.
5. For each binding `target: configKey`, set the target field. Bindings exist only for
   profile fields that are not expressions. Targets are a fixed set:
   - `max_energy.amount_wh` (also sets `period = "day"`)
   - `min_state_of_charge_pct`
6. Set `template = t.Name`.

The result is a draft that isn't saved; the UI shows it in the normal profile form, with the
config rendered by SchemaForm from `config_schema`. Editing the config later changes the
profile's behaviour without touching the expression. Tests check that every shipped template's
expression runs with its schema defaults as `cfg`.

Ship these templates (already in `internal/profile/templates/`):

| Template | Settings | Power expression | Bindings |
|---|---|---|---|
| `ev-charging` | Flexible, 09:00–17:00, min SOC 60 | `data.surplus_power > cfg.min_surplus_w ? min(data.surplus_power, cfg.charger_power_w) : 0` | `max_energy.amount_wh` |
| `water-heater` | Flexible, 10:00–16:00, min SOC 70 | `cfg.element_power_w` | `max_energy.amount_wh` |
| `washing-machine` | **Non-flexible**, 09:00–15:00, min SOC 50 | `cfg.power_w` | `max_energy.amount_wh` (energy per cycle) |
| `space-heater` | Flexible, any time, min SOC 30 | Duty cycle scales linearly from 0 at `cfg.off_above_c` to 100% at `cfg.full_on_below_c` | none |

### Built-in profiles (`internal/profile/builtin`)

A built-in profile is a profile behaviour written in Go and shipped with the app. It differs
from a template:
- A **template** pre-fills a normal profile once.
- A **built-in** stays linked to its Go code. The engine asks it for its power at **every
  step**.

A load profile uses a built-in by setting `builtin` (the built-in's name) and `config`
(validated against the built-in's `config_schema`; the profile's own `config_schema` is set to
the built-in's).

**Definition fields** (`builtin.Definition`):

| Field | Meaning |
|---|---|
| `Name` | Stable ID stored in `LoadProfile.Builtin`. Never rename a shipped built-in. |
| `Title`, `Description` | Shown in the UI |
| `Kind` | `base_load`: the power **replaces** the learned/default base load. `load`: the power is a normal profile load. |
| `Mandatory` | `true`: always runs. Hours, SOC, energy limit and power limits are ignored, and it is never blocked. `false`: goes through the normal scheduling passes, with `PowerW(env)` used as its demand in place of a power expression. |
| `ConfigSchema` | JSON Schema for the profile's `config` |
| `New(config)` | Parses the config and returns an `Instance` with `PowerW(env profile.Env) float64` (pure, fast, ≥ 0) |

**Adding a built-in.** Create one file in `internal/profile/builtin/` that calls
`Register(Definition{...})` from `init()`. Add a test to `builtin_test.go`. Nothing else needs
to change: the API, UI and engine discover built-ins through `builtin.List()` and
`builtin.Get()`.

**Shipped built-ins:**

| Name | Kind | Mandatory | Config | Power |
|---|---|---|---|---|
| `constant-base-load` | `base_load` | yes | `{ "power_w": number ≥ 0 }` (default 300) | `power_w` at every step |

More built-ins will be specified later.

**Runner.** For each enabled profile with `builtin != ""`, call
`builtin.Instantiate(p.Builtin, p.Config)`. Put the result in
`Input.Builtins[p.ID] = BuiltinProfile{Instance, Kind, Mandatory}`. If instantiation fails
(this shouldn't happen after validation), skip the profile and log an error.

## Engine (`internal/forecast/engine.go`), pure

```go
func Run(in Input) model.Forecast
```

`Input` (see the boilerplate for the exact struct) contains:
- the plant
- enabled profiles sorted by **priority descending**
- compiled power expressions by profile ID (`Powers`), and built-in instances (`Builtins`)
- `Start` (t0) and `StartSOC`
- the weather list
- `BaseLoad [24]float64`, indexed by local hour
- `InitialProfiles` by profile ID
- `ScenarioDeliveredWh` by profile ID: for each scenario profile, the energy it used in
  `[scenario.start_at, t0)` (missing → 0)
- `InitialSnow` by array ID
- `Calibration`, `GeneratedAt` and `Stale`

### Time steps

- `dt = step_minutes / 60` (hours).
- `t0 = now.UTC().Truncate(step)`. This is done by the runner.
- `n = horizon_hours × 60 / step_minutes`.
- Step `i` covers `[t0 + i×step, t0 + (i+1)×step)`. `mid = start + step/2`.
- If `WeatherAt(weather, mid)` is nil, **stop**. The forecast ends at the last step that has
  weather. Set `Forecast.TruncatedReason = "weather_missing"` if `i < n`.

### State carried between steps

| Variable | Initial value |
|---|---|
| `soc` | `StartSOC` |
| `profiles[id]` | `{Running, RunningSince, EnergyTodayWh}` from `InitialProfiles` (missing → zero value) |
| `snow[arrayID]` | `InitialSnow` |
| `localDay` | Local date of `t0` |
| `emptyEpisode` | false |
| `scenario[id]` | For each profile with `Scenario != nil`: `deliveredWh = ScenarioDeliveredWh[id]` (energy used since `start_at`, including this forecast) and `completedAt = nil` |

### Per step, in this exact order

1. **Local time and daily reset.** `local = start.In(loc)`. If `local`'s date ≠ `localDay`:
   set `EnergyTodayWh = 0` for all profiles and update `localDay`.
2. **Weather and PV.**
   1. `w := WeatherAt(weather, mid)`.
   2. For each array, compute `poaUnshaded` and step the snow state with
      `snow[a].Step(w, tilt, poaUnshaded, dt, periodHours(w))`.
   3. Compute `pv = PlantPower(...)` at `mid` with the arrays' `SnowCovered` and
      `in.Calibration`. Also compute the P10/P90 bands.
3. **Base load.**
   - If any profile in `Input.Builtins` has `Kind == base_load`:
     `base = Σ PowerW(env)` over those profiles, and the learned/default base load is
     **not** used. Build `env = profile.NewEnv(p.Config, data)` as in step 5, with
     `data.load_power = idle` and `data.base_load = 0`.
   - Otherwise `base = BaseLoad[local.Hour()]`.

   Base-load built-ins are recorded in `decisions` with `Running = true`,
   `PowerW = their power` and reason `mandatory`. They are **not** added to `allocated`; their
   power is already in `base`.

   `idle = inverter.idle_w`.
4. **Usable energy.** `batteryEnergy = capacity_wh × max(0, soc − reserve_pct)/100`.
5. **Allocate profiles.** Set `allocated = 0`. `decisions` is a map from profile ID to
   `ProfileStep`.

   `fits(w)` is true when **both** hold:
   - `base + allocated + w <= inverter.max_output_w`
   - `(base + idle + allocated + w) − pv <= battery.max_discharge_w`

   `energyReached(p)` is `p.MaxEnergy != nil && st.EnergyTodayWh >= p.MaxEnergy.AmountWh`.

   **`phase(p)`** applies only to scenario profiles (`p.Scenario != nil`). Compute it once per
   profile at the start of this step, in this order, and reuse it until step 7:
   1. `finished` if `EnergyWh != nil && deliveredWh >= *EnergyWh − ScenarioDoneToleranceWh`.
   2. `finished` if `EndAt != nil && !start.Before(*EndAt)`.
   3. `not_started` if `!(start + step).After(StartAt)`.
   4. Otherwise `active`.

   `ScenarioDoneToleranceWh = 0.5` is a constant in `engine.go`.

   For an `active` scenario profile, **`fraction(p)`** is the share of the step that lies
   inside `[StartAt, EndAt)` (an `EndAt` of nil means no end):
   `overlap([start, start + step), [StartAt, EndAt)) / step`. It's 1 for steps fully inside
   the run and less for the steps that contain `StartAt` or `EndAt`.

   **`demand(p)`** is the profile's average power for this step:
   1. Build `data` (all fields in § Power expressions; `data.load_power` includes
      `allocated` so far) and `env = profile.NewEnv(p.Config, data)`.
   2. `w = Powers[p.ID].Eval(env)`, or `Builtins[p.ID].Instance.PowerW(env)` for a built-in.
   3. **Scenario window:** if `p.Scenario != nil`, `w = w × fraction(p)`.
   4. **Energy clip:** if `p.MaxEnergy != nil`,
      `w = min(w, (MaxEnergy.AmountWh − st.EnergyTodayWh) / dt)`. The last step before the
      limit draws only what's left, so it's partial.
   5. **Scenario energy clip:** if `p.Scenario != nil && p.Scenario.EnergyWh != nil`,
      `w = min(w, max(0, *EnergyWh − deliveredWh) / dt)`.
   6. Return `w`. If evaluation fails, return the error.

   Evaluate `demand(p)` **at most once per profile per step**, at the point shown in the
   passes below, and reuse the value.

   **Pass −1 (scenario profiles outside their run).** For each profile with
   `p.Scenario != nil` and `phase(p) != active`: record `Running = false`, `PowerW = 0`, and
   reason `scenario_not_started` or `scenario_finished` to match the phase. Mark it decided.
   Passes 1 and 2 skip it.

   **Pass 0 (mandatory `load` built-ins).** For each profile in priority order whose built-in
   is `Mandatory` with `Kind == load`:
   - `w = PowerW(env)`
   - `allocated += w`
   - record `Running = w > 0`, `PowerW = w`, reason `mandatory`

   Skip `fits`. Mandatory loads are never blocked; if they exceed the limits, the battery step
   reports `UnmetW`.

   **In passes 1 and 2**, regular profiles and non-mandatory built-ins are handled the same
   way; only `demand(p)` differs. Base-load and mandatory built-ins are already decided and
   are skipped.

   **Pass 1 (keep running non-flexible profiles).** For each profile `p` in priority order
   where `!p.Flexible && st.Running`:
   - If `InWindows(p.Hours, local) && !energyReached(p) && soc >= p.MinStateOfChargePct`:
     1. `w, err = demand(p)`.
     2. On error → not running, reason `expression_error`.
     3. If `w == 0` → not running, reason `no_demand`. The load has finished.
     4. Otherwise → **run** it with `w`, reason `kept_running`. Don't check `fits`.
   - Otherwise leave `p` undecided for pass 2.

   **Pass 2.** For each undecided `p` in priority order, check in this order:

   | Check | Reason if it fails |
   |---|---|
   | `InWindows(p.Hours, local)` | `outside_hours` |
   | `!energyReached(p)` | `energy_limit` |
   | `w, err = demand(p)`; `err == nil` | `expression_error` |
   | `w > 0` | `no_demand` |
   | `soc >= p.MinStateOfChargePct` | `below_min_soc` → event candidate `soc_below_minimum` |
   | `fits(w)` | `blocked` → event candidate `profile_blocked` |
   | All pass | **run** with `w`, reason `running` |

   `demand` is checked before `below_min_soc` and `blocked`. A heater with no demand on a
   warm day therefore never produces "can't run" events.

   **Run** with power `w` means:
   - `allocated += w`
   - `decision.Running = true`, `decision.PowerW = w`
   - if `!st.Running`, set `st.RunningSince = start`

   **Not running** means `decision.PowerW = 0`. For decisions that are blocked or below
   minimum SOC, also record the would-be power in `decision.DemandW`, so the UI can show
   what was refused.
6. **Battery.**
   ```
   demand = base + idle + allocated
   net    = pv − demand
   eff    = round_trip_efficiency_pct / 100
   if net >= 0:
       roomWh     = capacity_wh × (100 − soc)/100
       chargeW    = min(net, max_charge_w, roomWh / (dt × eff))
       curtailedW = net − chargeW
       socEnd     = soc + chargeW × dt × eff / capacity_wh × 100
       batteryW   = −chargeW            // negative = charging
       unmetW     = 0
   else:
       need       = −net
       dischargeW = min(need, max_discharge_w, batteryEnergy / dt)
       unmetW     = need − dischargeW
       socEnd     = soc − dischargeW × dt / capacity_wh × 100
       batteryW   = dischargeW
       curtailedW = 0
   socEnd = clamp(socEnd, 0, 100)
   pvUsed = pv − curtailedW
   ```
7. **Update profile state.** For each profile:
   - If it's running: `EnergyTodayWh += decision.PowerW × dt`.
   - Otherwise: `RunningSince = nil`.
   - Then set `st.Running = decision.Running` and `st.LastPowerW = decision.PowerW`. The next
     step reads this as `profile.power`.
   - Scenario profiles in phase `active` that are running:
     `deliveredWh += decision.PowerW × dt`. If `EnergyWh != nil`,
     `deliveredWh >= *EnergyWh − ScenarioDoneToleranceWh` and `completedAt == nil`, set
     `completedAt = start + step`.
8. **Empty-battery episode.**
   - `isEmpty = unmetW > 1 || (net < 0 && socEnd <= reserve_pct + 0.1)`.
   - If `isEmpty && !emptyEpisode`: emit `battery_empty` at `start` and set
     `emptyEpisode = true`.
   - If `emptyEpisode && socEnd > reserve_pct + 1`: set `emptyEpisode = false`.
9. **Record the step** (`model.ForecastStep`):
   - `Time = start`, `StepHours = dt`, `Weather = w.Values`
   - `PVPotentialW = pv`, `PVPotentialP10W`, `PVPotentialP90W`
   - `PVPowerW = pvUsed`, `CurtailedW`
   - `BaseLoadW = base`, `IdleW = idle`, `ProfileLoadW = allocated`
   - `LoadPowerW = base + allocated`
   - `BatteryPowerW = batteryW`, `UnmetW`
   - `StateOfChargePct = soc`, `StateOfChargeEndPct = socEnd`
   - `BatteryEnergyWh = batteryEnergy`
   - `SnowCovered` = whether any array is covered
   - `Profiles = decisions`, each including `EnergyTodayWh` after the update
10. `soc = socEnd`.

After the loop, set `Forecast.Scenarios` (§ Scenario profiles). It is always a non-nil slice.

### Events (`events.go`)

Each event has `Type`, `Severity` (default from the alert type table in
`07-alerts-control.md`), `Time`, `LocalDay` (`YYYY-MM-DD`), `ProfileID` (may be empty) and
`Message`. Format local times with `"Mon 15:04"`.

| Type | When (within one forecast) | Message |
|---|---|---|
| `battery_empty` | At the start of each empty episode | `Battery predicted to reach reserve (<reserve>%) at <Mon 15:04>` |
| `soc_below_minimum` | First `below_min_soc` per (profile, local day) | `"<name>" can't run at <Mon 15:04>: state of charge <soc>% is below its minimum <min>%` |
| `profile_blocked` | First `blocked` per (profile, local day) | `"<name>" blocked at <Mon 15:04>: not enough power after higher priority loads` |
| `curtailment` | After the loop, per local day where `Σ curtailedW × dt >= max(1000, 0.1 × Σ pv × dt)` | `About <x.x> kWh of solar will be wasted on <Mon>`. Time = the first step that day with `curtailedW > 0` |

Round SOC values in messages to whole percent. Sort events by `Time`, then `Type`.

## Base load (`internal/baseload`)

`Compute(ctx, store, plant, profiles) (Result, error)` returns
`Result{ HourW [24]float64; Source [24]string /* "learned" | "default" | "profile" | "daily" */; ComputedAt }`.

1. Load the `plant_hourly` rows for the last 14 days with
   `samples >= 0.5 × 3600 / polling.inverter_seconds`, or that are marked `backfilled`.
   Backfilled history often has fewer samples per hour than live polling would produce.
2. For each row, compute `profileW`:
   - Sum over profiles that have a `load_controller_instance_id`:
     the profile's average power over the hour, integrated from `profile_state_log`. Each
     log row's power is its `power_w` if not null. Otherwise use the `power_w` of the most
     recent `source='engine'` row for that profile at or before that time; the engine
     always logs the power it computed.
   - To integrate, take the `profile_state_log` rows for that profile.
     - Use `source = 'controller'` rows if any exist in `[hourStart − 24h, hourEnd)`.
       Otherwise use `source = 'engine'` rows.
     - The state at `hourStart` is the latest row before `hourStart` (none → off).
     - Integrate `power × on-time` over the hour and divide by 3600 s.
3. `base = max(0, load_avg_w − profileW)`. Inverter idle is **not** subtracted: `load_power`
   from inverters excludes idle consumption, and the engine adds idle separately.
4. Group by **local** hour of `hour_start`.
   - If a local hour has ≥ 3 rows: `HourW[h]` = the mean and `Source[h] = "learned"`.
   - Otherwise: `HourW[h] = default_base_load_w` and `Source[h] = "default"`.

**Configured daily budget.** If `base_load.daily_kwh > 0`, the learned/default result is
replaced by a fixed daily energy budget. Every hour gets `Source[h] = "daily"`.

- `distribution = "even"`: every local hour gets `daily_kwh × 1000 / 24` W, so the energy
  over 24 hours is exactly `daily_kwh` kWh.
- `distribution = "history"`: weight each local hour by its average base load from the same
  14-day history. Hourly power is `daily_kwh × 1000 × avg[h] / Σ avg`. Hours with no usable
  history get 0. If no hour has usable history, fall back to an even split. Example: 10 kWh
  with half the historical draw in 09:00 and half in 13:00 gives 5,000 W in each of those
  hours and 0 W in the others.

`avg[h]` uses the same per-row base load as learning (`load_avg_w − profileW`), but does not
require the ≥ 3 rows threshold; any hour with at least one usable row participates.

**Base load from a built-in.** If the plant has an enabled `base_load` built-in profile, the
engine uses that profile instead of both the daily budget and the learned result. In that case
`GET .../base-load` returns `source[h] = "profile"` for every hour, with `hour_w` = the
profile's power evaluated at each local hour (`baseload.SourceProfile`). The learned/daily
result remains available, so switching the built-in off falls back to the configured daily
budget or learned values immediately.

**History.** Built-in profiles are never subtracted during base load learning. They have no
on/off history, and a constant base load is exactly what learning measures.

**Caching.** The runner caches one `Result` per plant and recomputes it when either:
- it's older than 1 hour, or
- the plant or any of its profiles changed (the API calls `runner.InvalidatePlant(id)`).

**Known limitation.** Loads belonging to profiles *without* a controller are part of the
history, so they end up in the learned base load. Document this in the UI next to the base
load chart: "Profiles without a load controller are counted in base load history."

## Runner (`internal/forecast/runner.go`)

### Triggering

- `Trigger(plantID)` adds the ID to a pending set (guarded by a mutex) and does a
  non-blocking send on `wake chan struct{}` (buffer 1).
- `Start(ctx)` starts **one** worker goroutine. It waits for `wake`, sleeps 2 s to coalesce
  bursts, takes and clears the pending set, and runs each plant in turn.
- A ticker triggers every plant every 15 minutes.
- `RunNow(ctx, plantID) (model.Forecast, error)` runs synchronously. It's used by the API;
  share a mutex per plant with the worker.

### `run(ctx, plantID)`

1. Load the plant and its enabled profiles, sorted by priority descending.
2. Load the latest `plant_snapshots` row.
   - If there's none, return `ErrNoData`.
   - Don't save anything. The API returns 404 `no_data` for the forecast.
3. Set up the timing values:
   - `now = time.Now().UTC()`
   - `t0 = now.Truncate(step)`
   - `stale = now − snapshot.ts > stale_after_minutes`
4. Load weather with `store.WeatherForRange(t0 − 48h, t0 + horizon)`. Run the snow warm-up
   (see `05-pv-model.md` §7).
5. Get the base load from the cache.
6. Compile power expressions with `profile.CompilePower`, cached by
   `profile.ID + profile.UpdatedAt`. Instantiate built-ins (§ Built-in profiles). If
   compiling fails (should not happen after validation), leave the profile out of
   `Input.Powers`. The engine then treats it as `expression_error` every step. Log it once.
7. Build the initial profile state from `profile_state_log`. For scenario profiles, also
   compute `ScenarioDeliveredWh[p.ID] = deliveredWh(ctx, p.ID, p.Scenario.StartAt, t0)`
   (§ Scenario profiles).
   The initial state is:
   - `Running` = the latest row of any source.
   - `RunningSince` = the time of the latest off→on transition.
   - `EnergyTodayWh` = integrate the logged power (see § Base load step 2) over the
     on-intervals in `[local midnight of t0, t0)`.
   - `LastPowerW` = the latest logged power if running, else 0.
8. Run the engine:
   `forecast.Run(Input{..., StartSOC: snapshot.soc, Calibration: plant.calibration_factor})`.
   Set `WeatherIssuedAt` to the greatest `issued_at` among the forecast-kind weather rows
   used.
9. Save the results:
   - `store.SaveForecast` (replaces the plant's row).
   - `store.UpsertPVPredictions` (`05-pv-model.md`, Accuracy data).
10. **Log engine decisions.** For each profile, compare `Steps[0].Profiles[id]` (`Running`
    and `PowerW`) with that profile's latest `source='engine'` log row. If `Running` differs,
    or `PowerW` differs by more than 1 W, or there's no row,
    insert `profile_state_log(profile_id, ts=now, running, power_w, 'engine')`.
11. `alerts.ProcessForecast(ctx, plant, forecast)`.
12. `control.Apply(ctx, plant, profiles, forecast.Steps[0])`.
13. Log `forecast complete` with the step count, event count and duration.

## Scenario profiles

A scenario profile (`02-data.md` § Scenario profiles) is a regular profile that runs once,
in the **main** forecast. The engine treats it exactly like any other profile (hours, power
expression, `max_energy`, minimum SOC, flexible, priority, `fits`), with three additions
from § Engine:

- **Phase.** Outside `[start_at, end_at)`, and once its energy target is used, it doesn't
  run. Pass −1 records `scenario_not_started` or `scenario_finished`.
- **Partial steps.** In the steps that contain `start_at` or `end_at`, its demand is scaled
  by the share of the step inside the run. A dryer from 14:20 to 16:20 with 60-minute steps
  draws 2/3 of its power in the 14:00 step and 1/3 in the 16:00 step.
- **Energy target.** Its demand is clipped to the energy it has left, like `max_energy`. The
  daily `max_energy` still applies too, so an EV profile capped at 15 kWh/day with a 50 kWh
  target needs at least four days.

The profile's `EnergyTodayWh` and its decisions, chart data, schedule grid, events, alerts,
profile log and load controller all work as for any other profile.

### Progress before t0

The runner computes the energy a scenario profile used before the forecast starts:

```go
// deliveredWh returns the energy the profile used in [from, to), from profile_state_log.
func (r *Runner) deliveredWh(ctx context.Context, profileID string, from, to time.Time) (float64, error)
```

It returns 0 when `!to.After(from)`. Otherwise it loads
`ProfileStates(profileID, "", from − 7 days, to + 1 ms)` and
`ProfileStates(profileID, "engine", same range)`, and returns
`baseload.Integrate(rows, engineRows, from, to)`. A profile with a load controller therefore
uses its measured on/off state, and one without uses the engine's own decisions, as
`EnergyTodayWh` does.

### Results

`Forecast.Scenarios` has one `model.ScenarioStatus` per profile in `Input.Profiles` with
`Scenario != nil`, in `Input.Profiles` order:

```go
// ScenarioStatus reports a scenario profile's progress in a forecast.
type ScenarioStatus struct {
    ProfileID   string     `json:"profile_id"`
    DeliveredWh float64    `json:"delivered_wh"` // energy used since start_at, up to the end of the forecast
    Finished    bool       `json:"finished"`     // the run ends by the end of the forecast
    FinishedAt  *time.Time `json:"finished_at"`  // when it ends; nil if unknown or not within the forecast
}
```

This type lives in `internal/model/forecast.go`, after `Event`. Let `forecastEnd` be the end
of the last step, or `Input.Start` when there are no steps. Then:

- `DeliveredWh` = the final `deliveredWh`.
- `energyDone = EnergyWh != nil && DeliveredWh >= *EnergyWh − ScenarioDoneToleranceWh`.
- `timeDone = EndAt != nil && !EndAt.After(forecastEnd)`.
- `Finished = energyDone || timeDone`.
- `FinishedAt` is the earlier of `completedAt` (if set) and `EndAt` (if `timeDone`). If
  neither is set, it's `nil`. That happens when the target was already reached before `t0`,
  or when the run doesn't end within the forecast.

New decision reasons in `internal/model/forecast.go`: `ReasonScenarioNotStarted =
"scenario_not_started"` and `ReasonScenarioFinished = "scenario_finished"`.

Disabled scenario profiles are left out of the forecast like any disabled profile. To see
what a scenario does, enable it and look at the forecast; to drop it, disable or delete it.
A finished scenario stays in the profile list until the user deletes it.
