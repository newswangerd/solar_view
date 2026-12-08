// Package baseload learns the always-on load per local hour from history.
// See docs/spec/06-forecast.md § Base load.
package baseload

import (
	"context"
	"sync"
	"time"

	"solarview/internal/model"
	"solarview/internal/store"
)

// Sources for each hour.
const (
	SourceLearned = "learned"
	SourceDefault = "default"
	SourceProfile = "profile" // a base_load built-in profile overrides learning
)

// MaxAge is how long a cached Result is used.
const MaxAge = time.Hour

// Result is the base load for each local hour.
type Result struct {
	HourW      [24]float64 `json:"hour_w"`
	Source     [24]string  `json:"source"`
	ComputedAt time.Time   `json:"computed_at"`
}

// Compute learns base load from the last 14 days of plant_hourly.
func Compute(ctx context.Context, s *store.Store, plant model.PowerPlant, profiles []model.LoadProfile, now time.Time) (Result, error) {
	var r Result
	for h := range r.HourW {
		r.HourW[h] = plant.DefaultBaseLoadW
		r.Source[h] = SourceDefault
	}
	r.ComputedAt = now
	// TODO(M10): implement steps 1-4 of the spec. Until then every hour uses
	// the default (this is the expected M7 behaviour).
	return r, nil
}

// Cache holds one Result per plant.
type Cache struct {
	Store *store.Store
	Now   func() time.Time

	mu      sync.Mutex
	results map[string]Result
}

// NewCache creates a Cache.
func NewCache(s *store.Store) *Cache {
	return &Cache{Store: s, Now: time.Now, results: map[string]Result{}}
}

// Get returns a cached Result, recomputing when older than MaxAge.
func (c *Cache) Get(ctx context.Context, plant model.PowerPlant, profiles []model.LoadProfile) (Result, error) {
	now := c.Now()
	c.mu.Lock()
	r, ok := c.results[plant.ID]
	c.mu.Unlock()
	if ok && now.Sub(r.ComputedAt) < MaxAge {
		return r, nil
	}
	r, err := Compute(ctx, c.Store, plant, profiles, now)
	if err != nil {
		return Result{}, err
	}
	c.mu.Lock()
	c.results[plant.ID] = r
	c.mu.Unlock()
	return r, nil
}

// Invalidate drops the cached Result for a plant.
func (c *Cache) Invalidate(plantID string) {
	c.mu.Lock()
	delete(c.results, plantID)
	c.mu.Unlock()
}
