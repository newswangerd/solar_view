// Package profile implements load profile rules: hours windows, expr
// conditions and templates. It is pure: no I/O.
// See docs/spec/06-forecast.md § Load profile rules.
package profile

import (
	"time"

	"solarview/internal/model"
)

// InWindows reports whether local falls within any window. Empty = always.
func InWindows(windows []model.TimeWindow, local time.Time) bool {
	if len(windows) == 0 {
		return true
	}
	// TODO(M7): parse HH:MM ("24:00" = 1440); s<e → s<=m<e; s>e → m>=s || m<e.
	return false
}

// ParseHHMM parses "HH:MM" (or "24:00") into minutes since midnight.
func ParseHHMM(s string) (int, error) {
	// TODO(M7)
	return 0, nil
}
