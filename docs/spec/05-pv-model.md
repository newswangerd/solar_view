# 05 PV Model

`internal/solar` is pure: no I/O and no store. Every formula below uses degrees for inputs and
outputs unless noted. Convert with `rad(x) = x × π / 180` and `deg(x) = x × 180 / π`.
`mod(a, b)` is `math.Mod` adjusted to be non-negative: `r = math.Mod(a, b); if r < 0 { r += b }`.
Clamp every `acos`/`asin` argument to [−1, 1].

## 1. Solar position (`position.go`)

`SunPosition(t time.Time, latDeg, lonDeg float64) Position` returns `ZenithDeg` and
`AzimuthDeg`. Azimuth is measured **from north, clockwise** (0 = N, 90 = E, 180 = S,
270 = W). This uses the NOAA algorithm (accuracy ~0.01°, which is plenty). Ignore atmospheric
refraction.

```
jd   = float64(t.UnixMilli())/86400000 + 2440587.5
jc   = (jd − 2451545) / 36525
L0   = mod(280.46646 + jc*(36000.76983 + jc*0.0003032), 360)          // geom mean long sun
M    = 357.52911 + jc*(35999.05029 − 0.0001537*jc)                    // geom mean anomaly sun
e    = 0.016708634 − jc*(0.000042037 + 0.0000001267*jc)               // eccentricity
C    = sin(rad M)*(1.914602 − jc*(0.004817 + 0.000014*jc))
     + sin(rad 2M)*(0.019993 − 0.000101*jc) + sin(rad 3M)*0.000289     // equation of center
trueLong = L0 + C
omega    = 125.04 − 1934.136*jc
appLong  = trueLong − 0.00569 − 0.00478*sin(rad omega)
meanObliq = 23 + (26 + (21.448 − jc*(46.815 + jc*(0.00059 − jc*0.001813)))/60)/60
obliq     = meanObliq + 0.00256*cos(rad omega)
decl      = deg(asin(sin(rad obliq) * sin(rad appLong)))
y         = tan(rad(obliq/2))^2
eqTime    = 4 * deg( y*sin(2*rad L0) − 2*e*sin(rad M) + 4*e*y*sin(rad M)*cos(2*rad L0)
                     − 0.5*y*y*sin(4*rad L0) − 1.25*e*e*sin(2*rad M) )      // minutes
minutesUTC = t.Hour()*60 + t.Minute() + t.Second()/60 + t.Nanosecond()/6e10   (t in UTC)
tst       = mod(minutesUTC + eqTime + 4*lon, 1440)                         // true solar time
ha        = tst/4 < 0 ? tst/4 + 180 : tst/4 − 180                          // hour angle
cosZ      = sin(rad lat)*sin(rad decl) + cos(rad lat)*cos(rad decl)*cos(rad ha)
zenith    = deg(acos(cosZ))
// azimuth
den = cos(rad lat) * sin(rad zenith)
if |den| < 1e-9 { azimuth = 180 if lat > decl else 0 }      // sun at zenith/pole edge case
else {
  a = deg(acos( (sin(rad lat)*cos(rad zenith) − sin(rad decl)) / den ))
  azimuth = ha > 0 ? mod(a + 180, 360) : mod(540 − a, 360)
}
```

`ExtraterrestrialDNI(t) = 1367 × (1 + 0.033 × cos(2π × dayOfYear(t) / 365))`, in W/m².
`dayOfYear` is `t.YearDay()` in UTC.

**Array azimuth conversion.** Arrays use 0 = south, −90 = east. Convert with
`arrayAzN = mod(arrayAzimuthDeg + 180, 360)`.

## 2. Decomposition (`irradiance.go`), only when `dni` or `dhi` is nil

`Erbs(ghi, zenithDeg, e0) (dni, dhi float64)`:

```
cosZ = cos(rad zenith)
if cosZ <= 0.0174 (zenith > ~89°): return dni = 0, dhi = ghi
kt = clamp(ghi / (e0 * cosZ), 0, 1)
kd = kt <= 0.22 ? 1 − 0.09*kt
   : kt <= 0.80 ? 0.9511 − 0.1604*kt + 4.388*kt² − 16.638*kt³ + 12.336*kt⁴
   : 0.165
dhi = kd * ghi
dni = clamp((ghi − dhi) / cosZ, 0, e0)
```

## 3. Plane-of-array irradiance, Hay-Davies (`irradiance.go`)

`POA(in POAInput) POAResult`. Inputs: ghi, dni, dhi, albedo, zenithDeg, sunAzimuthDeg (N-based),
tiltDeg, arrayAzN, e0, and `shaded bool` (sun behind horizon).

```
if zenith >= 90 { dni = 0 }                  // sun below horizon (period midpoint)
cosAOI = cos(rad zenith)*cos(rad tilt) + sin(rad zenith)*sin(rad tilt)*cos(rad(sunAz − arrayAzN))
cosZ   = max(cos(rad zenith), 0.01745)       // cos(89°)
Rb     = max(cosAOI, 0) / cosZ
Ai     = clamp(dni / e0, 0, 1)               // anisotropy index
if shaded { beam = 0; Ai = 0 } else { beam = dni * max(cosAOI, 0) }
skyDiffuse    = dhi * (Ai*Rb + (1 − Ai)*(1 + cos(rad tilt))/2)
groundDiffuse = ghi * albedo * (1 − cos(rad tilt))/2
poa = max(0, beam + skyDiffuse + groundDiffuse)
```

Return `Beam`, `SkyDiffuse`, `Ground` and `Total`.

**Albedo.** `weather.albedo` if set. Otherwise `0.6` if `snow_depth > 0`, else `0.2`.

## 4. Horizon shading (`horizon.go`)

`HorizonElevation(points []model.HorizonPoint, sunAzN float64) float64`:

1. If `points` is empty, return 0.
2. Convert each point's azimuth (array convention: 0 = S) to N-based with
   `mod(az + 180, 360)`. Sort by that value.
3. Find the two neighbouring points around `sunAzN`, wrapping around 360°, and interpolate
   the elevation linearly by angle. With one point, return its elevation.

`shaded = (90 − zenith) < HorizonElevation(...)`.

## 5. Cell temperature, Faiman (`pv.go`)

`CellTemp(poa, tAir, wind) = tAir + poa / (25.0 + 6.84 × max(wind, 0))`

## 6. Array and plant power (`pv.go`)

```go
type ArrayInput struct {
    Array        model.Array
    Weather      model.WeatherValues
    Time         time.Time   // midpoint of the step
    Lat, Lon     float64
    SnowCovered  bool
}
func ArrayPower(in ArrayInput, systemLossesPct, calibration float64) ArrayOutput
```

1. `pos := SunPosition(in.Time, lat, lon)` and `e0 := ExtraterrestrialDNI(in.Time)`.
2. Get `dni` and `dhi` from the weather. If either is nil, use `Erbs(ghi, zenith, e0)` for
   **both**.
3. **POA.** If `Weather.POAIrradiance[array.ID]` exists, use that value as `poa`. Shading
   isn't applied to provider POA. Otherwise, compute `shaded` and call `POA(...)`.
4. `tCell = CellTemp(poa, temperature, wind_speed)`.
5. `dc = capacity_w × poa/1000 × (1 + temperature_coefficient_pct_per_c/100 × (tCell − 25))`.
6. `ac = dc × (1 − systemLossesPct/100) × calibration`.
7. If `SnowCovered`, `ac = 0`.
8. If `charge_controller_limit_w` is set, `ac = min(ac, limit)`.
9. `ac = max(0, ac)`.

Return `PowerW` (= ac), `POA`, `CellTempC`, `ZenithDeg` and `Clipped` (bool).

`PlantPower(...)` sums the arrays.

**P10/P90 bands.** If `ghi_p10` (or `ghi_p90`) is set and `ghi > 0`:
- Scale `ghi`, `dni` and `dhi` by `ratio = ghi_pX / ghi` and recompute the power.
- If `ghi == 0`, the band equals the P50 value.
- If `ghi_pX` is nil, the band is nil.

The bands are shown only in the chart and are not simulated further.

## 7. Snow cover (`snow.go`)

Each array has its own snow state.

```go
type SnowState struct { Covered bool; Melt float64; LastDepthCm *float64 }
func (s *SnowState) Step(w model.WeatherValues, tiltDeg, poaUnshaded, stepHours, periodHours float64)
```

`Step` applies these rules in order:

1. If `w.SnowDepth == 0`, then `Covered = false` and `Melt = 0`. Set `LastDepthCm` and
   return.
2. **New snow.**
   - If `w.Snowfall != nil` and `*w.Snowfall × stepHours/periodHours >= 0.5`, then
     `Covered = true` and `Melt = 0`.
   - Else, if `w.Snowfall == nil` and `LastDepthCm != nil` and
     `w.SnowDepth − *LastDepthCm >= 1`, then `Covered = true` and `Melt = 0`.
3. **Melting**, if covered:
   ```
   rate = 0
   if temperature > 0          { rate += 0.2 }
   if poaUnshaded > 200 && tilt >= 25 { rate += 0.2 }
   if temperature > 0 && tilt >= 45   { rate += 0.2 }
   Melt += rate × stepHours
   if Melt >= 1 { Covered = false; Melt = 0 }
   ```
4. Set `LastDepthCm = &w.SnowDepth`.

`poaUnshaded` is the POA total computed with `SnowCovered = false`.

**Warm-up.** The forecast runner works out each array's initial snow state at `t0` like this:
1. Start from `SnowState{}` at `t0 − 48 h`.
2. Step through the weather returned by `WeatherForRange(t0 − 48h, t0)`, one weather period
   per step (`stepHours = periodHours`).

## 8. Curtailment inference and calibration (`internal/calibration`)

`calibration.Run(ctx, plantID)` runs at 03:30 plant-local time each day (the maintenance loop
checks once a minute), and once 2 minutes after startup.

1. Load the `plant_hourly` rows for the last 30 days, the plant config, and the weather for
   that range.
2. For each hour:
   1. Get the weather at the hour's midpoint and run the snow warm-up.
   2. Compute `pred = PlantPower(..., calibration = 1.0)`. Store it in
      `plant_hourly.pv_predicted_raw_w`.
   3. Set `curtailed = curtailed_reported == 1 || (soc_max >= 98 && pred > 100 &&
      pv_avg_w < 0.8 × pred)` and store it in `plant_hourly.curtailed`.
3. **Qualifying hours** are hours where all of these hold:
   - `samples >= 0.5 × 3600 / polling.inverter_seconds`, unless the hour was backfilled
     (backfilled history may have fewer samples than live polling would produce)
   - `!curtailed`
   - `pred >= 0.1 × Σ capacity_w`
   - no array is snow covered and `snow_depth == 0`
   - weather was found
4. If there are fewer than 20 qualifying hours, the factor stays as it is. Default 1.0.
   Otherwise `factor = clamp(Σ pv_avg_w / Σ pred, 0.5, 1.5)`.
5. Write the factor to `power_plants.calibration_factor`. Log the old value, the new value
   and the number of qualifying hours.

## Accuracy data (`pv_predictions`)

After each forecast run, the runner upserts into `pv_predictions` for every step where
`step.Time >= generatedAt + 1h` and `step.Time < generatedAt + 25h`:
- `predicted_w = step.PVPotentialW`
- `generated_at`

Each hour ends up holding the last prediction made at least one hour ahead. The accuracy API
joins it with `plant_hourly` on the hour. With 15/30-minute steps, average the steps within
the UTC hour before upserting, keyed by `hour_start`.

Backfilled hours have no day-ahead forecast. For those hours the accuracy API falls back to
`plant_hourly.pv_predicted_raw_w × power_plants.calibration_factor` and marks the row
`backfilled: true`; the UI labels these as retrospective estimates.
