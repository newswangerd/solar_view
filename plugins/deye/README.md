# Deye Cloud power plant plugin

Reads whole-station Power Plant Snapshots from Deye hybrid/string inverters
through the official [Deye Cloud OpenAPI](https://developer.deyecloud.com/api).
One plugin instance represents one Deye Cloud station (power plant), including
all of its inverters and batteries.

## Configuration

Create an application in the Deye Cloud Developer Portal to get an **App ID** and
**App Secret**. Then configure:

| Field | Notes |
|---|---|
| Region | `eu` (EU/EMEA/Asia-Pacific), `us` (Americas) or `india`. |
| API base URL override | Optional, for testing or a regional URL not listed above. |
| Developer App ID / App Secret | From the developer portal application. |
| Deye Cloud email or username | The account that owns the station. |
| Deye Cloud password | The account password. It is SHA-256 hashed before being sent to Deye. |
| Company ID | Optional; only for business/installer accounts. |
| Station ID | Optional. Leave `0` to auto-detect the only station on the account. |
| Station name | Optional. Selects the station when the account has more than one. |
| Reverse station battery power sign | Only needed when Deye reports the opposite battery sign without separate charge/discharge data. |

The App Secret and account password are stored encrypted and are never returned to the UI.

If the account has one station, no station selection is needed. If it has more
than one, set either **Station name** or **Station ID**; the plugin reports an
error listing the available stations if the selection is ambiguous.

## Telemetry mapping

During normal polling the plugin calls `POST /v1.0/station/latest` for the
selected station. When the app asks for a wider range (for example the initial
week of history for a new power plant), it uses `POST /v1.0/station/history/power`
and returns every historical sample in that range.

- `batterySOC` → state of charge
- `generationPower` → PV power for the whole station
- `consumptionPower` → house load for the whole station
- `dischargePower` − `chargePower` (or `batteryPower`) → battery power
- `lastUpdateTime` / historical `timeStamp` → snapshot timestamp

The station API aggregates all inverters, batteries and meters in the Deye
station, so this plugin covers the whole power plant rather than a single
inverter. Configure one Deye instance per power plant and link it to the plant's
inverter list.

Deye Cloud loggers typically upload every 3–5 minutes. Polling faster than that only
repeats the same timestamp; Solar View ignores duplicate snapshots. Adjust the plant's
inverter polling interval in the plant settings if you want to reduce API calls.
