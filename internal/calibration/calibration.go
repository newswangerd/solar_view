// Package calibration infers curtailment and computes the per-plant PV
// calibration factor. See docs/spec/05-pv-model.md §8.
package calibration

import (
	"context"
	"log/slog"
	"math"
	"sort"
	"time"

	"solarview/internal/model"
	"solarview/internal/solar"
	"solarview/internal/store"
)

// Constants from the spec.
const (
	WindowDays       = 30
	MinQualifying    = 20
	MinFactor        = 0.5
	MaxFactor        = 1.5
	CurtailSOCPct    = 98
	CurtailRatio     = 0.8
	RunAtLocalHour   = 3
	RunAtLocalMinute = 30
	StartupDelay     = 2 * time.Minute
)

// Calibrator runs calibration for plants.
type Calibrator struct {
	Store *store.Store
	Log   *slog.Logger
	Now   func() time.Time
}

// Run recomputes hourly predictions, curtailment flags and the calibration
// factor for one plant.
func (c *Calibrator) Run(ctx context.Context, plantID string) error {
	plant, err := c.Store.GetPlant(ctx, plantID)
	if err != nil {
		return err
	}
	now := c.now()
	from := now.AddDate(0, 0, -WindowDays)
	rows, err := c.Store.PlantHourly(ctx, plantID, from, now)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	weather, err := c.Store.WeatherForRange(ctx, plantID, from.Add(-48*time.Hour), now.Add(time.Hour))
	if err != nil {
		return err
	}

	totalCapacity := 0.0
	for _, a := range plant.Arrays {
		totalCapacity += a.CapacityW
	}
	minSamples := 0.5 * 3600 / float64(plant.Polling.InverterSeconds)

	sumActual := 0.0
	sumPredicted := 0.0
	qualifying := 0

	for _, row := range rows {
		mid := row.HourStart.Add(30 * time.Minute)
		w := weatherAt(weather, mid)
		if w == nil {
			continue
		}
		warm := warmupWindow(weather, mid)
		snow := solar.WarmUpSnow(plant, warm, mid)
		covered := false
		for _, a := range plant.Arrays {
			if snow[a.ID].Covered {
				covered = true
				break
			}
		}
		out := solar.PlantPower(solar.PlantInput{
			Plant:       plant,
			Weather:     w.Values,
			Time:        mid,
			SnowCovered: snowCovered(snow),
			Calibration: 1.0,
		})
		pred := out.PowerW
		curtailed := row.CurtailedReported ||
			(row.SOCMaxPct >= CurtailSOCPct && pred > 100 && row.PVAvgW < CurtailRatio*pred)
		if err := c.Store.SetHourlyCalibration(ctx, plantID, row.HourStart, pred, curtailed); err != nil {
			return err
		}
		if float64(row.Samples) < minSamples && !row.Backfilled {
			continue
		}
		if curtailed {
			continue
		}
		if pred < 0.1*totalCapacity {
			continue
		}
		if covered || w.Values.SnowDepth > 0 {
			continue
		}
		sumActual += row.PVAvgW
		sumPredicted += pred
		qualifying++
	}

	if qualifying < MinQualifying || sumPredicted <= 0 {
		c.Log.Info("calibration: not enough qualifying hours",
			"plant_id", plantID, "qualifying_hours", qualifying)
		return nil
	}
	factor := math.Max(MinFactor, math.Min(MaxFactor, sumActual/sumPredicted))
	c.Log.Info("calibration updated", "plant_id", plantID,
		"old_factor", plant.CalibrationFactor, "new_factor", factor, "qualifying_hours", qualifying)
	return c.Store.SetCalibrationFactor(ctx, plantID, factor)
}

func (c *Calibrator) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func snowCovered(states map[string]solar.SnowState) map[string]bool {
	out := make(map[string]bool, len(states))
	for id, st := range states {
		out[id] = st.Covered
	}
	return out
}

// weatherAt returns the observation/forecast covering t.
func weatherAt(list []model.WeatherSnapshot, t time.Time) *model.WeatherSnapshot {
	i := sort.Search(len(list), func(i int) bool { return list[i].PeriodEnd.After(t) })
	if i < len(list) && !list[i].PeriodStart.After(t) {
		return &list[i]
	}
	return nil
}

// warmupWindow returns the weather periods used for a 48-hour snow warm-up
// that ends at t: periods overlapping [t-48h, t], oldest first.
func warmupWindow(list []model.WeatherSnapshot, t time.Time) []model.WeatherSnapshot {
	cutoff := t.Add(-48 * time.Hour)
	out := make([]model.WeatherSnapshot, 0, 48)
	for _, w := range list {
		if !w.PeriodEnd.After(cutoff) {
			continue
		}
		if w.PeriodEnd.After(t) {
			break
		}
		out = append(out, w)
	}
	return out
}
