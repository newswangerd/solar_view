# 04 Ingestion: Polling, Aggregation, Rollups

Everything here lives in `internal/ingest`.

## Scheduler (`scheduler.go`)

`Scheduler` owns one goroutine per *poll job*. Jobs are rebuilt from the database by
`Reload()`. Call it at startup, after any plant or plugin instance create/update/delete, and
from the registry's `OnChange`.

`Reload()` does the following:
1. Cancel all running job goroutines and wait for them to exit.
2. Build the job list:
   - **Inverter jobs:** one per runnable inverter instance that at least one plant
     references. Interval = the **minimum** `polling.inverter_seconds` of the plants that
     reference it.
   - **Weather jobs:** one per plant that has a runnable `weather_plugin_instance_id`.
     Interval = that plant's `polling.weather_seconds`.
3. Start one goroutine per job. Each goroutine:
   1. Runs the job immediately.
   2. Then runs it on a `time.Ticker` with the job's interval.
   3. Exits when its context is cancelled.

A job run must never overlap with itself. The goroutine runs the job synchronously, so this
happens naturally.

## Inverter job

1. `from` = the latest `inverter_snapshots.ts` for this instance, plus 1 ms. If there are
   none, or the latest is older than 10 minutes, use `now − 10 min`. `to = now`.
2. `snaps, err := host.FetchInverter(ctx, inst, from, to)`. On error, log it and return.
   Failure counting and alerting happen inside the host.
3. **Filter.** Drop any snapshot where:
   - `timestamp > now + 2 min`, or
   - `timestamp < now − 24 h`, or
   - `state_of_charge` is outside 0–100, or
   - any power value is NaN or ±Inf.

   Log one warning per dropped snapshot.
4. Insert the remaining snapshots into `inverter_snapshots` with `INSERT OR IGNORE`.
5. For each plant that references this instance: `aggregatePlant(ctx, plantID)`.

## Plant aggregation (`aggregate.go`)

`aggregatePlant(ctx, plantID)`:

1. Load the plant. For each runnable inverter link, load that instance's latest snapshot with
   `ts >= now − 5 min`.
2. If **any** runnable linked instance has no such snapshot, return without writing. Data is
   incomplete; the `stale_data` alert will cover this case if it persists.
3. Combine the snapshots:
   - `ts` = the maximum `ts` of the snapshots used.
   - `pv_w`, `load_w`, `battery_w` = the sums.
   - `soc` = weighted average using `battery_capacity_wh` as the weight. If all weights are
     0, use the plain average.
   - `curtailed`:
     - `1` if any snapshot reported `1`.
     - Else `0` if all of them reported `0`.
     - Else `NULL`.
4. If `ts` equals the latest existing `plant_snapshots.ts` for this plant, return. Nothing
   new to write.
5. `INSERT OR REPLACE` into `plant_snapshots`.
6. Recompute the hourly rollup for the hour containing `ts` (see below).
7. Call `forecastRunner.Trigger(plantID)`.

## Hourly rollup

`store.RollupHour(ctx, plantID, hourStart)`. This is the one place raw SQL is allowed: run
the statement below with `s.db.WithContext(ctx).Exec(sql, plantID, ms(hourStart))`.
GORM's `Exec` supports `?` placeholders. Because `?1`/`?2` numbered placeholders aren't
reliable with every driver, either use `sql.Named` or pass the arguments in order with plain
`?`, repeating them where the statement reuses them.

```sql
INSERT INTO plant_hourly (power_plant_id, hour_start, samples, soc_avg, soc_max, pv_avg_w,
                          load_avg_w, battery_avg_w, curtailed_reported, backfilled)
SELECT ?1, ?2, COUNT(*), AVG(soc), MAX(soc), AVG(pv_w), AVG(load_w), AVG(battery_w),
       MAX(COALESCE(curtailed, 0)), MIN(backfilled)
FROM plant_snapshots
WHERE power_plant_id = ?1 AND ts >= ?2 AND ts < ?2 + 3600000
ON CONFLICT(power_plant_id, hour_start) DO UPDATE SET
  samples = excluded.samples, soc_avg = excluded.soc_avg, soc_max = excluded.soc_max,
  pv_avg_w = excluded.pv_avg_w, load_avg_w = excluded.load_avg_w,
  battery_avg_w = excluded.battery_avg_w, curtailed_reported = excluded.curtailed_reported,
  backfilled = excluded.backfilled;
```

`hour_start` is `ts` truncated to the UTC hour. Every supported time zone is offset from UTC
by whole hours, or by 30 or 45 minutes. For simplicity, UTC hours are used everywhere and
local hour-of-day is derived from `hour_start`. Accept the small inaccuracy for half-hour
zones.

The columns `pv_predicted_raw_w` and `curtailed` in `plant_hourly` are filled by calibration
(`05-pv-model.md`), not by the rollup. `backfilled` is 1 only when every snapshot in the hour
came from the history backfill.

## Weather job

1. `from = now − 48 h`, `to = now + plant.forecast.horizon_hours + 24 h`.
2. `snaps, err := host.FetchWeather(ctx, inst, plant, from, to)`. On error, log it and
   return.
3. **Validate.** Drop a snapshot when:
   - `period_end <= period_start`, or
   - the period is longer than 3 hours, or
   - a required value is missing, or
   - `ghi < 0`, or
   - `kind` is not `observation` or `forecast`.
4. Set `source = inst.PluginName` and `power_plant_id = plant.ID`.
5. Upsert into `weather_snapshots` with `INSERT OR REPLACE`. The primary key is
   `(power_plant_id, kind, issued_at, period_start)`.
6. `forecastRunner.Trigger(plant.ID)`.

## Weather lookup for the engine (`store.WeatherForRange`)

The forecast runner needs exactly one set of weather values per time step.
`store.WeatherForRange(ctx, plantID, from, to)` returns `[]model.WeatherSnapshot` sorted by
`period_start`, chosen like this:

1. Load all rows for the plant whose period overlaps `[from, to)`.
2. Group them by `period_start`. Within each group, pick:
   - the row with `kind = 'observation'` if one exists, otherwise
   - the `kind = 'forecast'` row with the greatest `issued_at`.
3. Return the picked rows.

The engine then finds the weather for a step with `forecast.WeatherAt(list, t)`. This binary
searches for the snapshot whose `[period_start, period_end)` contains `t`, where `t` is the
**midpoint** of the step. It returns `nil` if none matches.

## Stale data checks

The maintenance loop checks every minute, for each plant:

- **`stale_data` / `snapshot`:** raise if there are no `plant_snapshots` within
  `forecast.stale_after_minutes` and the plant has ≥ 1 inverter link. Resolve otherwise.
- **`stale_data` / `weather`:** raise if the newest `weather_snapshots.issued_at` is older
  than `3 × polling.weather_seconds` and the plant has a weather instance. Resolve otherwise.

The `subject_id` for these alerts is the literal string `snapshot` or `weather`. See
`07-alerts-control.md`.
