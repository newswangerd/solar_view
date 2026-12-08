package solar

import "solarview/internal/model"

// SnowState tracks whether one array is covered with snow.
// See docs/spec/05-pv-model.md §7.
type SnowState struct {
	Covered     bool
	Melt        float64
	LastDepthCm *float64
}

// Step advances the snow state by one step.
func (s *SnowState) Step(w model.WeatherValues, tiltDeg, poaUnshaded, stepHours, periodHours float64) {
	// TODO(M6): rules 1-4 from the spec, in order.
}
