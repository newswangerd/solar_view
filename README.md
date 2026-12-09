# DISCLAIMER

While I do intend to productionize this project in the future (since this is something that
I actually will use for my personal offgrid solar system), this repo is currently an excercise
in learning agentic engineering, so don't expect it to be stable in the short term.

# Solar View

Solar View is a web application that monitors data from off-grid solar systems and helps
people with off-grid solar manage their power usage and plan around upcoming weather.
The app works by configuring load profiles that can be turned on and off based on the
predicted supply of and demand for power.

The app ingests the current state of each power plant via inverter plugins and current and
predicted weather via weather plugins. A forecast engine combines this data with the power
plant configuration to predict solar production, then simulates the upcoming week step by
step, deciding which load profiles can run at each step. The result is a prediction of what
loads you will be able to run throughout the upcoming week and whether or not you will run
out of power. Load controller plugins can optionally switch real loads on and off to match
the state of each profile, and alert plugins notify the user of important events.

Solar View is self-hosted and single-user: one installation serves one user, who may manage
several power plants.

![](docs/screenshots/weekly_forecast.png)

## Terminology

| Term | Meaning |
|---|---|
| **Power Plant** | One home along with all of the inverters, batteries and solar panels connected to it. Power plants are fully independent of each other. (Replaces "power station" and "solar system".) |
| **Array** | A group of solar panels sharing the same orientation and tilt. A power plant has one or more arrays. |
| **Power Plant Snapshot** | The measured state of a power plant at a point in time. |
| **Weather Snapshot** | Observed or forecast weather for a location over a time period. |
| **Simulation State** | The (measured or predicted) state of a power plant at one step of a forecast. This is the input to load profiles. |
| **Forecast** | The output of the forecast engine: a timeline of simulation states plus events. |
| **Load Profile** | A rule describing when a load is allowed to run and how much power it draws. |
| **Inverter Plugin** | A JavaScript plugin that reads Power Plant Snapshots from inverter hardware or APIs. |
| **Weather Plugin** | A JavaScript plugin that reads Weather Snapshots from a weather provider. |
| **Load Controller Plugin** | A JavaScript plugin that switches a real load on or off to match the state of a load profile. |
| **Alert Plugin** | A JavaScript plugin that delivers alerts to the user (e.g. email, push notification, chat message). |
| **Alert** | A notification about a forecast event or system problem that is sent through alert plugins. |

## Architecture Overview

```
 Inverter Plugin(s) ──► Power Plant Snapshots ──┐
                                                ├──► Storage ──► Forecast Engine ──► Forecast ──► UI
 Weather Plugin ──────► Weather Snapshots ──────┘                 │      ▲
                                                                  │      │
                                     PV Production Model ◄────────┘      │
                                     Load Profiles (expr) ◄──────────────┘
                                                                  │
                                                     ┌────────────┴────────────┐
                                                     ▼                         ▼
                                        Load Controller Plugin(s)      Alert Plugin(s)
```

1. The scheduler polls inverter and weather plugins and stores the snapshots they return.
2. Whenever new data arrives, the forecast engine re-runs for the affected power plant,
   starting from the most recent Power Plant Snapshot.
3. The PV production model converts weather into predicted solar power for each array.
4. At each time step, load profiles are evaluated in priority order and the battery state
   of charge is updated.
5. The forecast is stored and shown in the UI. The decision for the *current* time step is
   sent to load controller plugins.
6. New forecast events and system problems are turned into alerts and sent to alert plugins.

## Models

All power values are in watts (W), energy values in watt-hours (Wh), temperatures in degrees
Celsius (°C) and timestamps in UTC (RFC 3339). Times are converted to the power plant's local
time zone only for display and for evaluating load profile hours.

### Power Plant Snapshot

The measured state of a power plant at a specific point in time. All values are power, not
energy. If a power plant has more than one inverter, the snapshots from each inverter plugin
are combined: power values are summed and state of charge is averaged weighted by battery
capacity.

| Field | Unit | Description |
|---|---|---|
| `timestamp` | UTC | Time when the snapshot was taken. |
| `state_of_charge` | % | Percentage of battery capacity remaining. |
| `pv_power` | W | Power currently being generated by the solar panels. |
| `load_power` | W | Power currently being drawn by the house. |
| `battery_power` | W | Power flowing into or out of the battery. **Positive = discharging, negative = charging.** |
| `curtailed` | bool, optional | `true` if the charge controller is currently limiting PV output (e.g. because the battery is full). If the inverter cannot report this, the engine infers it (see [Curtailment](#curtailment)). |

### Weather Snapshot

Observed or forecast weather for a location. Irradiance values are averages over the period
described by `period_start` and `period_end`, not instantaneous values. Plugins must convert
provider data to this convention (for example, Open-Meteo reports irradiance averaged over
the *preceding* hour by default).

**Metadata**

| Field | Description |
|---|---|
| `period_start` | UTC start of the period the values apply to. |
| `period_end` | UTC end of the period the values apply to. |
| `kind` | `observation` or `forecast`. |
| `issued_at` | When the forecast was produced. Used to pick the newest forecast and to measure forecast accuracy over time. Equal to `period_end` for observations. |
| `source` | Identifier of the plugin that produced the snapshot. |

**Required values**

| Field | Unit | Description |
|---|---|---|
| `ghi` | W/m² | Global horizontal irradiance: total sunlight falling on a flat surface. |
| `dni` | W/m² | Direct normal irradiance: the direct beam from the sun's disc. |
| `dhi` | W/m² | Diffuse horizontal irradiance: light scattered by the sky and clouds. |
| `temperature` | °C | Ambient air temperature. Used to estimate panel cell temperature. |
| `wind_speed` | m/s | Wind speed at 10 m. Used to estimate panel cell temperature. |
| `snow_depth` | cm | Snow depth on the ground. Used to estimate snow-covered panels. |

DNI and DHI are needed to calculate the irradiance falling on tilted panels facing different
directions (plane-of-array irradiance). If a provider only supplies GHI, the plugin may leave
`dni` and `dhi` empty and the engine will estimate them with a decomposition model (Erbs),
at the cost of reduced accuracy.

**Optional values**

| Field | Unit | Description |
|---|---|---|
| `cloud_cover` | % | Total cloud cover. Displayed in the UI. |
| `precipitation` | mm | Precipitation over the period. |
| `snowfall` | cm | Snowfall over the period. |
| `albedo` | 0–1 | Ground reflectance. Defaults to 0.2, or 0.6 when `snow_depth` > 0. |
| `poa_irradiance` | map of array id → W/m² | Plane-of-array irradiance per array, if the provider can calculate it directly. Overrides the engine's own transposition. |
| `ghi_p10`, `ghi_p90` | W/m² | Pessimistic and optimistic irradiance estimates, if the provider supplies them. Used to produce pessimistic and optimistic forecasts. |

### Simulation State

The state of a power plant at one step of a forecast. For the first step this is derived from
the latest Power Plant Snapshot; for every later step it is predicted by the forecast engine.
This is the input that load profile expressions are evaluated against.

| Field | Unit | Description |
|---|---|---|
| `time` | UTC | Start of the time step. |
| `local_time` | local | Start of the time step in the power plant's time zone. |
| `step_hours` | h | Length of the time step. |
| `weather` | Weather Snapshot | Weather for this step. |
| `pv_power` | W | Predicted (or measured) solar power. |
| `pv_potential` | W | Solar power the panels could produce if not curtailed. |
| `base_load` | W | Predicted base load (see [Base Load](#base-load)). |
| `load_power` | W | Total load of all running profiles plus base load. |
| `surplus_power` | W | `pv_power` minus `load_power` before battery charging. |
| `state_of_charge` | % | Battery state of charge at the start of the step. |
| `battery_energy` | Wh | Usable energy in the battery at the start of the step. |
| `profiles` | map | Per-profile state: `running` (bool), `energy_today` (Wh delivered since local midnight), `running_since` (UTC or null). |

### Forecast

The output of the forecast engine for one power plant.

| Field | Description |
|---|---|
| `power_plant_id` | The power plant the forecast is for. |
| `generated_at` | When the forecast was produced. |
| `weather_issued_at` | `issued_at` of the weather forecast used. |
| `steps` | List of Simulation States, one per time step, including each profile's `running` decision and its power draw. |
| `events` | Notable events, e.g. `soc_below_minimum` (SOC drops below a profile's minimum), `battery_empty` (SOC reaches the battery reserve), `profile_blocked` (a profile wanted to run but a higher priority load won), `curtailment` (surplus PV is being wasted). Each event has a time, type, affected profile (if any) and message. |

## Configuration

The app can be configured with multiple power plants. Power plants are independent: they do
not share batteries, loads or forecasts.

### Power Plant

| Setting | Description |
|---|---|
| `name` | Display name. |
| `latitude`, `longitude` | Location of the solar arrays. |
| `time_zone` | IANA time zone (e.g. `America/Denver`). Derived from latitude and longitude by default. Used for load profile hours and daylight saving changes. |
| `inverter_plugins` | One or more inverter plugin instances, each with its configuration (including any API keys). |
| `weather_plugin` | The weather plugin instance and its configuration. |
| `arrays` | One or more solar arrays (see below). |
| `battery` | Battery bank configuration (see below). |
| `inverter` | Inverter configuration (see below). |
| `system_losses` | Combined wiring, soiling, mismatch and connection losses. Default 14%. |
| `load_profiles` | The load profiles for this power plant. |
| `alert_rules` | Which alert types are sent for this power plant and through which alert plugin instances (see [Alerts](#alerts)). |

### Array

| Setting | Unit | Description |
|---|---|---|
| `name` | | Display name. |
| `capacity` | W | Installed DC capacity (sum of the panel nameplate ratings). |
| `azimuth` | degrees | Direction the panels face: 0 = south, -90 = east, 90 = west, ±180 = north. |
| `tilt` | degrees | Angle from horizontal: 0 = flat, 90 = vertical. |
| `temperature_coefficient` | %/°C | Power temperature coefficient of the panels. Default -0.4. |
| `charge_controller_limit` | W, optional | Maximum power the charge controller / MPPT for this array can deliver. Production above this is clipped. |
| `horizon` | optional | List of (azimuth, elevation) points describing obstructions such as hills or trees. Direct irradiance is ignored when the sun is below the horizon line. |

Example: 1000 W facing east (`azimuth: -90`) at a 16° tilt.

### Battery

| Setting | Unit | Description |
|---|---|---|
| `capacity` | Wh | Nominal battery bank capacity. |
| `reserve` | % | State of charge below which the inverter shuts down or the battery must not be discharged. The battery is considered empty at this level. |
| `max_charge_power` | W | Maximum charge power. |
| `max_discharge_power` | W | Maximum discharge power. |
| `round_trip_efficiency` | % | Default 90% for lithium, 80% for lead-acid. |

### Inverter

| Setting | Unit | Description |
|---|---|---|
| `max_output_power` | W | Maximum continuous AC output. Total load can never exceed this. |
| `idle_power` | W | Inverter self-consumption, added to every time step. |

## PV Production Model

Solar production is predicted per array and summed, using a PVWatts-style model implemented
in Go:

1. **Solar position.** Compute the sun's zenith and azimuth from latitude, longitude and time
   (NREL SPA or an equivalent algorithm). Solar position is computed by the engine and is not
   part of the Weather Snapshot.
2. **Plane-of-array irradiance.** Transpose GHI, DNI and DHI onto each array's tilt and
   azimuth (Hay-Davies or Perez model), including ground-reflected light from `albedo`. Skip
   this step if the weather plugin supplied `poa_irradiance`.
3. **Shading and snow.** Remove direct irradiance when the sun is behind the `horizon`.
   Treat production as zero while `snow_depth` indicates the panels are covered (snow
   shedding heuristic based on tilt and temperature).
4. **Cell temperature.** Estimate panel temperature from POA irradiance, air temperature and
   wind speed (Faiman or SAPM model).
5. **DC power.** `capacity × (POA / 1000) × (1 + temperature_coefficient × (T_cell − 25))`.
6. **Losses and limits.** Apply `system_losses`, then clip at `charge_controller_limit`.

### Calibration

Measured `pv_power` from Power Plant Snapshots is compared with the model's prediction for
the same periods to compute a correction factor per power plant. Calibration must exclude
curtailed periods (see below), periods with snow, and periods where the inverter was offline.

### Curtailment

When the battery is full and loads are low, the charge controller throttles the panels, so
measured `pv_power` is lower than what the panels could produce. A snapshot is treated as
curtailed if the inverter reports `curtailed: true`, or if `state_of_charge` ≥ 98% and
`pv_power` is significantly below the model's `pv_potential`. Curtailed snapshots are
excluded from calibration and base load learning, and curtailment in the forecast is
reported as an event because it represents energy that a load could have used.

## Base Load

Base load is the power drawn by loads that are always on and are not modeled as load profiles
(refrigerators, routers, pumps). It is learned from history:

`base_load = load_power − power of load profiles that were running`

Inverter idle power is not subtracted: inverters report `load_power` without their own
consumption, and the forecast engine adds `idle_power` separately. Only profiles with a load
controller are subtracted, because their on/off history is known. Loads from profiles without
a controller end up in the learned base load.

The learned value is averaged by hour of day over a trailing window (default 14 days). Until
enough history exists, a user-configured constant base load is used.

A plant can instead be given a **daily base-load budget** in kWh. The budget is split across
the 24 local hours either evenly or in proportion to the historic base-load pattern for each
hour. For example, 10 kWh with all historical draw in 09:00–10:00 and 13:00–14:00 gives
5,000 W in each of those hours. A base-load built-in profile still takes precedence.

## Forecast Engine

The forecast engine runs a time-stepped simulation for each power plant over the forecast
horizon (default 7 days). The step size is configurable (default 1 hour, matching typical
weather forecast resolution). The engine re-runs whenever new Power Plant Snapshots or
Weather Snapshots arrive.

For each time step:

1. Look up the newest Weather Snapshot covering the step.
2. Predict `pv_potential` with the PV production model.
3. Predict `base_load`.
4. Evaluate load profiles in priority order, highest priority first (see
   [Scheduling](#scheduling)).
5. Update the battery:
   - Net power = PV − base load − running profiles − inverter idle power.
   - Positive net power charges the battery, up to `max_charge_power` and 100% SOC. Any
     remaining surplus is curtailed (`pv_power` < `pv_potential`).
   - Negative net power discharges the battery, applying round-trip efficiency, down to
     `reserve`.
   - If the battery reaches `reserve`, emit a `battery_empty` event.
6. Record the Simulation State and any events, then carry the state into the next step.

The first step starts from the most recent Power Plant Snapshot. If the latest snapshot is
too old (default: older than 15 minutes), the forecast is marked as stale in the UI.

### Scheduling

Load scheduling is greedy and priority-based: **the highest priority load wins.** There is no
dynamic load allocation, lookahead or optimization; the engine does not delay a load now
because it predicts more sun later.

At each step, profiles are allocated power in two passes:

1. **Running non-flexible profiles.** A non-flexible profile that was running in the previous
   step keeps running and keeps its power, even if a higher priority profile wants it. It
   stops only when one of these happens:
   - The profile's allowed hours end.
   - `energy_today` reaches the profile's `max_energy`.
   - `state_of_charge` drops below the profile's `min_state_of_charge`.
   - Its power expression returns 0 (the load has finished).
2. **All other profiles**, from highest to lowest priority. A profile runs if all of the
   following are true:
   - The step falls within the profile's allowed hours (local time).
   - Its power expression returns more than 0 for this step (the load has demand).
   - `state_of_charge` is at or above the profile's `min_state_of_charge`.
   - `energy_today` is below the profile's `max_energy` (if set).
   - Adding the power from its expression would not exceed the inverter's `max_output_power` or the
     battery's `max_discharge_power`, after accounting for PV and the profiles already
     running.

Flexible profiles get no protection: a flexible profile that ran in the previous step can be
stopped when a higher priority profile needs its power.

If a profile cannot run because other profiles took the available power, a `profile_blocked`
event is emitted.

## Alerts

Alerts notify the user about forecast events and system problems through alert plugins.
Alerts are also always shown in the UI, whether or not any alert plugin is configured.

### Alert Types

| Type | Default severity | Raised when |
|---|---|---|
| `battery_empty` | critical | The forecast predicts the battery will reach its `reserve`. |
| `soc_below_minimum` | warning | The forecast predicts SOC will drop below a profile's `min_state_of_charge`, so the profile will not be able to run. |
| `profile_blocked` | info | The forecast predicts a profile will be blocked by other profiles. |
| `curtailment` | info | The forecast predicts significant surplus PV that no load will use. |
| `stale_data` | warning | No new Power Plant Snapshot or Weather Snapshot has been received within the expected interval. |
| `plugin_error` | warning | A plugin call fails repeatedly, a plugin fails to load, or a plugin instance is disabled. |

### Alert Rules

Each power plant has a list of alert rules. A rule selects one or more alert types, an
optional minimum severity, an optional lead time (e.g. only alert on a `battery_empty` event
predicted within the next 48 hours) and the alert plugin instances to send to. By default,
`critical` and `warning` alerts are sent to every configured alert plugin instance.

### De-duplication

The forecast is re-run every time new data arrives, so the same predicted event appears in
many forecasts. To avoid repeated notifications:

- An alert is identified by its power plant, type, profile (if any) and the local day of the
  event.
- An alert is sent once when it first becomes active. It is not sent again while it stays
  active, even if the predicted event time moves.
- An alert becomes `resolved` when a newer forecast no longer contains the event (or the
  system problem clears). A resolved notification is sent for `warning` and `critical`
  alerts.
- If a resolved alert becomes active again, it is sent again, at most once per hour per
  alert (configurable).

## Plugins

Plugins are written in JavaScript and run in the Go core via Goja. Each plugin exports a
manifest declaring its `name`, `version`, `type` (`inverter`, `weather`, `load_controller` or
`alert`) and a JSONSchema `config_schema` describing its configuration options.

A plugin is a directory containing an `index.js` entry point. The same plugin can be configured
multiple times as separate *plugin instances* (e.g. two inverter instances with different API
keys).

### Plugin Installation

- **Bundled plugins.** Default plugins are bundled into the server binary with Go file
  embedding (`embed.FS`).
- **First run.** On first run, the bundled plugins are copied to the plugin directory on the
  filesystem (configurable, default `<data dir>/plugins`).
- **App updates.** On every startup, each bundled plugin's manifest `version` is compared with
  the installed copy. If the bundled version is newer (or the plugin is missing), the installed
  copy is replaced with the bundled one. Bundled plugins are owned by the app: local edits to
  them are overwritten on update, so the previous copy is moved to
  `<data dir>/plugins.backup/<name>-<version>/` before it is replaced. To customize a bundled
  plugin, copy it to a new directory with a different `name`.
- **Additional plugins.** Users add plugins by copying a plugin directory into the plugin
  directory.
- **Hot reloading.** The server watches the plugin directory (e.g. with `fsnotify`) and
  loads new or changed plugins without a restart:
  - A new plugin becomes available for configuration in the UI.
  - A changed plugin is reloaded; existing plugin instances use the new code on their next
    call. If the new version fails to load (syntax error, invalid manifest), the error is
    logged and shown in the UI, and the previously loaded version is kept.
  - A removed plugin is unloaded and its instances are disabled and flagged in the UI. Their
    configuration is kept in case the plugin is restored.
  - If a new version's `config_schema` no longer validates an instance's existing
    configuration, the instance is disabled and flagged in the UI until it is reconfigured.

### Plugin Runtime

Goja does not provide networking, timers or an event loop, so the core exposes a host API to
plugins:

- `http.fetch(request)`: synchronous HTTP requests.
- `secrets.get(name)`: read secrets (e.g. API keys) from the plugin's configuration.
  Secrets are encrypted at rest and never returned to the UI after being saved.
- `log.info / log.warn / log.error`: write to the application log.

Plugins have no filesystem access. Each plugin call runs with a timeout (default 30 seconds)
and is interrupted if it exceeds it.

### Inverter Plugin

Reads data from an inverter, either from a cloud API or the local network.

`fetch(config, { from, to }) → PowerPlantSnapshot[]`

Called by the scheduler every polling interval (default 1 minute).

### Weather Plugin

Reports observed and forecast weather.

`fetch(config, { latitude, longitude, from, to, arrays }) → WeatherSnapshot[]`

`arrays` contains each array's id, tilt and azimuth so that plugins for providers that
calculate plane-of-array irradiance can return `poa_irradiance`. Called by the scheduler
every polling interval (default 1 hour).

### Load Controller Plugin

Switches a real load on or off to match the state of a load profile, for example through a
smart plug, an EV charger API or Home Assistant. A load profile may optionally be linked to
one load controller plugin instance.

`apply(config, { profile, running, power }) → void`
Called when the forecast engine's decision for the *current* time step changes the profile's
`running` state.

`read(config) → { running, power }` (optional)
Reports the actual state of the load. Used to detect when the load was switched manually and
to improve base load learning.

If `apply` fails, the error is logged, shown in the UI and raises a `plugin_error` alert. The
plugin is responsible for the load's safe state if the app becomes unreachable.

### Alert Plugin

Delivers alerts to the user, for example by email, push notification service or chat message.

`send(config, alert) → void`

`alert` contains:

| Field | Description |
|---|---|
| `id` | Unique id of the alert. |
| `type` | Alert type (see [Alerts](#alerts)). |
| `severity` | `info`, `warning` or `critical`. |
| `state` | `active` when the alert is raised, `resolved` when the condition clears. |
| `power_plant` | Id and name of the power plant. |
| `event_time` | When the event happens or is predicted to happen (UTC), if applicable. |
| `profile` | Id and name of the affected load profile, if applicable. |
| `title` | Short human-readable summary. |
| `message` | Longer human-readable description. |
| `url` | Link to the relevant view in the UI. |

If `send` fails, it is retried with backoff (default 3 attempts). Failures are logged and shown
in the UI; they do not raise further alerts.

## Load Profiles

A load profile describes when a load is allowed to run and how much power it draws. Load
profiles are evaluated against a Simulation State at every time step of the forecast.

Each load profile defines:

| Setting | Description |
|---|---|
| `name` | Display name. |
| `hours` | Local time windows when the load may run (e.g. 10:00–16:00). |
| `power_expression` | An expr expression estimating the average power (W) the load draws over each time window. A constant such as `3500` is fine (see [Expressions](#expressions)). |
| `max_energy` | Optional upper bound on energy delivered per period, in Wh. The period is currently always one day, resetting at local midnight. |
| `flexible` | `true` if the load can be paused and resumed between time steps without harm (e.g. charging a car). Non-flexible loads (e.g. a washing machine cycle) are not interrupted by higher priority loads once started (see [Scheduling](#scheduling)). |
| `priority` | Higher priority loads win when there is not enough power for all loads. |
| `min_state_of_charge` | The load will not run if the state of charge is below this value. |
| `load_controller` | Optional load controller plugin instance used to switch the real load. |
| `config` | Optional values the power expression reads as `cfg` (e.g. heater wattage), described by a JSON Schema so the UI can render a form. |

`max_energy` is always measured per day for now. The configuration should be stored so that a
period can be added later without migrating existing profiles, for example
`max_energy: { amount: 20000, period: "day" }`, where `day` is the only supported period today.
Custom time windows (e.g. per allowed-hours window or per week) may be added later.

### Expressions

Each profile's power is an [expr](https://github.com/expr-lang/expr) expression. It's
evaluated for every forecast time window, and returns an estimate of the **average power in
W** the load would use over that window. Returning `0` means the load has no demand in that
window.

Expressions are never templated. Values reach them through two variables:

- `cfg`: the profile's configuration (e.g. `cfg.heater_power_w`).
- `data`: the Simulation State for the time window (e.g. `data.weather.temperature`,
  `data.surplus_power`, `data.state_of_charge`).

The helper `duty(power_w, minutes)` turns "draws X W for N minutes of this window" into
average power. For example, a heater that runs 2 kW for 30 minutes when it's 10 °C, and 3 kW
continuously when it's colder, with `cfg = { "off_above_c": 15, "heater_power_w": 2000,
"cold_power_w": 3000 }`:

```
data.weather.temperature >= cfg.off_above_c ? 0
  : data.weather.temperature >= 10 ? duty(cfg.heater_power_w, 30)
  : duty(cfg.cold_power_w, 60)
```

Templates ship an expression plus a config schema; creating a profile from a template only
fills in `cfg`, so tuning a profile means editing its config, not its expression.

The scheduling rules (hours, minimum state of charge, maximum energy, priority, inverter and
battery limits) are checked by the forecast engine. They decide **whether** the load may draw
that power; the expression decides **how much**.

Expr is used rather than JavaScript because load profiles are evaluated thousands of times per
forecast and must be fast and safe: expr cannot make network calls and is not Turing complete,
so a load profile can never hang, block on I/O or have side effects. Anything that needs I/O
belongs in a plugin.

### Configurable Profiles

Load profiles can be created from templates with their own JSONSchema configuration. For
example, an EV charging template asks for the charger's power and the daily energy needed, and
produces a flexible profile.

### Built-in Profiles

Built-in profiles are load profiles whose behaviour is written in Go and shipped with the app.
Unlike templates, they stay linked to their code: the forecast engine asks them for their
power at every step. Each built-in lives in its own file in `internal/profile/builtin/`.

The first built-in is **Constant base load**. It's an always-on load with a fixed power, and
it replaces the learned base load for the power plant. More built-ins will be added later.

## Storage and Scheduling

- Snapshots, configuration and forecasts are stored in SQLite.
- When a power plant has no snapshot history, its inverter plugins are asked for up to the
  previous week of data and the results are stored as plant history. Multiple inverters are
  combined into hourly plant snapshots. Backfilled hours participate in base-load learning,
  PV calibration and forecast accuracy.
- Inverter plugins are polled every minute and weather plugins every hour (both configurable
  per power plant).
- Raw Power Plant Snapshots are kept for 90 days and hourly aggregates are kept indefinitely.
- Weather forecasts are kept with their `issued_at` time so forecast accuracy can be measured
  against observations.
- Plugin secrets are encrypted at rest.
- Alerts and their state (active, resolved, last sent) are stored so de-duplication survives
  restarts.
- All data (database, plugin directory, encryption key) lives under a single configurable
  data directory.

## Packaging and Deployment

Solar View ships as a single Go binary. **All static files are bundled into the binary** with
Go file embedding (`embed.FS`). Nothing is loaded from the filesystem at runtime except the
data directory. This includes:

- The built Vue.js UI (HTML, JavaScript, CSS, fonts, images), served directly by the Go web
  server.
- The default plugins.
- Database migrations.
- Default configuration and load profile templates.

The Vue.js app is built first (e.g. `vite build`), and its output directory is embedded by
the Go build. A release build therefore needs both the Node.js and Go toolchains, but running
the app needs only the binary and a writable data directory.

## Users and Authentication

Solar View is a self-hosted, single-user application.

- There is one user account. Its password is set during first-run setup.
- The user owns all power plants and plugin instances; there are no per-object permissions.
- The UI and API require a login (session cookie) because the app holds API keys and can
  switch real loads, and is often reachable from the local network.

## Out of Scope

- Backup power sources such as generators or grid charging.
- Dynamic load allocation, lookahead scheduling or optimization (see [Scheduling](#scheduling)).
- Multiple users, roles or sharing.
- `max_energy` periods other than one day (planned for later).
- A plugin registry or installing plugins from the UI.

## Implementation

The implementation spec is in [`docs/spec/`](docs/spec/00-overview.md). It covers the
repository layout, build order, database schema, exact algorithms and the HTTP API. Build with
`make build` (Go only) or `make release` (UI + Go). Run tests with `make test`.

## Technologies

- Golang: the core web service is implemented in Golang. All static files (the UI, default
  plugins, migrations, templates) are bundled into the binary with Go file embedding (`embed`)
- Goja (https://github.com/dop251/goja): plugins are written in JavaScript and run via Goja
- fsnotify (https://github.com/fsnotify/fsnotify): watches the plugin directory so plugins
  can be added or updated without a restart
- Expr (https://github.com/expr-lang/expr): load profiles are evaluated via expr expressions
- Vue.js (https://vuejs.org/): the UI is written in Vue.js, built to static files and embedded
  in the Go binary
- JSONSchema (https://json-schema.org/): configuration options for load profiles and plugins
  are defined via JSONSchema objects
- SQLite + GORM (https://gorm.io): storage for snapshots, configuration and forecasts, accessed
  only through the GORM ORM with a pure-Go SQLite driver (no cgo)

## UI

The following views need to be supported:

- First-run setup (set the password) and login
- Create, edit and delete a power plant, including its arrays, battery and inverter settings
- Browse a list of power plants
- Browse installed plugins, including load errors and disabled instances
- Configure plugin instances (inverter, weather, load controller and alert) for a power plant
- Configure alert rules for a power plant
- View active and past alerts
- Add, edit, reorder (priority) and delete load profiles for a power plant
- View the current state and the predicted power production, usage and state of charge for
  the upcoming week, including forecast events
- View historical data, with a manual button to load up to a week of history from the
  plant's plugins
- View predicted vs. actual production, to show forecast accuracy

## Open Questions

None at the moment.
