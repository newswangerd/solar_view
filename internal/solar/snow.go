package solar

import (
	"time"

	"solarview/internal/model"
)

// SnowState tracks whether one array is covered with snow.
// See docs/spec/05-pv-model.md §7.
type SnowState struct {
	Covered     bool
	Melt        float64
	LastDepthCm *float64
}

// Step advances the snow state by one step.
func (s *SnowState) Step(w model.WeatherValues, tiltDeg, poaUnshaded, stepHours, periodHours float64) {
	if w.SnowDepth == 0 {
		s.Covered = false
		s.Melt = 0
		depth := w.SnowDepth
		s.LastDepthCm = &depth
		return
	}

	ratio := 1.0
	if periodHours > 0 {
		ratio = stepHours / periodHours
	}
	newSnow := false
	if w.Snowfall != nil && *w.Snowfall*ratio >= 0.5 {
		newSnow = true
	} else if w.Snowfall == nil && s.LastDepthCm != nil && w.SnowDepth-*s.LastDepthCm >= 1 {
		newSnow = true
	}
	if newSnow {
		s.Covered = true
		s.Melt = 0
	}

	if s.Covered {
		rate := 0.0
		if w.Temperature > 0 {
			rate += 0.2
		}
		if poaUnshaded > 200 && tiltDeg >= 25 {
			rate += 0.2
		}
		if w.Temperature > 0 && tiltDeg >= 45 {
			rate += 0.2
		}
		s.Melt += rate * stepHours
		if s.Melt >= 1 {
			s.Covered = false
			s.Melt = 0
		}
	}

	depth := w.SnowDepth
	s.LastDepthCm = &depth
}

// WarmUpSnow computes each array's snow state at t0 by stepping through the
// weather periods between t0-48h and t0. See docs/spec/05-pv-model.md §7.
func WarmUpSnow(plant model.PowerPlant, weather []model.WeatherSnapshot, t0 time.Time) map[string]SnowState {
	states := make(map[string]SnowState, len(plant.Arrays))
	for _, a := range plant.Arrays {
		states[a.ID] = SnowState{}
	}
	for _, w := range weather {
		periodHours := w.PeriodHours()
		if periodHours <= 0 {
			continue
		}
		mid := w.PeriodStart.Add(w.PeriodEnd.Sub(w.PeriodStart) / 2)
		if w.PeriodEnd.After(t0) {
			break
		}
		for _, a := range plant.Arrays {
			st := states[a.ID]
			ao := ArrayPower(ArrayInput{
				Array:       a,
				Weather:     w.Values,
				Time:        mid,
				Lat:         plant.Latitude,
				Lon:         plant.Longitude,
				SnowCovered: false,
			}, plant.SystemLossesPct, 1)
			st.Step(w.Values, a.TiltDeg, ao.POAUnshaded, periodHours, periodHours)
			states[a.ID] = st
		}
	}
	return states
}
