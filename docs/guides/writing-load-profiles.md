# Writing load profiles

A **load profile** tells Solar View about something you want to run, such as a water heater,
EV charger, washing machine or space heater. It says when the load is allowed to run, how
much power it needs, and how important it is. Solar View uses your profiles to plan the
coming week hour by hour. It shows you which loads will fit, warns you when one won't, and
(optionally) switches the real device on and off.

This guide explains every setting, how Solar View decides what runs, and how to write
**power expressions** for loads whose power depends on the weather, the time or the battery.

> The exact rules are in [`docs/spec/06-forecast.md`](../spec/06-forecast.md) and
> [`docs/spec/02-data.md`](../spec/02-data.md). If this guide and the spec ever disagree, the
> spec is right.

## Contents

- [Three ways to create a profile](#three-ways-to-create-a-profile)
- [The settings](#the-settings)
- [How Solar View decides what runs](#how-solar-view-decides-what-runs)
- [Power expressions](#power-expressions)
- [Everything an expression can read](#everything-an-expression-can-read)
- [Recipes](#recipes)
- [Config values (`cfg`)](#config-values-cfg)
- [Built-in profiles](#built-in-profiles)
- [Checking your work](#checking-your-work)
- [Things to watch out for](#things-to-watch-out-for)

## Three ways to create a profile

Open your power plant and go to **Profiles**.

| Button | Use it when |
|---|---|
| **From template** | Your load is like one of the templates: EV charging, water heater, washing machine or space heater. You fill in a short form (charger power, energy per day, …) and get a ready-made profile you can adjust. **Start here if you can.** |
| **Add profile** | You want to write it yourself. For a simple load, enter a constant power in watts. For anything smarter, write a power expression. |
| **Add built-in** | You want a built-in behaviour. Today there is one: **Constant base load**, see [Built-in profiles](#built-in-profiles). |

## The settings

| Setting | What it means | Example |
|---|---|---|
| **Name** | Shown in the UI and in alerts. Must be unique within the plant. | `Water heater` |
| **Power** | How much power the load draws when it runs, in **watts**. Either a constant number or a [power expression](#power-expressions). | `2000` |
| **Allowed hours** | Local-time windows when the load may run. Leave empty for "any time". Up to 8 windows. A window whose end is before its start crosses midnight. | `10:00–16:00`, or `22:00–06:00` for overnight |
| **Max energy per day** | Optional. Once the load has used this many **watt-hours** today, it stops until local midnight. Use it for "heat 4 kWh of water a day" or "add 15 kWh to the car". | `4000` |
| **Flexible** | Tick it if the load can be paused and resumed at any time without harm, such as car charging or a water heater. Leave it unticked for loads that must finish once started, such as a washing machine cycle. | |
| **Min state of charge** | The load won't start (or continue) when the battery is below this percentage. | `70` |
| **Load controller** | Optional. A [load controller plugin](writing-plugins.md#load-controller-plugins) instance that switches the real device to match the plan. | `Garage smart plug` |
| **Enabled** | Untick to leave the profile out of the plan without deleting it. | |
| **Priority** | Set by the order of the list on the Profiles page: **higher in the list wins** when there isn't enough power for everything. Use the up/down buttons. New profiles are added at the **top**. | |

## How Solar View decides what runs

Every time new data arrives, Solar View simulates the coming week in steps (1 hour by
default; 15 or 30 minutes can be set per plant). At each step it goes through your profiles
**from the top of the list down** and decides, for each one, whether it runs.

A profile runs in a step when **all** of these are true:

1. The step is inside its **allowed hours**.
2. It hasn't reached its **max energy** for today.
3. Its **power** for this step is more than 0 (it actually wants to run).
4. The battery is at or above its **min state of charge**.
5. There's enough power left: adding this load doesn't push the inverter over its maximum
   output, or the battery over its maximum discharge, after counting the solar and the
   profiles above it.

**Non-flexible loads keep running.** Once a non-flexible profile has started, it keeps running
in the next steps even if a higher-priority profile would now like its power. Check 5 is
skipped for it. It still stops when its allowed hours end, it reaches its max energy, the
battery drops below its min state of charge, or its power becomes 0.

**No lookahead.** Solar View never holds a load back now because tomorrow looks sunnier. If a
load can run now, it runs now. This keeps the plan predictable: you can always see why
something happened.

**The schedule grid** on the dashboard shows the decision for every profile at every step. Hover over a
cell to see the reason:

| Colour | Reason | Meaning |
|---|---|---|
| Green | `running` | It runs |
| Dark green | `kept_running` | A non-flexible load that started earlier and continues |
| Orange | `blocked` | It wanted to run, but higher-priority loads took the power. You get a `profile_blocked` alert (info). |
| Red | `below_min_soc` | It wanted to run, but the battery is below its minimum. You get a `soc_below_minimum` alert (warning). |
| Grey | `outside_hours` | Outside its allowed hours |
| Light grey | `no_demand` | Its power was 0 for this step |
| Light grey | `energy_limit` | It has used its max energy for today |
| Purple | `expression_error` | Its power expression failed. Fix it. |

Note the order: allowed hours, energy limit and "power is 0" are checked **before** the battery
and power checks. A heater whose expression returns 0 on a warm afternoon shows `no_demand`
and never raises a "can't run" alert. You can use this on purpose; see
[Run only when the battery is nearly full](#run-only-when-the-battery-is-nearly-full).

## Power expressions

For most loads a constant is enough: type `2000` and you're done. A **power expression**
lets the power depend on the weather, the time, the battery or the load's own history.

The expression is evaluated for **every step** of the forecast and must return a number: the
**average power in watts** the load would draw over that step, *if it's allowed to run*.
Whether it actually runs is still decided by the scheduling rules above. In short, the
expression decides **how much** power the load needs, and the rules decide **whether** it
gets it.

- Return `0` (or less) to mean "no demand this step". Negative results are treated as 0.
- Average means energy ÷ time: a 2,000 W heater that runs for 30 minutes of a 60-minute step
  averages 1,000 W. The [`duty()`](#duty) helper does this sum for you.

To write one, open the profile form, switch **Power** from *Constant* to *Expression*, and
type it in. The form checks it as you type and shows a [preview](#checking-your-work).

### The language

Expressions use [expr](https://expr-lang.org/docs/language-definition), a small, safe
expression language that looks like most programming languages:

| You write | Meaning |
|---|---|
| `2000`, `1.5`, `2e3` | Numbers |
| `+ - * / %`, `^` or `**` | Arithmetic, power |
| `== != < <= > >=` | Comparisons |
| `and`, `or`, `not` (or `&&`, `\|\|`, `!`) | Logic |
| `condition ? a : b` | If–else |
| `x in [1, 2, 3]` | Is `x` one of these? |
| `min(a, b)`, `max(a, b)`, `abs(x)`, `round(x)`, `floor(x)`, `ceil(x)` | Functions |
| `let t = data.weather.temperature; t < 0 ? 3000 : 1000` | Name a value to reuse it |

Long expressions can be split over several lines. The maximum length is 2,000 characters.

### Two variables: `data` and `cfg`

An expression can only read two things:

- **`data`**: everything about the step being planned. For example `data.hour`,
  `data.weather.temperature`, `data.surplus_power` or `data.state_of_charge`. The full list is
  [below](#everything-an-expression-can-read).
- **`cfg`**: the profile's own settings, such as `cfg.heater_power_w`. Profiles created from a
  template have these; see [Config values](#config-values-cfg).

Nothing else exists. Writing `surplus_power` instead of `data.surplus_power` gives the error
`unknown name surplus_power`.

### `duty()`

`duty(power_w, minutes)` returns the **average** power of a load that draws `power_w` for
`minutes` of the step:

| Expression | 60-minute step | 30-minute step |
|---|---|---|
| `duty(2000, 15)` | 500 W | 1000 W |
| `duty(2000, 30)` | 1000 W | 2000 W |
| `duty(2000, 60)` | 2000 W | 2000 W (capped at the whole step) |

Using `duty()` rather than writing `1000` keeps your profile correct if you later change the
plant's step size.

## Everything an expression can read

**Time** (all in the plant's local time unless noted)

| Field | Meaning |
|---|---|
| `data.hour` | Hour at the start of the step, 0–23 |
| `data.minute` | Minute at the start of the step, 0–59 |
| `data.weekday` | 0 = Sunday, 1 = Monday, … 6 = Saturday |
| `data.month` | 1 = January … 12 = December |
| `data.step_minutes`, `data.step_hours` | Length of the step (e.g. 60 and 1) |
| `data.time`, `data.local_time` | Start of the step as a timestamp (UTC / local) |

**Weather** for the step (missing values are 0)

| Field | Unit |
|---|---|
| `data.weather.temperature` | °C outside |
| `data.weather.ghi`, `.dni`, `.dhi` | W/m² sunlight (global horizontal, direct, diffuse) |
| `data.weather.cloud_cover` | % |
| `data.weather.wind_speed` | m/s |
| `data.weather.precipitation` | mm in the step |
| `data.weather.snowfall` | cm in the step |
| `data.weather.snow_depth` | cm on the ground |

**Power and battery** (predicted, for this step)

| Field | Meaning |
|---|---|
| `data.pv_power` | Solar power the panels could produce (W) |
| `data.base_load` | The house's always-on base load (W) |
| `data.load_power` | Base load + inverter idle + profiles **higher in the list** that are already running this step (W) |
| `data.surplus_power` | `pv_power − load_power` (W). Can be negative. |
| `data.state_of_charge` | Battery % at the start of the step |
| `data.battery_energy` | Usable energy left above the battery reserve (Wh) |
| `data.battery_capacity` | Battery size (Wh) |

Because profiles are planned from the top of the list down, `data.surplus_power` is what's
**left over** after the profiles above this one. A surplus-following load at the bottom of
the list soaks up only what nobody else wanted.

`data.surplus_power` doesn't subtract battery charging. A load that uses all of the surplus
takes power that would otherwise have charged the battery. Pair it with a min state of charge
or a threshold if you want the battery to fill first.

**The profile itself**

| Field | Meaning |
|---|---|
| `data.profile.running` | Whether it ran in the previous step |
| `data.profile.power` | Average W it drew in the previous step (0 if it didn't run) |
| `data.profile.energy_today` | Wh it has used so far today |
| `data.profile.running_minutes` | Minutes since it started; 0 if not running |

## Recipes

Each recipe lists the expression and the settings that go with it. Numbers are in W and Wh.

### Constant load

```
1500
```

Settings: whatever hours, energy limit and min state of charge suit it. This covers most
resistive loads: kettles, immersion heaters, simple pumps.

### Water heater: 4 kWh a day in the sunny hours

```
2000
```

Settings: hours `10:00–16:00`, max energy `4000` Wh, flexible, min state of charge 70. It
runs as soon as there's room and stops after 4 kWh. (The **Water heater** template sets this
up for you.)

### Washing machine: one cycle, never interrupted

```
500
```

Settings: hours `09:00–15:00`, max energy `1000` Wh (one cycle), **not** flexible, min state
of charge 50. Once it starts it keeps going until it has used 1 kWh, even if a
higher-priority load arrives. The energy limit ends the "cycle", and it can't run again until
tomorrow.

### Weekends only

```
data.weekday in [0, 6] ? 1500 : 0
```

On weekdays it returns 0, so the profile shows `no_demand` and raises no alerts.

### Weekdays at a different time of day

Allowed hours apply to every day. To vary by day, put the time in the expression and leave
the allowed hours empty:

```
data.weekday in [1, 2, 3, 4, 5]
  ? (data.hour >= 17 and data.hour < 21 ? 800 : 0)
  : (data.hour >= 10 and data.hour < 16 ? 800 : 0)
```

### Pool pump: longer runs in summer

```
data.month in [5, 6, 7, 8] ? duty(800, 45) : duty(800, 20)
```

800 W for 45 minutes of every hour from May to August, otherwise 20 minutes. Flip the months
if you're in the southern hemisphere.

### EV charger that follows surplus solar

```
data.surplus_power > 1000 ? min(data.surplus_power, 3500) : 0
```

It starts only when at least 1 kW is spare, then takes up to the charger's 3.5 kW. Settings:
flexible, max energy for what the car needs per day, min state of charge 60. Put it **low** in
the list so it uses only what's left over. (The **EV charging** template is this recipe.)

If your charger has a minimum charging power (many need about 1.4 kW on one phase), use that
as the threshold so the plan never asks for less:

```
data.surplus_power >= 1400 ? min(data.surplus_power, 7400) : 0
```

### Run only when the battery is nearly full

```
data.state_of_charge >= 90 ? 2000 : 0
```

This is a "dump load": it only uses sun that the full battery can't take. The difference from
setting **min state of charge** to 90:

- **Min state of charge 90**: below 90% the load is *refused* (red in the grid), and you get a
  `soc_below_minimum` warning each day that happens.
- **This expression**: below 90% the load simply *doesn't want* to run (`no_demand`). No
  warnings.

Use the expression for "nice to have" loads, and min state of charge for loads you
want to hear about when they can't run.

### Space heater that works harder when it's colder

```
let t = data.weather.temperature;
t >= 15 ? 0 : duty(2000, data.step_minutes * (15 - t) / 15)
```

Off at 15 °C and above. Below that, the share of each hour it runs grows by 1/15 for every
degree, reaching the full 2 kW at 0 °C and below (`duty()` caps it at the whole step). The
**Space heater** template is the same idea with adjustable temperatures.

A stepped version:

```
data.weather.temperature >= 15 ? 0
  : data.weather.temperature >= 10 ? duty(2000, 30)
  : duty(3000, 60)
```

### Keep a reserve in the battery

```
data.battery_energy > 3000 ? 1000 : 0
```

Runs only while more than 3 kWh is left above the battery reserve. This is like min state of
charge, but in Wh, and without warnings.

## Config values (`cfg`)

Templates write their expressions with `cfg.*` instead of fixed numbers, for example
`cfg.element_power_w` instead of `2000`. The numbers live in the profile's **Config**
section, a small form below the Power box. To tune the profile, change the numbers in that
form. You don't need to touch the expression.

Some template settings also fill in normal profile settings when you create the profile. For
example, the water heater's "Energy per day" becomes the profile's **Max energy per day**.
That happens once, at creation. Afterwards, edit **Max energy per day** directly.

**Profiles you write yourself** in the UI have no config form, so `cfg` is empty. Write the
numbers straight into the expression (`2000`, not `cfg.power_w`). Using a `cfg.*` name that
doesn't exist fails with an error such as `invalid operation: <nil> * int`.

<details>
<summary>Advanced: adding config to a hand-written profile through the API</summary>

The API accepts a `config_schema` (a JSON Schema with `"type": "object"`) and `config` on any
regular profile. The UI then shows the config form for it. Fetch the profile, add both
fields, and send the whole object back:

```sh
BASE=http://localhost:8080
COOKIE='solarview_session=<copy from your browser>'

curl -s -H "Cookie: $COOKIE" "$BASE/api/power-plants/<plant-id>/load-profiles" \
  | jq '.[] | select(.name == "Pool pump")
        | .config_schema = {type: "object",
                            properties: {power_w: {type: "number", title: "Pump power (W)", default: 800}},
                            required: ["power_w"]}
        | .config = {power_w: 800}
        | .power_expression = "duty(cfg.power_w, 30)"' > profile.json

curl -s -X PUT -H "Cookie: $COOKIE" -H "X-Requested-With: solarview" \
  -H "Content-Type: application/json" --data @profile.json \
  "$BASE/api/load-profiles/$(jq -r .id profile.json)"
```

New templates ship with the app. To add one, put a JSON file in
`internal/profile/templates/` and rebuild. See the existing files there for the format.

</details>

## Built-in profiles

Built-in profiles are behaviours written into Solar View itself. You add them with
**Add built-in** and configure them with a small form; they have no expression.

| Built-in | What it does |
|---|---|
| **Constant base load** | An always-on load (fridge, router, pumps) with a fixed power. It **replaces** the base load Solar View learns from your history. It always runs: hours, priority and limits don't apply to it. It appears under **Always on**, above the normal list. Only one can be enabled per plant. |

Use it when you know your always-on load better than the history does, for example in a new
installation, or when the learned base load is distorted by loads that aren't controlled.

## Checking your work

**The preview.** While you type, the profile form evaluates your expression for three sample
steps (an hour at noon at −5 °C, 10 °C and 25 °C) and shows the result, for example:

> Cold (−5 °C): 2000 W · Mild (10 °C): 667 W · Warm (25 °C): 0 W

The samples only set the temperature, the time (noon) and the current battery level.
Everything else, including solar power, surplus, weekday and month, is 0. So surplus-based
expressions preview as 0 W, and that's expected. The preview is a quick check for typos and
temperature behaviour, not a forecast.

**The dashboard.** After saving, look at the plant's dashboard:

- The **forecast chart** stacks each profile's planned power on top of the base load.
- The **schedule grid** shows, for each profile and step, whether it runs and why (see the
  [reason table](#how-solar-view-decides-what-runs)). Hover over a cell for the power and the
  energy used so far that day.
- **Run forecast now** re-plans immediately.

**Common errors:**

| Error | Cause | Fix |
|---|---|---|
| `unknown name surplus_power` | Missing `data.` (or `cfg.`) prefix | `data.surplus_power` |
| `expected float64, but got bool` | The expression returns true/false | Add `? power : 0` |
| `invalid operation: <nil> * int` | A `cfg.*` name that the profile's config doesn't have | Use a number, or fix the name |
| Purple cells in the grid | The expression failed for some steps but not for the three preview samples, for example a division that hits zero only at certain values | Look for calculations that can go wrong for some inputs, and guard them with `? :` |

## Things to watch out for

- **Units.** Power is in **W**, energy in **Wh**: 2 kW is `2000` and 4 kWh is `4000`.
- **The day resets at local midnight.** "Max energy per day" and `data.profile.energy_today`
  start again at 00:00 in the plant's time zone. A profile with an overnight window
  (`22:00–06:00`) gets a fresh allowance at midnight, partway through the window.
- **New profiles go to the top.** A new profile gets the highest priority. Move it down if it
  shouldn't take power from your existing loads.
- **A non-flexible load holds its power.** Once started, it keeps running even when a
  higher-priority load needs the power, so that load can end up `blocked` instead. Give
  non-flexible loads modest power and a short window.
- **Loads without a controller can be counted twice.** Solar View learns your base load from
  the house's measured history. It can subtract a profile's past usage only when it knows when
  the load ran, which it does for profiles with a **load controller**. For profiles without
  one, the energy also ends up in the learned base load. If a profile describes a load that
  already runs every day and has no controller, the plan may count it twice. Either link a
  controller, or use the **Constant base load** built-in so the base load doesn't come from
  history.
- **The plan is a forecast, not a promise.** It's recalculated whenever new inverter or
  weather data arrives. If you link a load controller, the device follows the plan for the
  *current* step only. If you switch the device by hand, Solar View notices (when the
  controller can read the device's state), marks the profile **Manual override**, and leaves
  it alone until the plan changes or you press **Resume automatic control**.
