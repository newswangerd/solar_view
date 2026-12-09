// Package baseload learns the always-on load per local hour from history.
// See docs/spec/06-forecast.md § Base load.
package baseload

import (
	"context"
	"math"
	"sort"
	"sync"
	"time"

	"solarview/internal/model"
	"solarview/internal/profile"
	"solarview/internal/profile/builtin"
	"solarview/internal/store"
)

// Sources for each hour.
const (
	SourceLearned = "learned"
	SourceDefault = "default"
	SourceProfile = "profile" // a base_load built-in profile overrides learning
	SourceDaily   = "daily"   // a configured daily energy budget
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

	// An explicit base-load profile is the most specific setting and wins over
	// both learned history and a configured daily budget.
	if hourW, ok, err := ResultFromProfile(plant, profiles); err != nil {
		return Result{}, err
	} else if ok {
		for h := range r.HourW {
			r.HourW[h] = hourW[h]
			r.Source[h] = SourceProfile
		}
		return r, nil
	}

	from := now.AddDate(0, 0, -14)
	rows, err := s.PlantHourly(ctx, plant.ID, from, now)
	if err != nil {
		return Result{}, err
	}
	loc := plant.Location()
	minSamples := 0.5 * 3600 / float64(plant.Polling.InverterSeconds)
	sums := [24]float64{}
	counts := [24]int{}

	for _, row := range rows {
		if float64(row.Samples) < minSamples && !row.Backfilled {
			continue
		}
		profileW := 0.0
		for _, p := range profiles {
			if p.LoadControllerInstanceID == "" {
				continue
			}
			w, err := profileWatts(ctx, s, p.ID, row.HourStart)
			if err != nil {
				return Result{}, err
			}
			profileW += w
		}
		base := math.Max(0, row.LoadAvgW-profileW)
		h := row.HourStart.In(loc).Hour()
		sums[h] += base
		counts[h]++
	}

	if plant.BaseLoad.DailyKWh > 0 {
		distributeDaily(&r, plant, sums, counts)
		return r, nil
	}

	for h := 0; h < 24; h++ {
		if counts[h] >= 3 {
			r.HourW[h] = sums[h] / float64(counts[h])
			r.Source[h] = SourceLearned
		}
	}
	return r, nil
}

// distributeDaily splits a configured daily base-load budget across local
// hours. "even" gives every hour the same power. "history" weights each hour by
// its average base load over the last 14 days, so the total energy still equals
// the configured daily budget. With no usable history it falls back to even.
func distributeDaily(r *Result, plant model.PowerPlant, sums [24]float64, counts [24]int) {
	totalWh := plant.BaseLoad.DailyKWh * 1000
	if plant.BaseLoad.Distribution != model.BaseLoadDistributionEven {
		averages := [24]float64{}
		total := 0.0
		for h := 0; h < 24; h++ {
			if counts[h] == 0 {
				continue
			}
			averages[h] = sums[h] / float64(counts[h])
			total += averages[h]
		}
		if total > 0 {
			for h := 0; h < 24; h++ {
				r.HourW[h] = totalWh * averages[h] / total
				r.Source[h] = SourceDaily
			}
			return
		}
	}
	for h := 0; h < 24; h++ {
		r.HourW[h] = totalWh / 24
		r.Source[h] = SourceDaily
	}
}

// profileWatts returns the profile's average power over the hour starting at
// hourStart, integrating its logged on/off history.
func profileWatts(ctx context.Context, s *store.Store, profileID string, hourStart time.Time) (float64, error) {
	hourEnd := hourStart.Add(time.Hour)
	windowStart := hourStart.Add(-24 * time.Hour)

	controllerRows, err := s.ProfileStates(ctx, profileID, "controller", windowStart, hourEnd)
	if err != nil {
		return 0, err
	}
	rows := controllerRows
	if !hasEntryInRange(controllerRows, windowStart, hourEnd) {
		rows, err = s.ProfileStates(ctx, profileID, "engine", windowStart, hourEnd)
		if err != nil {
			return 0, err
		}
	}
	engineRows, err := s.ProfileStates(ctx, profileID, "engine", windowStart, hourEnd)
	if err != nil {
		return 0, err
	}
	return Integrate(rows, engineRows, hourStart, hourEnd), nil
}

func hasEntryInRange(entries []store.ProfileStateEntry, from, to time.Time) bool {
	for _, e := range entries {
		if !e.Time.Before(from) && e.Time.Before(to) {
			return true
		}
	}
	return false
}

// Integrate returns the energy in Wh delivered between from and to by the
// state history in rows. rows must be sorted by time and may include one row
// from before from. Controller rows with a nil power fall back to the most
// recent engine row's power.
func Integrate(rows, engineRows []store.ProfileStateEntry, from, to time.Time) float64 {
	if !to.After(from) {
		return 0
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Time.Before(rows[j].Time) })
	sort.SliceStable(engineRows, func(i, j int) bool { return engineRows[i].Time.Before(engineRows[j].Time) })

	running := false
	power := 0.0
	for _, e := range rows {
		if e.Time.After(from) {
			break
		}
		running = e.Running
		power = ResolvePower(e, engineRows)
	}
	cur := from
	total := 0.0
	for _, e := range rows {
		if !e.Time.After(from) {
			continue
		}
		if !e.Time.Before(to) {
			break
		}
		if running {
			total += power * e.Time.Sub(cur).Hours()
		}
		cur = e.Time
		running = e.Running
		power = ResolvePower(e, engineRows)
	}
	if running {
		total += power * to.Sub(cur).Hours()
	}
	return total
}

func ResolvePower(row store.ProfileStateEntry, engineRows []store.ProfileStateEntry) float64 {
	if row.PowerW != nil {
		return *row.PowerW
	}
	var best *store.ProfileStateEntry
	for i := range engineRows {
		e := engineRows[i]
		if e.Time.After(row.Time) {
			break
		}
		if e.PowerW != nil {
			best = &engineRows[i]
		}
	}
	if best != nil {
		return *best.PowerW
	}
	return 0
}

// SourceProfile evaluates a plant's enabled base_load built-in at each local
// hour. ok is false when the plant has no such profile.
func ResultFromProfile(plant model.PowerPlant, profiles []model.LoadProfile) ([24]float64, bool, error) {
	var out [24]float64
	for _, p := range profiles {
		if !p.Enabled || p.Builtin == "" {
			continue
		}
		def, ok := builtin.Get(p.Builtin)
		if !ok || def.Kind != builtin.KindBaseLoad {
			continue
		}
		inst, _, err := builtin.Instantiate(p.Builtin, p.Config)
		if err != nil {
			return out, false, err
		}
		loc := plant.Location()
		for h := 0; h < 24; h++ {
			local := time.Date(2000, 1, 1, h, 0, 0, 0, loc)
			data := profile.Data{
				Time:        local.UTC(),
				LocalTime:   local,
				Hour:        h,
				StepHours:   1,
				StepMinutes: 60,
			}
			out[h] = math.Max(0, inst.PowerW(profile.NewEnv(p.Config, data)))
		}
		return out, true, nil
	}
	return out, false, nil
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
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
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
