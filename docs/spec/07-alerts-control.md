# 07 Alerts and Load Control

## Alert types and default severity

| Type | Severity | Source | Subject |
|---|---|---|---|
| `battery_empty` | critical | forecast | none |
| `soc_below_minimum` | warning | forecast | profile |
| `profile_blocked` | info | forecast | profile |
| `curtailment` | info | forecast | none |
| `stale_data` | warning | system | `"snapshot"` or `"weather"` |
| `plugin_error` | warning | system | plugin instance |

Severity order: `info` < `warning` < `critical`.

## Alert identity

`key = power_plant_id + "|" + type + "|" + subject_id + "|" + local_day`

- `subject_id` is empty when there's no subject.
- `local_day` is the event's local day for forecast alerts, and empty for system alerts.
- `plugin_error` alerts aren't tied to a plant, so they use `power_plant_id = ""`. They're
  shown on every plant whose config references the instance, and globally on the Alerts
  page.

## Alert manager (`internal/alert/manager.go`)

### `ProcessForecast(ctx, plant, forecast)`

1. **Desired set.** Build `desired` = one entry per unique key from `forecast.Events`. If
   several events share a key, keep the earliest.
2. **Current set.** Load the alerts with `state = 'active'`, the same `power_plant_id`, and a
   forecast-sourced type.
3. For each desired key:
   - **No row exists:** insert it with `state=active`, `activated_at=first_seen_at=last_seen_at=now`,
     plus title, message and event time.
   - **Row exists and is resolved:** set `state=active`, `activated_at=now`, `resolved_at=NULL`.
   - **Row exists and is active:** update `last_seen_at`, `event_time` and `message`.
4. For each current active alert **not** in `desired`, where `event_time` is still in the
   future **or** its `local_day >= today`: set `state=resolved` and `resolved_at=now`.
5. Active alerts whose `local_day` is before today (local) are resolved without notification.
   Set `resolved_at = now` and mark them `expired = 1`.
6. Call `dispatch(ctx)`.

### System alerts

- `Raise(ctx, plantID, type, subjectID, title, message)` upserts like step 3 above, with
  `local_day = ""`.
- `Resolve(ctx, plantID, type, subjectID)` resolves it if active.
- Both call `dispatch(ctx)`.

### Title text

| Type | Title |
|---|---|
| `battery_empty` | `Battery predicted empty <Mon 15:04>` |
| `soc_below_minimum` | `<profile> won't run <Mon>` |
| `profile_blocked` | `<profile> blocked <Mon>` |
| `curtailment` | `Unused solar <Mon>` |
| `stale_data` | `No data from inverter` / `No weather forecast` |
| `plugin_error` | `Plugin "<instance name>" failing` |

## Rules (`internal/alert/rules.go`)

`model.AlertRule`:

```json
{ "id": "...", "types": ["battery_empty"], "min_severity": "warning",
  "lead_time_hours": 48, "plugin_instance_ids": ["..."] }
```

| Field | Rule |
|---|---|
| `types` | Empty = all types. Otherwise each must be a known type. |
| `min_severity` | `info`, `warning` or `critical`. Default `warning`. |
| `lead_time_hours` | 0 = unlimited, otherwise 1–336. Only applies to forecast alerts. |
| `plugin_instance_ids` | Empty = all runnable alert instances. Otherwise each must exist with type `alert`. |

**Default rule.** If a plant has no rules, it effectively has one:
`{types: [], min_severity: "warning", lead_time_hours: 0, plugin_instance_ids: []}`.

**Plugin errors.** `plugin_error` alerts (with `plant_id = ""`) are matched against **every**
plant's rules. An instance receives the alert if any plant's rules match it.

`Targets(alert, rules, now) []instanceID` returns the union of the instances from all
matching rules. A rule matches when **all** of these hold:
- the type matches
- `severity >= min_severity`
- for forecast alerts with `lead_time_hours > 0`: `event_time − now <= lead_time_hours`

## Dispatch and delivery (`internal/alert/dispatch.go`)

`dispatch(ctx)` makes sure every needed delivery row exists. A separate worker sends them.

### Creating delivery rows

For every alert that is active, or resolved since its last delivery:

1. Compute the targets.
2. For each target instance:
   - **Active alert.** If there's no delivery row for
     `(alert_id, instance_id, 'active', activated_at)`, create one with `status=pending`.
   - **Throttle.** Exception to the above: if this alert was re-activated, and there's a
     `sent` active delivery for this instance within `resend_interval` (1 hour) before
     `activated_at`, create the row with `status=skipped`.
   - **Resolved alert** with severity `warning` or `critical`, not expired. If there's a
     `sent` active delivery for this activation, and no resolved delivery for this
     activation, create a resolved delivery with `status=pending`.

### Delivery worker

The worker wakes on a channel signal from `dispatch` and also every 30 s.

1. Load the pending deliveries whose `next_attempt_at <= now`.
2. Send each one with `host.SendAlert(ctx, inst, msg)`.
   - **Success:** `status=sent`, `sent_at=now`.
   - **Failure:** `attempts += 1`, `last_error = err`.
     - If `attempts >= 3`: `status=failed`.
     - Otherwise: `next_attempt_at = now + [5s, 30s, 120s][attempts−1]`.
3. Failed deliveries are shown in the UI. They don't raise further alerts.

### Message

`model.AlertMessage` contains:
- `url` = `<base>/plants/<id>` (or `<base>/alerts` for plugin errors). `<base>` is derived
  from the most recent HTTP request's `Host` header, or `http://localhost:<port>` if there
  hasn't been one.
- `state`: `"active"` or `"resolved"`.

## Load control (`internal/control`)

### `Apply(ctx, plant, profiles, step0)`

The runner passes **every** profile of the plant, enabled or not. For each profile with a
non-empty `load_controller_instance_id` whose instance is runnable:

1. `want := step0.Profiles[p.ID].Running`. A profile missing from the step counts as `false`.
   It's missing when it's disabled and no active scenario runs it, so a profile is switched
   off when it's disabled or when its scenario run ends.
2. Load `profile_control_state`.
3. If `manual_override == 1`:
   - If `want != applied_running_at_override`, clear `manual_override` and continue to
     step 4. This happens once the engine's decision changes.
   - Otherwise skip this profile.
4. If there's no state row, or `applied_running != want`:
   1. Call `host.ApplyController(ctx, inst, p, want)`.
   2. **Success:** upsert `applied_running=want`, `applied_at=now`, `last_error=''`. Log
      `profile_state_log(source='controller', running=want)` **only if** the plugin has no
      `read`.
   3. **Failure:** store `last_error`. Leave `applied_running` unchanged so the next run
      retries.

### `Poll(ctx)` (called by the ingest scheduler every 60 s)

For each controlled profile whose plugin supports `read`:

1. `reading, supported, err := host.ReadController(...)`. Skip if unsupported or on error.
2. Insert `profile_state_log(source='controller', running=reading.Running, power_w=reading.PowerW)`
   if it differs from that profile's latest controller row.
3. **Manual override detection.** If the state row exists, `manual_override == 0`,
   `reading.Running != applied_running`, and `applied_at` is more than 2 minutes ago:
   - Set `manual_override = 1` and `applied_running_at_override = applied_running`.
   - Log `manual override detected`.
4. If a forecast-relevant state changed, call `runner.Trigger(plantID)`.

The UI shows "Manual override" on the profile. A **Resume automatic control** button
(`POST /api/load-profiles/{id}/resume`) clears `manual_override` and triggers a forecast.

### Profile deleted or controller removed

Before deleting the profile or clearing its controller, call
`host.ApplyController(ctx, inst, p, false)` once on a best-effort basis (ignore errors), then
delete the `profile_control_state` row.
