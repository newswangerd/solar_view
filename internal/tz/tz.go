// Package tz maps latitude/longitude to an IANA time zone name.
package tz

import (
	"fmt"
	"sync"

	"github.com/ringsaturn/tzf"
)

var (
	once    sync.Once
	finder  tzf.F
	initErr error
)

// Lookup returns the IANA time zone at the given location.
// The finder is built lazily on first use (it takes a moment and some memory).
func Lookup(lat, lon float64) (string, error) {
	once.Do(func() {
		finder, initErr = tzf.NewDefaultFinder()
	})
	if initErr != nil {
		return "", fmt.Errorf("initializing time zone finder: %w", initErr)
	}
	name := finder.GetTimezoneName(lon, lat) // note: tzf takes (lng, lat)
	if name == "" {
		return "", fmt.Errorf("no time zone found for %.4f,%.4f", lat, lon)
	}
	return name, nil
}
