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

### Conditions (`expr.go`)

`CompileCondition(src string) (*Condition, error)`:
- Empty `src` → a `Condition` that always returns true.
- Otherwise `expr.Compile(src, expr.Env(Env{}), expr.AsBool())`.

`(*Condition).Eval(env Env) (bool, error)` calls `expr.Run`. A runtime error is returned to
the engine, which treats the condition as false with reason `condition_error`.

`Env` is defined in `internal/profile/expr.go`. These are the variables available to users:

| Variable | Type | Meaning |
|---|---|---|
| `time` | time | Step start (UTC) |
| `local_time` | time | Step start (plant local time) |
| `hour`, `minute` | int | Local hour 0–23, minute 0–59 |
| `weekday` | int | 0 = Sunday … 6 = Saturday (local) |
| `month` | int | 1–12 (local) |
| `step_hours` | float | Step length in hours |
| `weather.ghi`, `.dni`, `.dhi`, `.temperature`, `.wind_speed`, `.snow_depth`, `.cloud_cover`, `.precipitation`, `.snowfall` | float | Weather for the step. Missing optional values are `0`. |
| `pv_power` | float | Predicted PV potential for the step (W) |
| `base_load` | float | Predicted base load (W) |
| `load_power` | float | Base load + inverter idle + profiles already allocated **earlier in this step** (W) |
| `surplus_power` | float | `pv_power − load_power` (W, may be negative) |
| `state_of_charge` | float | SOC at step start (%) |
| `battery_energy` | float | Usable energy above reserve at step start (Wh) |
| `battery_capacity` | float | Battery capacity (Wh) |
| `profile.running` | bool | Whether this profile was running in the previous step |
| `profile.energy_today` | float | Wh this profile has used today (local day) |
| `profile.running_minutes` | float | Minutes since this profile started; 0 if not running |

`POST /api/load-profiles/validate-condition` returns the compile error text so the UI can
show it inline.

### Templates (`templates.go`, `templates/*.json`)

Each template is a JSON file:

```json
{
  "name": "ev-charging",
  "title": "EV charging",
  "description": "Charge an electric vehicle from surplus solar.",
  "config_schema": { "type": "object", "properties": {
      "charger_power_w": { "type": "number", "title": "Charger power (W)", "default": 3500, "exclusiveMinimum": 0 },
      "daily_energy_wh": { "type": "number", "title": "Energy needed per day (Wh)", "default": 15000, "exclusiveMinimum": 0 }
    }, "required": ["charger_power_w", "daily_energy_wh"] },
  "profile": { "name": "EV charging", "enabled": true, "flexible": true,
               "hours": [{ "start": "09:00", "end": "17:00" }], "min_state_of_charge_pct": 60,
               "condition": "surplus_power > 0" },
  "bindings": { "power_w": "charger_power_w", "max_energy.amount_wh": "daily_energy_wh" }
}
```

`Instantiate(t Template, config map[string]any) (model.LoadProfile, error)`:
1. Validate `config` against `config_schema`.
2. Copy `profile`.
3. For each binding `target: configKey`, set the target field. Targets are a fixed set:
   - `power_w`
   - `max_energy.amount_wh` (also sets `period = "day"`)
   - `min_state_of_charge_pct`
4. Set `template = t.Name`.

The result is a draft that isn't saved; the UI shows it in the normal profile form.

Ship these templates:

| Template | Settings | Config bindings |
|---|---|---|
| `ev-charging` | As above | `power_w`, `max_energy.amount_wh` |
| `water-heater` | Flexible, hours 10:00–16:00, min SOC 70 | `power_w`, `max_energy.amount_wh` |
| `washing-machine` | **Non-flexible**, hours 09:00–15:00, min SOC 50 | `power_w`, `max_energy.amount_wh` (energy per cycle) |

### Built-in profiles (`internal/profile/builtin`)

A built-in profile is a profile behaviour written in Go and shipped with the app. It differs
from a template:
- A **template** pre-fills a normal profile once.
- A **built-in** stays linked to its Go code. The engine asks it for its power at **every
  step**.

A load profile uses a built-in by setting `builtin` (the built-in's name) and
`builtin_config` (validated against its `config_schema`).

**Definition fields** (`builtin.Definition`):

| Field | Meaning |
|---|---|
| `Name` | Stable ID stored in `LoadProfile.Builtin`. Never rename a shipped built-in. |
| `Title`, `Description` | Shown in the UI |
| `Kind` | `base_load`: the power **replaces** the learned/default base load. `load`: the power is a normal profile load. |
| `Mandatory` | `true`: always runs. Hours, SOC, condition, energy limit and power limits are ignored, and it is never blocked. `false`: goes through the normal scheduling passes, with `power_w` replaced by `PowerW(env)`. |
| `ConfigSchema` | JSON Schema for `builtin_config` |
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
`builtin.Instantiate(p.Builtin, p.BuiltinConfig)`. Put the result in
`Input.Builtins[p.ID] = BuiltinProfile{Instance, Kind, Mandatory}`. If instantiation fails
(this shouldn't happen after validation), skip the profile and log an error.

## Engine (`internal/forecast/engine.go`), pure

```go
func Run(in Input) model.Forecast
```

`Input` (see the boilerplate for the exact struct) contains:
- the plant
- enabled profiles sorted by **priority descending**
- compiled conditions by profile ID
- `Start` (t0) and `StartSOC`
- the weather list
- `BaseLoad [24]float64`, indexed by local hour
- `InitialProfiles` by profile ID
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
     **not** used. Build `env` as in step 5, with `load_power = idle` and `base_load = 0`.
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

   **Pass 0 (mandatory `load` built-ins).** For each profile in priority order whose built-in
   is `Mandatory` with `Kind == load`:
   - `w = PowerW(env)`
   - `allocated += w`
   - record `Running = w > 0`, `PowerW = w`, reason `mandatory`

   Skip `fits`. Mandatory loads are never blocked; if they exceed the limits, the battery step
   reports `UnmetW`.

   **In passes 1 and 2**, a non-mandatory built-in profile uses `PowerW(env)` in place of
   `p.PowerW`. Base-load and mandatory built-ins are already decided and are skipped.

   **Pass 1 (keep running non-flexible profiles).** For each profile `p` in priority order
   where `!p.Flexible && st.Running`:
   - If `InWindows(p.Hours, local) && !energyReached(p) && soc >= p.MinStateOfChargePct`
     → **run** it with reason `kept_running`. Don't check `fits` or `condition`.
   - Otherwise leave `p` undecided for pass 2.

   **Pass 2.** For each undecided `p` in priority order, check in this order:

   | Check | Reason if it fails |
   |---|---|
   | `InWindows(p.Hours, local)` | `outside_hours` |
   | `!energyReached(p)` | `energy_limit` |
   | Condition true (build `Env` now, with current `allocated`) | `condition_false`, or `condition_error` on runtime error |
   | `soc >= p.MinStateOfChargePct` | `below_min_soc` → event candidate `soc_below_minimum` |
   | `fits(p.PowerW)` | `blocked` → event candidate `profile_blocked` |
   | All pass | **run**, reason `running` |

   **Run** means:
   - `allocated += p.PowerW`
   - `decision.Running = true`, `decision.PowerW = p.PowerW`
   - if `!st.Running`, set `st.RunningSince = start`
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
   - If it's running: `EnergyTodayWh += PowerW × dt`.
   - Otherwise: `RunningSince = nil`.
   - Then set `st.Running = decision.Running`.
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
`Result{ HourW [24]float64; Source [24]string /* "learned" | "default" */; ComputedAt }`.

1. Load the `plant_hourly` rows for the last 14 days with
   `samples >= 0.5 × 3600 / polling.inverter_seconds`.
2. For each row, compute `profileW`:
   - Sum over profiles that have a `load_controller_instance_id`:
     `runningFraction(profile, hour) × power`. `power` is the logged `power_w` if not null,
     otherwise the profile's `power_w`.
   - `runningFraction`: take the `profile_state_log` rows for that profile.
     - Use `source = 'controller'` rows if any exist in `[hourStart − 24h, hourEnd)`.
       Otherwise use `source = 'engine'` rows.
     - The state at `hourStart` is the latest row before `hourStart` (none → off).
     - Integrate the on-time over the hour and divide by 3600 s.
3. `base = max(0, load_avg_w − profileW)`. Inverter idle is **not** subtracted: `load_power`
   from inverters excludes idle consumption, and the engine adds idle separately.
4. Group by **local** hour of `hour_start`.
   - If a local hour has ≥ 3 rows: `HourW[h]` = the mean and `Source[h] = "learned"`.
   - Otherwise: `HourW[h] = default_base_load_w` and `Source[h] = "default"`.

**Base load from a built-in.** If the plant has an enabled `base_load` built-in profile, the
engine uses that profile instead of this `Result`. In that case `GET .../base-load` returns
`source[h] = "profile"` for every hour, with `hour_w` = the profile's power evaluated at each
local hour (`baseload.SourceProfile`). Learning still runs, so switching the built-in off
falls back to learned values immediately.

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
6. Compile conditions, cached by `profile.ID + profile.UpdatedAt`. If compiling fails
   (should not happen after validation), treat the condition as always false and log it.
7. Build the initial profile state from `profile_state_log`:
   - `Running` = the latest row of any source.
   - `RunningSince` = the time of the latest off→on transition.
   - `EnergyTodayWh` = integrate `power_w` (or the profile's `power_w`) over the on-intervals
     in `[local midnight of t0, t0)`.
8. Run the engine:
   `forecast.Run(Input{..., StartSOC: snapshot.soc, Calibration: plant.calibration_factor})`.
   Set `WeatherIssuedAt` to the greatest `issued_at` among the forecast-kind weather rows
   used.
9. Save the results:
   - `store.SaveForecast` (replaces the plant's row).
   - `store.UpsertPVPredictions` (`05-pv-model.md`, Accuracy data).
10. **Log engine decisions.** For each profile, compare `Steps[0].Profiles[id].Running` with
    that profile's latest `source='engine'` log row. If they differ, or there's no row,
    insert `profile_state_log(profile_id, ts=now, running, power_w, 'engine')`.
11. `alerts.ProcessForecast(ctx, plant, forecast)`.
12. `control.Apply(ctx, plant, profiles, forecast.Steps[0])`.
13. Log `forecast complete` with the step count, event count and duration.
