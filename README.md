# Solar View

**Know what your off-grid solar system can power this week, before the weather decides for you.**

Solar View is a self-hosted web app for people who live with off-grid solar. It watches your
inverter and battery, reads the weather forecast for your location, and predicts hour by hour,
for the next seven days, how much sun you'll get, how full your battery will be, and which of
your loads you can afford to run.

![Weekly forecast](docs/screenshots/weekly_forecast.png)

> **Disclaimer:** I plan to make this production-ready, since I'll use it for my own off-grid
> system. For now, though, the repo is an exercise in learning agentic engineering, so don't
> expect it to be stable in the short term.

## What it does

- **Forecasts your week.** It combines weather forecasts with your panels' size, direction and
  tilt to predict solar production, then simulates your battery's state of charge.
- **Plans your loads.** You describe the things you want to run, such as an EV charger, water
  heater, washing machine or space heater: when each one is allowed to run, how much power it
  needs, and how important it is. Solar View works out when each one can run, and warns you
  when something won't fit.
- **Answers "what if?"** Save one-off scenarios, such as "hot tub tonight", "dryer this
  afternoon" or "charge the car by 50 kWh". Simulate one to see whether your battery will last
  the week and when the car will be full, then activate it to add it to the plan.
- **Switches loads for you (optional).** A load can be linked to a smart plug, relay or home
  automation URL, so it's turned on and off to match the plan.
- **Warns you early.** You get alerts when the battery is predicted to run empty, when a load
  will be blocked, when surplus sun is going to waste, or when data stops arriving. Alerts appear
  in the app, and can also be sent to a webhook.
- **Learns your home.** It learns your always-on "base load" from history, and calibrates the
  solar model against what your panels actually produced. You can compare predictions against reality
  on the accuracy page.
- **Handles more than one system.** One installation can manage several independent power plants,
  for example a house and a cabin.

## How it works

```
 Inverter ──► measured power & battery ──┐
                                         ├──► forecast engine ──► weekly plan ──► dashboard
 Weather  ──► observed & forecast sun ───┘                │
                                                          ├──► load switches
                                                          └──► alerts
```

Every time new data arrives, Solar View re-runs a simulation of the coming week, starting from
your battery's current state of charge. At each hour it predicts solar output, then turns on loads
in priority order as long as there's enough power and battery. It doesn't try to be
clever. More important loads go first, a load that shouldn't be interrupted (like a
washing machine cycle) is allowed to finish, and it never delays a load today because tomorrow
looks sunnier. That keeps its decisions predictable and easy to understand.

Inverters, weather services, load switches and alert channels are all **plugins**: small
JavaScript files that you can add or edit without restarting the app. Plugins for cloud
services that use OAuth sign-in get a **Connect** button: Solar View handles the sign-in and
keeps the access tokens refreshed and encrypted.

| Bundled plugin | Type | What it's for |
|---|---|---|
| `open-meteo` | Weather | Free forecasts from [open-meteo.com](https://open-meteo.com). No API key needed. |
| `deye` | Inverter | Deye inverters via Deye Cloud ([setup guide](plugins/deye/README.md)) |
| `demo-inverter` | Inverter | Simulated data for trying Solar View without hardware |
| `http-switch` | Load controller | Calls on/off URLs: smart plugs, relays, home automation |
| `webhook-alert` | Alert | Sends alerts as JSON to any HTTP endpoint |

## Getting started

Solar View is a single binary that keeps all of its data in one directory.

**Build it** (needs [Go](https://go.dev) and [Node.js](https://nodejs.org)):

```sh
make release          # builds the UI and bin/solarview
```

**Run it:**

```sh
./bin/solarview --data-dir ./data
```

Then open <http://localhost:8080>.

**Set it up in the browser:**

1. Choose a password. Solar View has a single user account.
2. Under **Plugin instances**, add a weather source (`open-meteo`) and an inverter (`deye`, or
   `demo-inverter` to try it out).
3. Under **Power plants**, add your system: its location, solar arrays (size, direction and tilt),
   battery and inverter limits. Then pick the plugin instances you just created.
   - If your inverter keeps history, use the button on the **History** page to load the past
     week. That way base-load learning and calibration don't have to start from scratch.
4. Add **load profiles** for the things you want to plan around. Templates are included for EV
   charging, water heaters, washing machines and space heaters.

**Options:**

| Flag | Environment variable | Default | Meaning |
|---|---|---|---|
| `--listen` | `SOLARVIEW_LISTEN` | `:8080` | Address to serve on |
| `--data-dir` | `SOLARVIEW_DATA_DIR` | `./data` | Where the database, plugins and encryption key are kept |
| `--plugin-dir` | `SOLARVIEW_PLUGIN_DIR` | `<data-dir>/plugins` | Where plugins are loaded from |
| `--log-level` | `SOLARVIEW_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

To back up Solar View, back up the data directory. Keep its `secret.key` file safe: without it,
the stored API keys and passwords can't be decrypted.

## Good to know

- **Single user and self-hosted.** The app requires a login, because it stores API keys and can
  switch real loads.
- **Off-grid only, for now.** Generators, grid charging and other backup sources aren't modelled.
- **Simple scheduling on purpose.** Loads are planned greedily by priority. There's no optimizer
  and no lookahead.
- **Energy limits are per day.** A load can be capped at a daily energy amount. Other periods
  aren't supported yet.

## Guides

- [Writing load profiles](docs/guides/writing-load-profiles.md): every profile setting, how
  loads are scheduled, and power expressions with ready-to-use recipes.
- [Writing plugins](docs/guides/writing-plugins.md): connect your own inverter, weather
  source, smart switch or alert channel.

## For developers

| Document | What's in it |
|---|---|
| [`docs/spec/system-overview.md`](docs/spec/system-overview.md) | Concepts, data model, forecast engine, plugins and load profiles. **Start here.** |
| [`docs/spec/`](docs/spec/00-overview.md) | The full implementation spec: conventions, schema, algorithms, API and UI |
| [`AGENTS.md`](AGENTS.md) | Build/test commands, coding rules, and the ticket workflow used to develop this repo |
| [`tickets/`](tickets/README.md) | Work items, each with its plan, reviews and summary |
| [`CHANGELOG.md`](CHANGELOG.md) | What changed, one entry per ticket |

Common commands: `make check` (format, vet, tests, typecheck), `make dev` (run locally) and
`make ticket` (start a new ticket).
