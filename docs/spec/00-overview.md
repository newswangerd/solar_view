# Solar View Implementation Spec: Overview

This spec tells you exactly how to build Solar View. `system-overview.md` describes *what* the
system does: its concepts, data flow and behaviour. The numbered files describe *how* to build
it. If `system-overview.md` and a numbered file disagree, the numbered file wins. If
something is not specified here, choose the simplest option and add a `// DECISION:` comment
explaining what you chose.

## Spec files

| File | Contents |
|---|---|
| `system-overview.md` | **Read first.** Concepts, terminology, architecture, models, forecast engine, plugins, load profiles, scope |
| `00-overview.md` | Conventions, repository layout, dependencies, build order |
| `01-runtime.md` | Configuration, data directory, startup and shutdown, packaging, auth, secrets |
| `02-data.md` | Domain types, validation rules, database schema, retention |
| `03-plugins.md` | Plugin format, runtime, host API, loading, hot reload, bundled plugins |
| `04-ingestion.md` | Polling, snapshot aggregation, hourly rollups, weather storage |
| `05-pv-model.md` | Solar position, irradiance, PV power, snow, calibration, curtailment |
| `06-forecast.md` | Forecast engine, load profiles, scheduling, base load, events |
| `07-alerts-control.md` | Alert manager, rules, de-duplication, delivery, load controllers |
| `08-api.md` | HTTP API |
| `09-ui.md` | Vue.js UI |
| `10-testing.md` | Required tests and acceptance checks |

## Conventions (apply everywhere)

- **Units in names.** Every numeric field that has a unit carries it in its name. Go:
  `CapacityW`, `CapacityWh`, `ReservePct`, `AzimuthDeg`. JSON: `capacity_w`, `capacity_wh`,
  `reserve_pct`, `azimuth_deg`. This intentionally differs from the shorter names in `system-overview.md`.
- **Power vs energy.** `W` means power and `Wh` means energy. Energy = power × hours.
- **Time.**
  - In Go, use `time.Time` in UTC everywhere. Convert to local time only with
    `t.In(plant.Location())`.
  - In the database, store time as `INTEGER` Unix **milliseconds**.
  - In JSON, use RFC 3339 strings in UTC (`2026-12-08T14:00:00Z`).
  - A *local day* is a `YYYY-MM-DD` string in the plant's time zone.
- **Percentages** are 0–100, not 0–1.
- **IDs** are 32-character lowercase hex strings from 16 random bytes (`model.NewID()`).
- **Errors.** Wrap with `fmt.Errorf("doing x: %w", err)`. Never `panic` outside `main` and
  tests.
- **Logging.** Use `log/slog` with the default JSON handler. Every log line about a plant or
  plugin instance includes `plant_id` / `instance_id` attributes.
- **Context.** Every function that does I/O takes `ctx context.Context` as its first argument.
- **No global state** except the `slog` default logger. Pass dependencies explicitly through
  struct fields, wired in `internal/app`.
- **Pure core.** `internal/solar`, `internal/profile` and the engine side of `internal/forecast`
  (`engine.go`, `events.go`, `scenario.go`) must not import
  `internal/store`, `net/http` or anything else that does I/O. They take plain inputs and
  return plain outputs so they are easy to test.
- **Floating point.** Use `float64`. Clamp values that physically cannot be negative
  (power, irradiance, energy) with `math.Max(0, x)`.

## Repository layout

```
solar_view/
├── README.md                     Human-readable introduction: features, getting started
├── Makefile                      build / test / dev targets (see 01-runtime.md)
├── go.mod, go.sum                module "solarview"
├── cmd/solarview/main.go         entry point: parse config, run app
├── internal/
│   ├── app/                      wiring: builds every component, starts/stops them
│   ├── config/                   command-line flags + environment variables
│   ├── model/                    domain types shared by all packages, plus validation
│   ├── store/                    GORM data access; records.go = schema, migrations.go = AutoMigrate + explicit migrations
│   ├── secrets/                  AES-GCM encryption of plugin secrets
│   ├── auth/                     password hashing, sessions
│   ├── tz/                       latitude/longitude → IANA time zone
│   ├── plugin/                   plugin loader, registry, watcher, runtime, host API, installer
│   ├── ingest/                   polling scheduler, snapshot aggregation, hourly rollups, retention
│   ├── solar/                    solar position, irradiance, PV power model, snow (pure)
│   ├── profile/                  load profile rules, hours windows, expr power expressions, templates (pure)
│   │   └── builtin/              built-in profiles written in Go (one file per built-in)
│   ├── forecast/                 forecast engine (pure) + runner (loads data, saves results)
│   ├── baseload/                 base load learning
│   ├── calibration/              PV calibration factor + curtailment inference
│   ├── alert/                    alert manager, rules, de-duplication, delivery
│   ├── control/                  load controller application + manual override detection
│   └── api/                      HTTP server, routes, handlers, SPA serving
├── plugins/                      bundled plugins (embedded into the binary)
│   ├── embed.go                  package plugins; //go:embed all:*
│   ├── open-meteo/index.js
│   ├── demo-inverter/index.js
│   ├── webhook-alert/index.js
│   └── http-switch/index.js
├── web/                          Vue.js UI (Vite project)
│   ├── embed.go                  package web; //go:embed all:dist
│   └── dist/                     build output (only .gitkeep is committed)
└── docs/spec/                    this spec (start with system-overview.md)
```

### Package dependency rules

Arrows mean "may import". Never create a cycle.

```
cmd → app → everything below
api → {store, auth, secrets, plugin, forecast, ingest, alert, control, baseload, profile, tz, model}
ingest → {store, plugin, model}
forecast (runner.go) → {store, baseload, solar, profile, profile/builtin, model}
forecast (engine.go, scenario.go) → {solar, profile, profile/builtin, model}  ← pure, no store
alert → {store, plugin, model}
control → {store, plugin, model}
baseload, calibration → {store, solar, model}
plugin → {store, secrets, model}
store → {model}
solar, profile → {model}
profile/builtin → {profile, model}
model → (standard library only)
```

Where a package needs to call "up" the graph, it declares a small interface and `app` wires
in the concrete type. The boilerplate already does this:

| Interface | Declared in | Implemented by |
|---|---|---|
| `forecast.AlertProcessor` | forecast | `*alert.Manager` |
| `forecast.Controller` | forecast | `*control.Controller` |
| `ingest.Triggerer`, `control.Triggerer` | ingest, control | `*forecast.Runner` |
| `ingest.ControllerPoller` | ingest | `*control.Controller` |
| `ingest.StaleAlerter` | ingest | `*alert.Manager` |
| `ingest.Calibrator` | ingest | `*calibration.Calibrator` |
| `plugin.AlertRaiser` | plugin | `*alert.Manager` |
| `alert.Sender` | alert | `*plugin.Host` |

## Boilerplate status

The boilerplate compiles, passes `go vet`, and runs. Every unfinished piece is marked
`TODO(Mn)` with the milestone that implements it. Use `grep -rn "TODO(M" internal plugins` to
list them. Store methods that aren't built yet return `errNotImplemented`, and API routes
that aren't built yet return 501 `not_implemented`.

**Already implemented:**
- `internal/config` (with tests)
- Store `Open` with GORM, every table as a record type, AutoMigrate + the explicit
  migration runner (with tests, including cascade deletes)
- The built-in profile registry and the `constant-base-load` built-in (with tests)
- `secrets.Box` Encrypt/Decrypt + key file handling
- Password hashing and token helpers in `auth`
- `tz.Lookup`
- `plugin.ValidateManifest`, `CompileSchema`, `CompareVersions`
- `profile.CompilePower`/`Eval`/`CheckPower`, `NewEnv` (`cfg` + `data`), the `duty()` helper and preview samples (with tests)
- Template loading
- `forecast.WeatherAt`
- Runner trigger/coalescing loop
- Base load cache (default values only)
- Scheduler job lifecycle
- API middleware, health, SPA serving (with tests)
- App wiring and graceful shutdown
- The four bundled plugin scripts (written to the spec, but untested until the runtime
  exists in M3)

When you implement a `TODO`, delete the comment. Don't change exported signatures in the
boilerplate unless the spec requires it. If you must, update every caller and this spec in
the same change.

## Dependencies

Use exactly these modules. Don't add others without a `// DECISION:` comment.

| Module | Purpose |
|---|---|
| `github.com/dop251/goja` | JavaScript runtime for plugins |
| `github.com/expr-lang/expr` | Load profile power expressions |
| `github.com/fsnotify/fsnotify` | Watching the plugin directory |
| `gorm.io/gorm` | ORM for all database access |
| `github.com/glebarez/sqlite` | Pure-Go SQLite driver for GORM, built on `modernc.org/sqlite`. No cgo, so the binary stays static. **Do not** use `gorm.io/driver/sqlite`: it needs cgo. |
| `github.com/santhosh-tekuri/jsonschema/v6` | Validating plugin config against `config_schema` |
| `golang.org/x/crypto` | `bcrypt` for the password hash |
| `github.com/ringsaturn/tzf` | Latitude/longitude → time zone |

From the standard library you'll also need: `embed`, `time/tzdata` (blank import in `main.go`
so time zones work without OS tzdata), `net/http` (Go 1.22+ pattern routing; no router
library), `log/slog`, `crypto/aes`, `crypto/cipher`, `crypto/rand`, `crypto/sha256`.

UI dependencies are listed in `09-ui.md`.

## Build order (milestones)

Build in this order. Each milestone must compile, pass `go vet ./...` and `go test ./...`, and
meet its acceptance check before you start the next one.

| # | Milestone | Acceptance check |
|---|---|---|
| M1 | Config, data directory, GORM store with AutoMigrate, HTTP server with `/api/health`, SPA serving from embed | `make build && ./bin/solarview --data-dir /tmp/sv` serves `/api/health` → `{"status":"ok"}` and creates `/tmp/sv/solarview.db` |
| M2 | Auth: setup, login, logout, session middleware | Every `/api/*` route except health, session, setup and login returns 401 without a cookie |
| M3 | Secrets, plugin loader, registry, runtime + host API, bundled install/update, watcher | Bundled plugins appear in `GET /api/plugins`. Editing `<data>/plugins/demo-inverter/index.js` changes the reported version within 2 s, with no restart |
| M4 | Plugin instance CRUD, power plant CRUD, load profile CRUD, time zone lookup, validation | Can create a plant with the demo inverter and Open-Meteo through the API. Invalid input returns 400 with field errors |
| M5 | Ingestion: inverter and weather polling, plant aggregation, hourly rollups, retention | After 3 minutes with the demo inverter, `plant_snapshots` has ≥ 2 rows and `weather_snapshots` has rows |
| M6 | `internal/solar` (position, decomposition, transposition, cell temperature, PV, snow) | All tests in `10-testing.md` § solar pass |
| M7 | `internal/profile` + `internal/forecast` engine + runner + base load (default constant only) | Engine scenario tests pass. `GET /api/power-plants/{id}/forecast` returns 168 steps |
| M8 | Alerts: manager, rules, de-duplication, delivery via webhook-alert | Scenario: forced `battery_empty` sends exactly one webhook, and a later forecast without it sends one resolved webhook |
| M9 | Load controllers: apply, read, manual override | http-switch test against an `httptest` server receives on/off calls when decisions change |
| M10 | Base load learning, calibration, curtailment inference, accuracy endpoint | Tests in `10-testing.md` § baseload/calibration pass |
| M11 | Vue UI (all views in `09-ui.md`) | Manual walkthrough of every view listed in `09-ui.md` works against the demo inverter |
| M12 | Release packaging: `make release` builds one binary with UI and plugins embedded | Binary copied to an empty directory runs and serves the UI |
